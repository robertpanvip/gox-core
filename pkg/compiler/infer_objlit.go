// infer_objlit.go —— 匿名对象字面量 `{ field: value }` 的期望类型推断。
//
// 用户钦定方向：不为匿名对象字面量新建专门节点类型，也不在 emit 阶段偷看 token。
// 建树时把它识别成 NCompositeLit（复用结构体字面量节点），在 InferTypes 阶段就
// 依据父上下文把期望类型推断出来，旁挂到节点 InferredType（AST 只读旁挂）。
// emit 只读这个旁挂结果，给 `{...}` 加类型前缀。
//
// 期望类型来源（与 syntax.resolveExpectType 的调用/返回档对齐）：
//   - 调用实参 f({...})：被调函数对应形参类型；
//   - return {...}：所在函数的返回类型；
//   - var p T = {...}：声明的显式类型；
//   - p = {...}：赋值左值声明的类型。
//
// 无有效期望类型（any / interface{} / 查不到声明）→ 返回 Unknown，emit 走默认
// 原样输出 `{...}`，与 compiler 退化为匿名 struct 之外的情况保持零影响。

package compiler

import (
	"strings"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// isAnonObjectLit 判断 NCompositeLit 是否为匿名对象字面量 `{...}`（首有效叶是 '{'）。
// 区别于具名 T{...}（首叶是类型标识）、[]T{...}（首叶 '['）、map[K]V{...}（首叶 'map'）。
func isAnonObjectLit(n *Node) bool {
	if n == nil || n.Kind != NCompositeLit || len(n.Children) == 0 {
		return false
	}
	for _, c := range n.Children {
		if c.Kind == NTrivia {
			continue
		}
		return c.Kind == NPunct && c.Text() == "{"
	}
	return false
}

// objectLitExpectType 从匿名对象字面量的父上下文推断期望类型。
// 只读取树（视图、Bind、父指针），不改任何节点。
func (e *inferEngine) objectLitExpectType(n *Node) TypeInfo {
	if n == nil || n.Parent == nil {
		return unknownType()
	}
	p := n.Parent
	switch p.Kind {
	case NParen:
		// 调用实参：NParen 的父是 NCall。
		call := p.Parent
		if call == nil || call.Kind != NCall {
			return unknownType()
		}
		return e.callArgExpectType(call, p, n)
	case NReturn:
		// return {...}：向上找所在函数（跳过 NFuncLit 之外的中间节点）。
		fn := enclosingNamedFunc(p)
		if fn == nil {
			return unknownType()
		}
		t := e.funcReturn(fn)
		return expectableType(t)
	case NVar:
		// var p T = {...}：显式声明类型。
		if v, ok := p.View.(*VarView); ok && v.Type != nil {
			return expectableType(TypeOf(v.Type))
		}
	case NAssign:
		// p = {...} / p := {...}：先取左值类型（Bind 指向的声明类型）。
		if v, ok := p.View.(*AssignView); ok && len(v.LHS) > 0 {
			if t := expectableType(e.exprType(v.LHS[0])); known(t) {
				return t
			}
			// 短声明 `p := {...}`（或左值不可判定）：左值尚无声明类型，
			// 回退到从字段值反推匿名 struct（对齐 syntax.buildAnonymousStructType
			// 在「无期望类型」档生成 struct{ name T; ... } 的行为）。
			return e.inferAnonStructType(n)
		}
	case NCompositeLit:
		// 嵌套对象字面量 f({in:{a:1}})：内层 {...} 的父是外层匿名对象字面量。
		// 从父的期望类型（前序遍历已先旁挂）+ 本字段的字段名查结构体字段表。
		if !p.HasInferredType || !known(p.InferredType) {
			return unknownType()
		}
		field := anonLitFieldName(p, n)
		if field == "" {
			return unknownType()
		}
		b := e.r.FieldBinding(typeKey(p.InferredType), field)
		if b == nil {
			return unknownType()
		}
		return expectableType(b.Type)
	}
	return unknownType()
}

// inferAnonStructType 从匿名对象字面量 `{ name: v1, age: v2 }` 的字段值反推
// 匿名 Go struct 类型（对齐 syntax.buildAnonymousStructType）。字段值子节点在建树
// 阶段已旁挂推断类型，这里只读 e.exprType；判不出的字段降级 any。
//
// 同时保留两种投影，消费方各取所需：
//   - Fields：结构化字段（名 + TypeInfo），emit 侧据此逐字段降级 pub 类型名（P → p_P）。
//     嵌套 struct / map / slice / array / pointer 都由 TypeInfo 结构表达，不再靠
//     切分 `struct{ name T; ... }` 文本（后者遇到嵌套 struct 的内层 '; ' 会误切）。
//   - Text：规范化文本，供 String()/typeKey 等既有键比较使用，格式与旧版一致，零行为回归。
func (e *inferEngine) inferAnonStructType(n *Node) TypeInfo {
	if n == nil || n.Kind != NCompositeLit {
		return unknownType()
	}
	var parts []string
	var fields []StructField
	// 字段形如 ident("name") punct(":") trivia value；按 Children 顺序扫，
	// 遇到 NIdent 后跟 ':' 即字段名，取冒号后的首个非 trivia 节点为值。
	ch := n.Children
	for i := 0; i < len(ch); i++ {
		if ch[i].Kind != NIdent || ch[i].Name == "" {
			continue
		}
		// 下一个非 trivia 必须是 ':'。
		j := i + 1
		for j < len(ch) && ch[j].Kind == NTrivia {
			j++
		}
		if j >= len(ch) || ch[j].Kind != NPunct || ch[j].Text() != ":" {
			continue
		}
		// 冒号后的首个非 trivia 是值节点。
		k := j + 1
		for k < len(ch) && ch[k].Kind == NTrivia {
			k++
		}
		if k >= len(ch) {
			continue
		}
		t := e.exprType(ch[k])
		ft := t
		if !known(t) {
			ft = namedType("any")
		}
		parts = append(parts, ch[i].Name+" "+ft.String())
		fields = append(fields, StructField{Name: ch[i].Name, Type: ft})
	}
	if len(fields) == 0 {
		return unknownType()
	}
	text := "struct{ " + strings.Join(parts, "; ") + " }"
	return TypeInfo{Kind: TStruct, Text: text, Fields: fields}
}

// anonLitFieldName 在对象字面量 parent 的 Children 里找值节点 val 对应的字段名。
// 建树后字段形如：ident("in") punct(":") [trivia] val；从 val 往前跳过 trivia/标点，
// 最近的标识符叶即字段名。找不到（如值是数组元素）返回空串，内层走默认原样输出。
func anonLitFieldName(parent, val *Node) string {
	for i := len(parent.Children) - 1; i >= 0; i-- {
		c := parent.Children[i]
		if c != val {
			continue
		}
		for j := i - 1; j >= 0; j-- {
			cj := parent.Children[j]
			if cj.Kind == NTrivia || cj.Kind == NPunct {
				continue
			}
			if cj.Kind == NIdent {
				return cj.Name
			}
			return "" // 值不在直接字段位置（如数组元素）
		}
		return ""
	}
	return ""
}

// callArgExpectType 在调用节点上按实参序号取被调函数的形参类型。
// 只处理直接标识符 callee（f({...})）；selector 调用（pkg.f / x.m）暂不处理。
func (e *inferEngine) callArgExpectType(call, paren, arg *Node) TypeInfo {
	cv, ok := call.View.(*CallView)
	if !ok || cv.Callee == nil {
		return unknownType()
	}
	// selector 方法调用（recv.method({...})）：从 receiver 构造调用查外部包方法签名。
	if cv.Callee.Kind == NSelector {
		return e.selectorArgExpectType(call, paren, arg)
	}
	if cv.Callee.Kind != NIdent || cv.Callee.Name == "" {
		return unknownType()
	}
	bd := e.r.LookupFrom(cv.Callee, cv.Callee.Text())
	if bd == nil || bd.Kind != BFunc || bd.Decl == nil || bd.Decl.Kind != NFunc {
		return unknownType()
	}
	fv, ok := bd.Decl.View.(*FuncView)
	if !ok || len(fv.ParamsList) == 0 {
		return unknownType()
	}
	// 实参序号：按 NParen 内的顶层逗号切分，找到 arg 落在第几段。
	idx := anonArgIndex(paren, arg)
	if idx < 0 || idx >= len(fv.ParamsList) || fv.ParamsList[idx].Type == nil {
		return unknownType()
	}
	return expectableType(TypeOf(fv.ParamsList[idx].Type))
}

// anonArgIndex 返回 arg 在调用实参括号里的序号（0 起）。
// 只在 NCompositeLit 实参的推断路径使用：数它之前出现的顶层逗号个数。
// 建树后每个实参已经是独立子节点（内部的 ()/{} 都在各自子树里），NParen 顶层
// 只有首尾括号、分隔逗号、实参节点与 trivia，故直接数逗号即可。
func anonArgIndex(paren, arg *Node) int {
	idx := 0
	for _, c := range paren.Children {
		if c == arg {
			return idx
		}
		if isPunctText(c, ",") {
			idx++
		}
	}
	return -1
}

// enclosingNamedFunc 向上找最近的具名 NFunc（不是函数字面量）。
func enclosingNamedFunc(n *Node) *Node {
	for p := n; p != nil; p = p.Parent {
		if p.Kind == NFunc {
			return p
		}
		if p.Kind == NFuncLit || p.Kind == NLambda {
			return nil // 函数字面量体内的 return 不属于具名函数声明
		}
	}
	return nil
}

// expectableType 过滤掉不可作为对象字面量期望类型的形态：
// any / interface{} / 未知 → Unknown（compiler 对 these 生成匿名 struct，不在本档）。
func expectableType(t TypeInfo) TypeInfo {
	if !known(t) {
		return unknownType()
	}
	s := strings.ReplaceAll(strings.TrimSpace(t.String()), " ", "")
	if s == "any" || s == "interface{}" {
		return unknownType()
	}
	return t
}

// selectorArgExpectType 处理 selector 方法调用的裸对象字面量实参期望类型：
// `handle.render(() => ..., {title:...})` → 找 handle 的构造调用 `handle := app.use(...)`
// → 查外部包 app 的 Use 返回类型 Handle → Handle.Render 的第 argIdx 参数类型。
// 对齐 syntax.objectlit.inferArgExpectType 的 selector/varCtorCall 分支。
func (e *inferEngine) selectorArgExpectType(call, paren, arg *Node) TypeInfo {
	cv, ok := call.View.(*CallView)
	if !ok || cv.Callee == nil || cv.Callee.Kind != NSelector {
		return unknownType()
	}
	sel, ok := cv.Callee.View.(*SelectorView)
	if !ok || sel.Base == nil || sel.Base.Kind != NIdent || sel.Field == nil {
		return unknownType()
	}
	recvName, method := sel.Base.Name, sel.Field.Name
	if recvName == "" || method == "" {
		return unknownType()
	}
	idx := anonArgIndex(paren, arg)
	if idx < 0 {
		return unknownType()
	}
	specs := importSpecs(astRoot(call))

	var pt string
	qualifier := ""
	// 分支一：receiver 是 import 别名（包级函数 pkg.fn({...})，如 app.open({...})）。
	// import 别名不是变量，recvCtorCall 必然找不到构造调用；对齐 syntax 编译器
	// externalFuncParamType 分支（命名前端迁移时曾遗漏）。
	for _, sp := range specs {
		if sp.alias == recvName && sp.path != "" {
			qualifier = recvName
			pt = syntaxapi.ExternalFuncParamType(sp.path, recvName, method, idx)
			break
		}
	}
	// 分支二：receiver 是局部变量构造调用（recv.method({...})，如 handle := app.use(...)）。
	if pt == "" {
		pkgAlias, ctorFn := recvCtorCall(recvName, sel.Base, e.r)
		if pkgAlias != "" && ctorFn != "" {
			importPath := ""
			for _, sp := range specs {
				if sp.alias == pkgAlias {
					importPath = sp.path
					break
				}
			}
			if importPath != "" {
				qualifier = pkgAlias
				// 优先用建树阶段的真实类型查询（go/types，磁盘/wasm 虚拟 FS 同源）；
				// 查不到或不可信时回退文本签名法，保证零行为回归。
				qpt, qok := queryExternalType(importPath, ctorFn, method, idx)
				if qok && qpt != "" {
					pt = qpt
				} else {
					pt = syntaxapi.ExternalMethodParamType(importPath, ctorFn, method, idx)
				}
			}
		}
	}
	if pt == "" {
		return unknownType()
	}
	// 限定结果类型：WindowConfig → app.WindowConfig（源码包别名）。
	if !strings.Contains(pt, ".") && !strings.HasPrefix(pt, "[]") && !strings.HasPrefix(pt, "*") {
		pt = qualifier + "." + pt
	}
	return namedType(pt)
}

// recvCtorCall 找 receiver 变量 recv 的构造调用 `recv := pkg.ctor(...)`：
// 从引用节点沿 Bind.Decl（NVar/NAssign）取右侧首个调用，解析 pkg.ctor。
func recvCtorCall(recv string, ref *Node, r *Resolver) (pkg, ctor string) {
	b := r.LookupFrom(ref, recv)
	if b == nil || b.Decl == nil {
		return "", ""
	}
	d := b.Decl
	// 收集 decl 节点右侧的调用：优先 VarView.Values / AssignView.RHS。
	var vals []*Node
	switch d.Kind {
	case NVar:
		if v, ok := d.View.(*VarView); ok {
			vals = v.Values
		}
	case NAssign:
		if v, ok := d.View.(*AssignView); ok {
			vals = v.RHS
		}
	}
	for _, val := range vals {
		if val == nil || val.Kind != NCall {
			continue
		}
		cv, ok := val.View.(*CallView)
		if !ok || cv.Callee == nil || cv.Callee.Kind != NSelector {
			continue
		}
		sel, ok := cv.Callee.View.(*SelectorView)
		if !ok || sel.Base == nil || sel.Base.Kind != NIdent || sel.Field == nil {
			continue
		}
		return sel.Base.Name, sel.Field.Name
	}
	return "", ""
}

// astRoot 返回节点所属 AST 根（沿 Parent 链）。
func astRoot(n *Node) *Node {
	for n != nil && n.Parent != nil {
		n = n.Parent
	}
	return n
}
