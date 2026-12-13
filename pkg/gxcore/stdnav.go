package gxcore

// stdnav —— 跨 std/外部包符号的类型层导航（hover 真实签名 + 跳转到 GOROOT 源码）。
//
// 背景：gxcore 的精确语义图只解析工作区内的符号；对 fmt.Sprintf 这类 std 符号，
// 引用没有 RefToDef 边，Query.Hover/Definition 按设计返回 nil，交由调用方回退类型图。
// 桌面 goxlsp.LSP 已有这套回退（internal/lsp typedHover/typedDefinition：GX→Go 降级
// + sourcemap + go/types GOROOT DiskLookup），但走 gxserver 的 IDE（PSI/byId）链路
// 没有对应入口，导致跨包符号 hover/跳转为空。
//
// 本文件把这套能力收口到 gxcore public API，使 LSP 与 PSI 两条链路同源共用：
//   - StdHover(src, off)：返回 std 符号的真实签名（如 func(format string, a ...any) string）；
//   - StdDefinition(src, off)：返回 std 符号在 GOROOT 中的真实声明文件与行列。
//
// 架构纪律：
//   - 数据源是 go/types + GOROOT 磁盘（唯一权威类型底座），非按名全局扫描；
//   - GX→Go 走 syntax.Compile 现有管线 + sourcemap，不从 Go AST 反推 GX 结构树；
//   - 零行为回归：GOROOT 不可达 / 编译失败 / 非 std 符号 / 用户包内符号一律返回 nil，
//     由调用方维持原语义图结果。
//
// 该 API 只产出与协议无关的语义结构，不含 LSP/PSI 的 DTO 类型。

import (
	"path/filepath"
	"runtime"
	"sync"

	"github.com/robertpanvip/gox-core/internal/gxquery"
	"github.com/robertpanvip/gox-core/internal/gxsymbol"
	"github.com/robertpanvip/gox-core/internal/typecheck"
	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// StdHoverResult 是 std 符号 hover 的类型层结果。
type StdHoverResult struct {
	Name      string // 完整标识符（如 Sprintf）
	Signature string // go/types 真实签名（如 func(format string, a ...any) string）
	Where     string // 声明位置提示（如 fmt/print.go:229），无则空串
	Markdown  string // 组装好的 hover 文本（**name** — `sig` + where），可直接展示
}

// StdDefResult 是 std 符号跳转定义的类型层结果（GOROOT 真实文件）。
type StdDefResult struct {
	Name string // 符号名
	File string // GOROOT 下的绝对路径（filepath.Join(GOROOT, "src", pkg, file)）
	Line int    // 1 基行
	Col  int    // 1 基列
}

// stdResolver 是进程级惰性单例：std 类型图（GOROOT 闭包）只建一次，跨查询复用。
// 与 internal/lsp.Server.typeImporter / goxlsp.Session.timp 同源同策略。
type stdResolver struct {
	mu      sync.Mutex
	im      *typecheck.Importer
	ready   bool
	root    string
	compile *stdCompileCache
}

// stdCompileCache 缓存 GX 源码的降级产物（GoSource + SourceMap），命中即省一次整篇转译。
// 固定容量防止编辑过程中无限增长。
type stdCompileCache struct {
	mu   sync.Mutex
	srcs []string
	res  map[string]*compiler.CompileResult
}

const stdCompileCacheCap = 8

func (c *stdCompileCache) get(src string) (*compiler.CompileResult, bool) {
	c.mu.Lock()
	if r := c.res[src]; r != nil {
		c.mu.Unlock()
		return r, true
	}
	c.mu.Unlock()

	r, err := compiler.Compile("input.gx", src)
	if err != nil || r == nil || r.InvalidGo || r.GoSource == "" || r.SourceMap == nil {
		return nil, false
	}
	c.mu.Lock()
	if len(c.srcs) >= stdCompileCacheCap {
		delete(c.res, c.srcs[0])
		c.srcs = c.srcs[1:]
	}
	c.srcs = append(c.srcs, src)
	c.res[src] = r
	c.mu.Unlock()
	return r, true
}

var globalStdResolver = &stdResolver{
	root:    runtime.GOROOT(),
	compile: &stdCompileCache{res: map[string]*compiler.CompileResult{}},
}

// importer 惰性创建 GOROOT 类型图；GOROOT 不可达返回 nil（零行为回归安全阀）。
func (r *stdResolver) importer() *typecheck.Importer {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ready {
		return r.im
	}
	r.ready = true
	if r.root == "" {
		return nil
	}
	r.im = typecheck.NewImporter(typecheck.DiskLookup(filepath.Join(r.root, "src"), runtime.GOOS, runtime.GOARCH))
	return r.im
}

// goOffset 把 GX 源码的字节偏移映射到 Go 源码偏移，并校验落点是标识符。
func (r *stdResolver) goOffset(src string, off int) (goSrc string, goOff int, ok bool) {
	if off < 0 || off >= len(src) || !gxsymbol.IdentByte(src[off]) {
		return "", 0, false
	}
	res, ok := r.compile.get(src)
	if !ok {
		return "", 0, false
	}
	// 字节偏移 → 0 基行列（gxquery.GoOffset 接收 0 基 line、1 基点后列）。
	q := NewQuery(src)
	lc := q.lineCol(off)
	goOff, ok = gxquery.GoOffset(res.SourceMap, res.GoSource, lc.Line, lc.Col+1, gxsymbol.IdentByte)
	if !ok {
		return "", 0, false
	}
	return res.GoSource, goOff, true
}

// StdHover 查询 GX 源码 gxByteOffset 处 std/外部符号的真实 hover。
// off 为 0 基 UTF-8 字节偏移，指向标识符内任一字节。非 std 符号返回 nil。
func StdHover(src string, off int) *StdHoverResult {
	r := globalStdResolver
	im := r.importer()
	if im == nil {
		return nil
	}
	goSrc, goOff, ok := r.goOffset(src, off)
	if !ok {
		return nil
	}
	// 只服务 std/外部符号：用户包内符号（降级后 within userPkgPath）的声明 Pkg 为空，
	// 必须交还 gxcore 精确语义图处理，避免两处给出不一致文本。
	d, dok := im.Definition(goSrc, goOff+1)
	if !dok || d.Pkg == "" {
		return nil
	}
	sig, where, ok := im.TypeInfo(goSrc, goOff+1)
	if !ok || sig == "" {
		return nil
	}
	start, end := gxquery.IdentBounds(goSrc, goOff, gxsymbol.IdentByte)
	name := goSrc[start:end]
	return &StdHoverResult{
		Name:      name,
		Signature: sig,
		Where:     where,
		Markdown:  gxquery.MethodHoverValue(name, sig, where),
	}
}

// StdDefinition 查询 GX 源码 gxByteOffset 处 std/外部符号在 GOROOT 的声明位置。
// 用户包内符号（Decl.Pkg 为空）返回 nil，交给 gxcore 精确语义图处理。
func StdDefinition(src string, off int) *StdDefResult {
	r := globalStdResolver
	im := r.importer()
	if im == nil {
		return nil
	}
	goSrc, goOff, ok := r.goOffset(src, off)
	if !ok {
		return nil
	}
	d, ok := im.Definition(goSrc, goOff+1)
	if !ok || d.Pkg == "" || d.File == "" {
		return nil
	}
	start, end := gxquery.IdentBounds(goSrc, goOff, gxsymbol.IdentByte)
	abs := filepath.Join(r.root, "src", filepath.FromSlash(d.Pkg), d.File)
	return &StdDefResult{Name: goSrc[start:end], File: abs, Line: d.Line, Col: d.Col}
}
