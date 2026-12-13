package gxcore

// 编辑器能力统一核心（Completion / SignatureHelp）。
//
// 与导航 API（Definition/References/...）同源于 gxcore 精确语义图：
//   - Completion：点号上下文解析 receiver（包别名 / 具名类型 / 链式），列出
//     包 pub 成员、类型方法、struct 字段；无法解析（std/universe）返回 nil，
//     由调用方（LSP/PSI）回退 typecheck + GOROOT，零行为回归。
//   - SignatureAt：光标在实参位置（`(` / `,` 后）反查被调函数，用
//     syntax.Bindings 已有的 FuncSigRaw 给出参数类型与返回类型，并算
//     当前活动参数下标。
//
// 这里只产出语义结构，不含 LSP/PSI 协议类型——保持 LSP 与 PSI 同源共用。

import (
	"strings"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// CompletionItem 是一条语义补全候选。
type CompletionItem struct {
	Name   string     // 插入名（GX 侧原名，小写）
	Kind   SymbolRole // 语义类别（RoleFunction/RoleType/RoleVariable/RoleEnum）
	Detail string     // 简述（类型文本 / "method" / "field"）
}

// Completion 在 (uri,line,byteCol) 的点号上下文返回成员候选。
//
// byteCol 为 0 基 UTF-8 字节列（与 Workspace 其它 API 一致）。
// 无法识别 receiver 或候选为空时返回 nil，调用方应回退到 std/符号表路径。
func (w *Workspace) Completion(uri string, line, byteCol int) []CompletionItem {
	g := w.groupFor(uri)
	if g == nil {
		return nil
	}
	off, ok := g.globalOffset(uri, line, byteCol)
	if !ok {
		return nil
	}
	src := g.src

	// 光标回退越过已敲的标识符前缀，定位点号。
	j := off - 1
	for j >= 0 && isIdentByte(src[j]) {
		j--
	}
	if j < 0 || src[j] != '.' {
		return nil
	}
	dot := j // 点号全局偏移

	// 点号左侧紧邻标识符，供形态A（包别名）与简单 receiver 回退使用。
	// 调用链 `makeThing().` 左侧是 ')' 而非标识符，此时 recv 为空，
	// 但形态B 的 receiverTypeKeyAt 能解析，故不能在此提前返回。
	e := dot - 1
	for e >= 0 && (src[e] == ' ' || src[e] == '\t') {
		e--
	}
	recv := ""
	recvOff := -1
	if e >= 0 {
		s := e
		for s >= 0 && isIdentByte(src[s]) {
			s--
		}
		if s < e {
			recv = src[s+1 : e+1]
			recvOff = s + 1
		}
	}
	if e < 0 {
		return nil
	}

	// 形态A：包别名 `f.` → 列出被导入包的 pub 声明。
	if recv != "" {
		if bd := g.q.Sema.bindings.ResolveAt(recv, syntaxapi.Pos{Offset: recvOff}); bd != nil && bd.ImportPath != "" {
			if tg := w.groupForImportPath(bd.ImportPath); tg != nil {
				return pubCompletions(tg)
			}
			return nil
		}
	}

	// 形态B：变量/类型/链式 receiver → 类型方法 + struct 字段 + 接口方法。
	// 先复用 receiverTypeKeyAt（与 Definition/Hover 同源）解析链式形态：
	//   - b.inner.        字段链（struct 字段类型表）
	//   - makeThing().    调用链（FuncResult 返回类型）
	//   - t.              简单变量/参数（Bindings.Type）
	// 包别名形态A 已在上文优先返回，不会落到这里（BkImport 无 Type）。
	// 链式解析失败时回退 resolveReceiver，保留「类型名直接解析」能力
	// （如 `Thing.` 补全该类型方法，此时无变量绑定，只有类型名）。
	key := w.receiverTypeKeyAt(g, dot, map[typeKey]bool{})
	if key == nil && recv != "" {
		key = w.resolveReceiver(g, recv, recvOff)
	}
	if key == nil {
		return nil
	}
	idx := w.types[key.pkg]
	if idx == nil {
		idx = w.types[g.identity] // 别名/未限定类型回退到本组
	}
	if idx == nil {
		return nil
	}
	var out []CompletionItem
	// 该类型的方法（含跨文件、本包可见的全部方法）。
	if mm := idx.methods[key.name]; mm != nil {
		for name, mi := range mm {
			if name == "" {
				continue
			}
			out = append(out, CompletionItem{Name: name, Kind: RoleFunction, Detail: "method"})
			_ = mi
		}
	}
	// struct 字段。
	if td := idx.types[key.name]; td != nil {
		for name, typ := range td.fields {
			if name == "" {
				continue
			}
			out = append(out, CompletionItem{Name: name, Kind: RoleVariable, Detail: typ})
		}
	}
	if len(out) == 0 {
		return nil
	}
	sortCompletions(out)
	return out
}

// resolveReceiver 把点号左侧标识符解析为类型 key：先查变量绑定 Type，
// 再当作类型名直接解析（含别名展开）。
func (w *Workspace) resolveReceiver(g *wsGroup, name string, off int) *typeKey {
	if bd := g.q.Sema.bindings.ResolveAt(name, syntaxapi.Pos{Offset: off}); bd != nil && bd.Type != "" {
		if k := w.resolveTypeRefDepth(g, bd.Type, off, map[typeKey]bool{}); k != nil {
			return k
		}
	}
	return w.resolveTypeRefDepth(g, name, off, map[typeKey]bool{})
}

// pubCompletions 列出一个包的全部 pub 声明作为补全候选。
func pubCompletions(g *wsGroup) []CompletionItem {
	if len(g.pubDecls) == 0 {
		return nil
	}
	out := make([]CompletionItem, 0, len(g.pubDecls))
	for name, d := range g.pubDecls {
		out = append(out, CompletionItem{Name: name, Kind: d.role, Detail: detailForRole(d.role)})
	}
	sortCompletions(out)
	return out
}

func detailForRole(r SymbolRole) string {
	switch r {
	case RoleFunction:
		return "func"
	case RoleType:
		return "type"
	case RoleEnum:
		return "enum"
	case RoleParameter:
		return "param"
	default:
		return "var"
	}
}

func sortCompletions(items []CompletionItem) {
	// 简单稳定排序：按 Kind 分组、组内按名字，保证输出确定（便于测试与缓存）。
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && lessCompletion(items[j], items[j-1]); j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}
}

func lessCompletion(a, b CompletionItem) bool {
	if a.Kind != b.Kind {
		return a.Kind < b.Kind
	}
	return a.Name < b.Name
}

// SignatureInfo 是被调函数的签名（与 LSP 解耦）。
type SignatureInfo struct {
	Label       string   // 展示用签名，如 "Add(a int, b int) int"
	Params      []string // 各参数显示文本
	ActiveParam int      // 当前活动参数下标（0 基）
}

// SignatureAt 在实参位置解析被调函数签名。光标前一非空字符必须是 '(' 或 ','。
// 用户包内函数/方法走 Bindings 精确签名；未知（std/universe）返回 nil 回退。
func (w *Workspace) SignatureAt(uri string, line, byteCol int) *SignatureInfo {
	g := w.groupFor(uri)
	if g == nil {
		return nil
	}
	off, ok := g.globalOffset(uri, line, byteCol)
	if !ok {
		return nil
	}
	src := g.src

	// 光标前的有效字符必须是 '(' 或 ','（允许尾部空白）。
	k := off
	for k > 0 && (src[k-1] == ' ' || src[k-1] == '\t') {
		k--
	}
	if k <= 0 || (src[k-1] != '(' && src[k-1] != ',') {
		return nil
	}
	open := k - 1 // '(' 或 ',' 的位置；统一向左找匹配的函数名

	// 从 open 向左 ⼀路收集到 '('，再取被调函数名。
	p := open
	depth := 0
	for p >= 0 {
		ch := src[p]
		if ch == ')' {
			depth++
		} else if ch == '(' {
			if depth == 0 {
				break
			}
			depth--
		}
		p--
	}
	if p < 0 {
		return nil
	}
	lp := p // '(' 的位置
	// 函数名：'(' 左侧标识符；支持 `f.Add(` 取 Add，并解析包别名到目标组。
	e := lp - 1
	for e >= 0 && (src[e] == ' ' || src[e] == '\t') {
		e--
	}
	s := e
	for s >= 0 && isIdentByte(src[s]) {
		s--
	}
	if s >= e {
		return nil
	}
	fname := src[s+1 : e+1]
	nameOff := s + 1

	// 若 `alias.fn(`，切到被导入包组查签名。
	bd := g.q.Sema.bindings.ResolveAt(fname, syntaxapi.Pos{Offset: nameOff})
	sg := g
	if bd != nil && bd.ImportPath != "" {
		if alt := w.groupForImportPath(bd.ImportPath); alt != nil {
			sg = alt
		} else {
			return nil
		}
	}

	// 取实参段数（顶层逗号）算活动参数。
	active := 0
	segDepth := 0
	for i := lp + 1; i < k; i++ {
		switch src[i] {
		case '(', '[', '{':
			segDepth++
		case ')', ']', '}':
			if segDepth > 0 {
				segDepth--
			}
		case ',':
			if segDepth == 0 {
				active++
			}
		}
	}

	// 从 Bindings 取参数/返回类型；funcSigs 未收录返回 nil 回退。
	n := sg.q.Sema.bindings.FuncParamCount(fname)
	if n < 0 {
		return nil
	}
	params := make([]string, 0, n)
	for i := 0; i < n; i++ {
		params = append(params, strings.TrimSpace(sg.q.Sema.bindings.FuncParamAt(fname, i)))
	}
	res := strings.TrimSpace(sg.q.Sema.bindings.FuncResult(fname))
	label := fname + "(" + strings.Join(params, ", ") + ")"
	if res != "" {
		label += " " + res
	}
	if active >= len(params) {
		active = len(params) - 1
	}
	if active < 0 {
		active = 0
	}
	return &SignatureInfo{Label: label, Params: params, ActiveParam: active}
}
