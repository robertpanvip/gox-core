package lsp

// 桌面端类型化导航底座：光标映射（含编译产物回传）、持久 Importer 惰性单例、
// definition/hover 的类型层实现、GOROOT 包清单。references/highlight/codeAction
// 在 actions.go 复用这里。

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/robertpanvip/gox-core/internal/typecheck"
	"github.com/robertpanvip/gox-core/pkg/compiler"
)

func navIdentByte(b byte) bool {
	return b == '_' || (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b >= 0x80
}

// isSelectorCall 判断光标字符（1 基 UTF-8 字节列 character）所在标识符是否为
// 方法调用形态 `recv.Method(`。用于限定 hover 补真实签名的范围：只给方法调用补，
// 字段访问（`user.Name`）、包常量（`http.StatusOK`）、普通函数/变量仍走 gxcore
// 符号表原文，避免 typedHover 对非方法给出误导文本（code review P1）。
//
// 判定条件（两方向都要满足）：
//   - 左：标识符起点向左跳空白后是 '.'；
//   - 右：标识符末尾向右跳空白后是 '('。
func isSelectorCall(lineText string, character int) bool {
	if character <= 0 || character > len(lineText) {
		return false
	}
	i := character - 1 // 光标所在字符（0 基）
	// 左扩到标识符起点。
	for i > 0 && navIdentByte(lineText[i-1]) {
		i--
	}
	start := i
	// 右扩到标识符末尾。
	end := i
	for end < len(lineText) && navIdentByte(lineText[end]) {
		end++
	}
	// 左侧跳过空白必须是 '.'。
	j := start - 1
	for j >= 0 && (lineText[j] == ' ' || lineText[j] == '\t') {
		j--
	}
	if j < 0 || lineText[j] != '.' {
		return false
	}
	// 右侧跳过空白必须是 '('（排除字段/常量访问）。
	k := end
	for k < len(lineText) && (lineText[k] == ' ' || lineText[k] == '\t') {
		k++
	}
	return k < len(lineText) && lineText[k] == '('
}

// navImporter 委托统一入口 (*Server).typeImporter（阶段 2：消除三处重复初始化）。
func (s *Server) navImporter() *typecheck.Importer {
	return s.typeImporter()
}

// queryCompileCache 是查询入口（completion/navigation/signature）共享的编译产物缓存。
// compiler.Compile 对相同 GX 源码是纯函数，结果可安全跨请求共享；容量固定防止
// 编辑过程中无限增长。诊断编译走独立路径，不经过此缓存。
type compileCache struct {
	mu   sync.Mutex
	srcs []string                    // LRU 顺序，末尾最新
	res  map[string]*compiler.Result // 只缓存成功产物
}

const compileCacheCap = 4

var queryCompileCache = &compileCache{res: map[string]*compiler.Result{}}

// compile 命中缓存直接返回，否则编译并缓存成功产物（编译在锁外并行）。
func (c *compileCache) compile(src string) (*compiler.Result, error) {
	c.mu.Lock()
	if r := c.res[src]; r != nil {
		for i, s := range c.srcs {
			if s == src {
				c.srcs = append(c.srcs[:i], c.srcs[i+1:]...)
				break
			}
		}
		c.srcs = append(c.srcs, src)
		c.mu.Unlock()
		return r, nil
	}
	c.mu.Unlock()
	res, err := compiler.Compile("input.gx", src)
	if err == nil && res != nil {
		c.mu.Lock()
		if len(c.srcs) >= compileCacheCap {
			delete(c.res, c.srcs[0])
			c.srcs = c.srcs[1:]
		}
		c.srcs = append(c.srcs, src)
		c.res[src] = res
		c.mu.Unlock()
	}
	return res, err
}

// navCompile 把 .gx 光标坐标（0 基行；character 指向光标之后）映射到生成 Go 中
// "光标前一字符"的字节偏移，并回传编译产物（SourceMap 供回投）。失败即 false。
func navCompile(gxSrc string, line, character int) (int, *compiler.Result, bool) {
	if character <= 0 {
		return 0, nil, false
	}
	ls := strings.Split(gxSrc, "\n")
	if line < 0 || line >= len(ls) || character > len(ls[line]) || !navIdentByte(ls[line][character-1]) {
		return 0, nil, false
	}
	res, err := queryCompileCache.compile(gxSrc)
	if err != nil || res == nil || res.GoSource == "" || res.InvalidGo || res.SourceMap == nil {
		return 0, nil, false
	}
	gp, ok := res.SourceMap.GxToGo(line+1, character)
	if !ok {
		return 0, nil, false
	}
	o := typecheck.ByteOffset(res.GoSource, gp.Line, gp.Column)
	if o < 0 || o >= len(res.GoSource) || !navIdentByte(res.GoSource[o]) {
		return 0, nil, false
	}
	return o, res, true
}

// navCursor 只需 go 源码文本的调用方便捷形态。
func navCursor(gxSrc string, line, character int) (int, string, bool) {
	o, res, ok := navCompile(gxSrc, line, character)
	if !ok {
		return 0, "", false
	}
	return o, res.GoSource, true
}

// typedDefinition 外部（std）符号 → 本机 GOROOT 真实文件 file:// URI；
// 本地符号留给符号表（同文档 .gx 坐标回跳更准），磁盘不存在的路径不伪造。
func (s *Server) typedDefinition(gxSrc string, line, character int) (Location, bool) {
	off, goSrc, ok := navCursor(gxSrc, line, character)
	if !ok {
		return Location{}, false
	}
	in := s.navImporter()
	if in == nil {
		return Location{}, false
	}
	d, ok := in.Definition(goSrc, off+1)
	if !ok || d.Pkg == "" {
		return Location{}, false
	}
	abs := filepath.Join(runtime.GOROOT(), "src", filepath.FromSlash(d.Pkg), d.File)
	if _, err := os.Stat(abs); err != nil {
		return Location{}, false
	}
	return Location{
		URI: pathToFileURI(abs),
		Range: Range{
			Start: Position{Line: d.Line - 1, Character: d.Col - 1},
			End:   Position{Line: d.Line - 1, Character: d.Col - 1},
		},
	}, true
}

// typedHover 符号表缺席时用真实签名兜底（std 符号 hover 的核心增量）。
func (s *Server) typedHover(gxSrc string, line, character int) (Hover, bool) {
	off, goSrc, ok := navCursor(gxSrc, line, character)
	if !ok {
		return Hover{}, false
	}
	in := s.navImporter()
	if in == nil {
		return Hover{}, false
	}
	// 语义确认：仅方法调用才补真实方法签名。字符串守卫 isSelectorCall 只能确认
	// "左边 . 右边 ("，无法区分 cfg.Handler()（函数类型字段）这类伪方法调用。
	// go/types Selections 判定 MethodVal/MethodExpr 才放行，FieldVal 交还符号表。
	if !in.IsMethodCallAt(goSrc, off+1) {
		return Hover{}, false
	}
	sig, where, ok := in.TypeInfo(goSrc, off+1)
	if !ok || sig == "" {
		return Hover{}, false
	}
	// 取完整标识符（左右都扩到边界）。旧实现只向左回退、右边界截在光标处，
	// 光标落在名字中间时会显示半截符号（如 fmt.Println 显示成 **Prin**）。
	start := off
	for start > 0 && navIdentByte(goSrc[start-1]) {
		start--
	}
	end := off + 1
	for end < len(goSrc) && navIdentByte(goSrc[end]) {
		end++
	}
	value := "**" + goSrc[start:end] + "** — `" + sig + "`"
	if where != "" {
		value += "\n\n_" + where + "_"
	}
	return Hover{Contents: MarkupContent{Kind: "markdown", Value: value}}, true
}

var (
	navPkgsOnce sync.Once
	navPkgs     []string
)

// diskPkgNames GOROOT/src 顶层可导入包清单（cmd/vendor/internal/点开头剔除）。
func diskPkgNames() []string {
	navPkgsOnce.Do(func() {
		gr := runtime.GOROOT()
		if gr == "" {
			return
		}
		entries, err := os.ReadDir(filepath.Join(gr, "src"))
		if err != nil {
			return
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			n := e.Name()
			if n == "cmd" || n == "vendor" || n == "internal" || strings.HasPrefix(n, "_") || strings.HasPrefix(n, ".") {
				continue
			}
			navPkgs = append(navPkgs, n)
		}
	})
	return navPkgs
}

// navImportItems：GOROOT 包清单前缀过滤。
func navImportItems(prefix string) []CompletionItem {
	items := make([]CompletionItem, 0, 16)
	for _, p := range diskPkgNames() {
		if !strings.HasPrefix(p, prefix) {
			continue
		}
		items = append(items, CompletionItem{Label: p, Kind: 9, Detail: "std"})
		if len(items) >= 60 {
			break
		}
	}
	return items
}
