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

	"github.com/robertpanvip/gox-core/internal/gxquery"
	"github.com/robertpanvip/gox-core/internal/gxsymbol"
	"github.com/robertpanvip/gox-core/internal/typecheck"
	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// navIdentByte 薄转发到共享标识符规则（阶段 4：消除第四套重复实现）。
func navIdentByte(b byte) bool {
	return gxsymbol.IdentByte(b)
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

// queryCompileCache 是编译产物共享缓存：查询入口（completion/navigation/
// signature）与 didChange 快路径诊断（compileAndCheckFast）都走这里。
// syntax.Compile 对相同 GX 源码是纯函数、Result 对下游只读，可安全跨路径
// 共享——编辑器在 didChange 后紧接着的 hover/补全编译的是同一份源码，命中即
// 省一次整篇转译。容量固定防止编辑过程中无限增长；深路径 go build 检查仍走
// 独立路径（compileAndCheckCtx），不经过此缓存。
type compileCache struct {
	mu   sync.Mutex
	srcs []string                           // LRU 顺序，末尾最新
	res  map[string]*compiler.CompileResult // 只缓存成功产物
}

// compileCacheCap 从 4 提到 16：容量 4 时，一次编辑后的「快路径诊断 + hover +
// completion + definition」交替就足以把条目全部挤出，命中率极低。16 覆盖一次
// 编辑会话的多个稳定版本，且每个 Result 主要是 GoSource 文本，内存开销可控。
const compileCacheCap = 16

var queryCompileCache = &compileCache{res: map[string]*compiler.CompileResult{}}

// compile 命中缓存直接返回，否则编译并缓存成功产物（编译在锁外并行）。
func (c *compileCache) compile(src string) (*compiler.CompileResult, error) {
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
func navCompile(gxSrc string, line, character int) (int, *compiler.CompileResult, bool) {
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
	// GX→Go 光标映射走共享实现（阶段 3），与 WASM typedCursorPosRaw 同一算法。
	o, ok := gxquery.GoOffset(res.SourceMap, res.GoSource, line, character, navIdentByte)
	if !ok {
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
	// 取完整标识符（左右都扩到边界）+ 组装 markdown，均由 gxquery 共享实现
	// （阶段 3）：避免与 WASM 端各写一遍导致半截符号等分叉。
	start, end := gxquery.IdentBounds(goSrc, off, navIdentByte)
	value := gxquery.MethodHoverValue(goSrc[start:end], sig, where)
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
