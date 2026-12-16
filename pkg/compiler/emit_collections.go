// emit_collections.go —— GX 集合链式调用降级（对齐 compiler.transformCollections）。
//
// compiler 在源码含链式小写方法调用时做四件事，本文件在只读树上等价实现：
//  1. 切片类型提升 []T → list.List[T]（NSliceType 分发，注入 list import）；
//  2. 方法名大写 .map→.Map / .forEach→.Each / .len→.Len ...（NSelector 分发）；
//  3. 接收者包装 xs.Map(f) → list.Of(xs).Map(f)（仅当 xs 非 list 变量）；
//  4. 相邻 .Map(f).Filter(g) 融合为 .MapFilter(f, g)。
//
// 门控：无链式小写方法调用时，全部变换是空操作（[]T 原样），与 compiler.hasChainMethodCalls 一致。
// 全程只读树：不改 Children/Tok，Print(Parse(src))==src 不变。
package compiler

import "strings"

// gxChainMethods 是 GX 小写方法名 → list.List 上的 Go 方法名（与 compiler.chainMethods 一致）。
var gxChainMethods = map[string]string{
	"map": "Map", "filter": "Filter", "reduce": "Reduce",
	"forEach": "Each",
	"find":    "Find", "findLast": "FindLast",
	"findIndex": "FindIndex", "findLastIndex": "FindLastIndex",
	"some": "Some", "every": "Every",
	"includes": "Includes", "indexOf": "IndexOf", "lastIndexOf": "LastIndexOf",
	"reduceRight": "ReduceRight", "flatMap": "FlatMap",
	"join": "Join", "concat": "Concat", "slice": "Slice", "at": "At",
	"toSorted": "ToSorted", "toReversed": "ToReversed", "with": "With",
	"len": "Len",
}

// gxUpperChainSet 是大写后的方法名集合，含融合产物 MapFilter。
var gxUpperChainSet = func() map[string]bool {
	m := make(map[string]bool, len(gxChainMethods)+1)
	for _, up := range gxChainMethods {
		m[up] = true
	}
	m["MapFilter"] = true
	return m
}()

// listImportLine 是集合降级所需注入的 list 包 import（runtime 永远在 gox-core module 下）。
const listImportLine = `import "github.com/robertpanvip/gox-core/runtime/list"`

// detectCollections 是集合变换的 pre-pass：检测是否含链式小写方法调用，并收集 list 变量。
func detectCollections(root *Node) (bool, map[string]bool) {
	active := false
	listVars := map[string]bool{}
	if root == nil {
		return active, listVars
	}
	// gx:nocollections pragma：源码注释/字符串里出现即跳过全部集合变换
	// （对齐 compiler.hasNoCollectionsPragma 的 strings.Contains 口径）。
	if fv, ok := root.View.(*FileView); ok && strings.Contains(fv.Source, "gx:nocollections") {
		return active, listVars // active 保持 false
	}
	// 第一遍：收集切片变量（bind 类型是 TSlice）。这些才可能承接 GX 集合链式调用。
	walk(root, func(n *Node) bool {
		if n.Kind == NIdent && n.Bind != nil && n.Bind.Type.Kind == TSlice {
			listVars[n.Name] = true
		}
		return true
	})
	// 第二遍：只有「receiver 确实是切片」的 chain 方法调用才开启集合降级。
	// 仅凭方法名字面匹配会把普通 Go 方法（如 dwctxt.find / os.Signal）误判成集合，
	// 进而把整个文件的 []T 降级为 list.List[T]，在 range 等上下文生成非法 Go。
	isSliceReceiver := func(base *Node) bool {
		if base == nil {
			return false
		}
		if base.Kind == NIdent && listVars[base.Name] {
			return true
		}
		// []int{1,2}.len() 这类直接切片字面量 receiver。
		if base.Kind == NCompositeLit && isSliceCompositeLit(base) {
			return true
		}
		return false
	}
	walk(root, func(n *Node) bool {
		if n.Kind == NSelector {
			if v, ok := n.View.(*SelectorView); ok && v.Field != nil {
				if _, isChain := gxChainMethods[v.Field.Text()]; isChain && isSliceReceiver(v.Base) {
					active = true
				}
			}
		}
		return true
	})
	return active, listVars
}

// ---------- 分发分支 ----------

// isSliceCompositeLit 判断 NCompositeLit 是否为切片字面量 []T{...}（首子是 '[' 散叶）。
func isSliceCompositeLit(n *Node) bool {
	if n == nil || n.Kind != NCompositeLit || len(n.Children) == 0 {
		return false
	}
	i := 0
	for i < len(n.Children) && n.Children[i].Kind == NTrivia {
		i++
	}
	return i < len(n.Children) && n.Children[i].Kind == NPunct && n.Children[i].Text() == "["
}

// emitSliceCompositeLit 把 []T{...} 的类型部分 []T 降级为 list.List[T]，元素原文透传。
func (e *Emitter) emitSliceCompositeLit(n *Node, b *strings.Builder) {
	e.ctx.needListImport()
	// children: '[' [trivia] ']' [trivia] <type> '{' <elems> '}'。
	// 先输出类型部分（']' 之后到 '{' 之前）到 list.List[...] 内，再原样输出 '{...}' 元素。
	closed := false
	// range 头部的复合字面量若含泛型实例化（list.List[T]{...}），Go 解析器会把
	// 字面量的 '{' 与循环体 '{' 混淆，必须加括号消歧：`range (list.List[T]{...})`。
	// 普通上下文不加括号，避免无谓改变生成形态。
	needParen := hasForHeaderAncestor(n)
	if needParen {
		b.WriteString("(")
	}
	b.WriteString("list.List[")
	for _, c := range n.Children {
		if !closed {
			if c.Kind == NPunct && c.Text() == "]" {
				closed = true
			}
			continue
		}
		if c.Kind == NPunct && c.Text() == "{" {
			break
		}
		e.emitNode(c, b) // 元素类型（如 int / []string，含其间 trivia）
	}
	b.WriteString("]")
	// 从 '{' 起原样输出（含元素与 '}'）。
	started := false
	for _, c := range n.Children {
		if !started {
			if c.Kind == NPunct && c.Text() == "{" {
				started = true
			} else {
				continue
			}
		}
		e.emitNode(c, b)
	}
	if needParen {
		b.WriteString(")")
	}
}

// hasForHeaderAncestor 判断节点是否位于 for/range 头部（NForHeader）之内。
func hasForHeaderAncestor(n *Node) bool {
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Kind == NForHeader {
			return true
		}
	}
	return false
}

// emitSliceType 把 []T 降级为 list.List[T]（collectionsActive 时），并登记 list import。
func (e *Emitter) emitSliceType(n *Node, b *strings.Builder) {
	e.ctx.needListImport()
	b.WriteString("list.List[")
	// children 形如 '[' [trivia] ']' [trivia] <type> ...；输出元素类型部分。
	closed := false
	for _, c := range n.Children {
		if !closed {
			if c.Kind == NPunct && c.Text() == "]" {
				closed = true
			}
			continue
		}
		e.emitNode(c, b)
	}
	b.WriteString("]")
}

// chainSelectorUpper 返回选择器尾字段若是链式小写方法名的大写形式，否则空串。
func chainSelectorUpper(n *Node) string {
	if n == nil || n.Kind != NSelector {
		return ""
	}
	v, ok := n.View.(*SelectorView)
	if !ok || v.Field == nil {
		return ""
	}
	return gxChainMethods[v.Field.Text()]
}

// emitChainSelector 输出选择器但把尾字段方法名大写（.map→.Map）。
func (e *Emitter) emitChainSelector(n *Node, b *strings.Builder) {
	v, _ := n.View.(*SelectorView)
	for _, c := range n.Children {
		if v != nil && c == v.Field {
			if up := gxChainMethods[c.Text()]; up != "" {
				b.WriteString(up)
				continue
			}
		}
		e.emitNode(c, b)
	}
}

// emitChainCall 处理集合方法调用的接收者包装与 MapFilter 融合。
// 返回 true 表示已接管该节点输出。
func (e *Emitter) emitChainCall(n *Node, b *strings.Builder) bool {
	cv, ok := n.View.(*CallView)
	if !ok || cv == nil || cv.Callee == nil {
		return false
	}
	callee := cv.Callee
	if callee.Kind != NSelector {
		return false
	}
	sv, _ := callee.View.(*SelectorView)
	if sv == nil || sv.Field == nil {
		return false
	}
	method := chainSelectorUpper(callee)
	if method == "" {
		return false // 不是集合方法调用
	}

	// Map.Filter 融合：.Map(f).Filter(g) → .MapFilter(f, g)。
	if method == "Filter" && sv.Base != nil && sv.Base.Kind == NCall {
		if inner := chainMapCall(sv.Base); inner != nil {
			e.emitMapFilter(inner, n, b)
			return true
		}
	}

	// 接收者包装：裸标识符接收者且非 list 变量、非 import 包名 → list.Of(recv).
	wrap := false
	if sv.Base != nil && sv.Base.Kind == NIdent && sv.Base.Name != "" {
		nm := sv.Base.Name
		if !e.ctx.listVars[nm] && !e.ctx.resolver.isImportAlias(nm) {
			wrap = true
		}
	}
	if wrap {
		e.ctx.needListImport()
		b.WriteString("list.Of(")
		e.emitNode(sv.Base, b)
		b.WriteString(").")
	}
	// 输出方法名（大写）+ 实参。
	e.emitChainSelector(callee, b)
	e.emitCallArgs(cv, b)
	return true
}

// chainMapCall 若 call 是 .Map(f) 集合调用，返回它；否则 nil。
func chainMapCall(call *Node) *Node {
	cv, _ := call.View.(*CallView)
	if cv == nil || cv.Callee == nil || cv.Callee.Kind != NSelector {
		return nil
	}
	if chainSelectorUpper(cv.Callee) == "Map" {
		return call
	}
	return nil
}

// emitMapFilter 把 outer=.Filter(g)（其 Base 是 inner=.Map(f)）输出为 <recv>.MapFilter(f, g)。
func (e *Emitter) emitMapFilter(inner, outer *Node, b *strings.Builder) {
	icv, _ := inner.View.(*CallView)
	ocv, _ := outer.View.(*CallView)
	if icv == nil || ocv == nil {
		return
	}
	isv, _ := icv.Callee.View.(*SelectorView)
	if isv == nil {
		return
	}
	// 接收者（Map 的 base）：非 list 变量的裸标识符包 list.Of，否则原样输出；两种情况都保留接收者前缀。
	if isv.Base != nil {
		if isv.Base.Kind == NIdent && !e.ctx.listVars[isv.Base.Name] && !e.ctx.resolver.isImportAlias(isv.Base.Name) {
			e.ctx.needListImport()
			b.WriteString("list.Of(")
			e.emitNode(isv.Base, b)
			b.WriteString(").")
		} else {
			e.emitNode(isv.Base, b)
			b.WriteString(".")
		}
	}
	b.WriteString("MapFilter(")
	e.emitArgsOnly(icv, b)
	b.WriteString(", ") // 两参之间留空格，对齐 runtime/list.MapFilter 与自检「链式换型」期望
	e.emitArgsOnly(ocv, b)
	b.WriteString(")")
}

// emitCallArgs 输出调用的参数括号（含 '(' ')' 与内部表达式）。
func (e *Emitter) emitCallArgs(cv *CallView, b *strings.Builder) {
	if cv.Paren != nil {
		e.emitNode(cv.Paren, b)
		return
	}
	b.WriteString("(")
	e.emitArgsOnly(cv, b)
	b.WriteString(")")
}

// emitArgsOnly 只输出实参内容（不含括号），逗号分隔。
func (e *Emitter) emitArgsOnly(cv *CallView, b *strings.Builder) {
	for i, a := range cv.Args {
		if i > 0 {
			b.WriteString(",")
		}
		e.emitNode(a, b)
	}
}

// isImportAlias 判断名字是否为 import 别名（避免把 strings.Join 当集合方法）。
func (r *Resolver) isImportAlias(name string) bool {
	if r == nil {
		return false
	}
	for leaf := range r.declLeaves {
		if leaf.Kind == NIdent && leaf.Name == name && leaf.Bind != nil && leaf.Bind.Kind == BImport {
			return true
		}
	}
	return false
}
