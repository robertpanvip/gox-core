// infer.go —— 建树阶段的递归类型推断
//
// 为什么需要它：GX 允许函数省略返回类型，也允许 `var x = fn()` 这类非字面量初值。
// 旧实现只认字面量（inferTypeFromValue），遇到调用一律 TInferred/Unknown；而
// FuncNeedsReturnInfer 只是一个标记，从未真正回填。结果就是「遍历到节点并不知道它是什么」。
//
// 本文件以 scope.go 的 Scope/Bind 为唯一事实来源，做一次【递归 + 记忆化 + 环保护】的
// 推断，并把结果旁挂回树（Node.InferredType / FuncView.InferredReturn / Binding.Type）：
//   - 省略返回类型的函数：从函数体内所有 return 表达式推断，跨调用链式传播；
//   - var / := 声明：从初值推断，初值是调用时递归求被调函数的返回类型；
//   - 二元/一元/选择器/索引/类型断言/复合字面量等表达式形态都能参与推断。
//
// 严格只读 AST：不改 Children、不改 Tok、不改源码文本，故 Print(Parse(src))==src 不变。
// 环检测（in-progress 集合）保证 fib(n){ return fib(n-1)+fib(n-2) } 不会无限递归——
// 环上的那一次查询返回 Unknown，其余可判定的 return 仍能把类型定下来。
package frontast

import "strings"

// ---------------------------------------------------------------------------
// 基础工具
// ---------------------------------------------------------------------------

func unknownType() TypeInfo { return TypeInfo{Kind: TUnknown, Unknown: true} }

func namedType(name string) TypeInfo {
	return TypeInfo{Kind: TNamed, Name: name, Text: name}
}

// known 报告类型是否可用。多返回值以 TUnknown + Elem + Text 表示（沿用 typeOfResultList），
// 故判据是 Unknown=false 且 String 非空，而不是 Kind!=TUnknown。
func known(t TypeInfo) bool { return !t.Unknown && t.String() != "" }

// wrapSigType 把 sig 声明的类型包装成 Signal[T]（已是 Signal 则不重复包）。
func wrapSigType(t TypeInfo, isSig bool) TypeInfo {
	if !isSig || !known(t) || t.Signal || (t.Kind == TGeneric && t.Name == "Signal") {
		return t
	}
	inner := t
	inner.Signal = false
	return TypeInfo{
		Kind: TGeneric, Name: "Signal", Elem: []TypeInfo{inner},
		Text: "Signal[" + inner.String() + "]", Signal: true,
	}
}

// inferExprNodeKind 判断节点是否值得递归推断（比 view.isExprKind 更宽，含一元/索引/断言/函数字面量）。
func inferExprNodeKind(k NodeKind) bool {
	switch k {
	case NIdent, NLit, NBinary, NCall, NSelector, NParen, NCompositeLit,
		NLambda, NUnary, NIndex, NSliceExpr, NTypeAssert, NFuncLit:
		return true
	}
	return false
}

// firstExprNode 返回容器中第一个表达式子节点（跳过 trivia/标点/关键字）。
func firstExprNode(n *Node) *Node {
	if n == nil {
		return nil
	}
	for _, c := range n.Children {
		if c.Kind == NTrivia || c.Kind == NPunct || c.Kind == NKeyword {
			continue
		}
		return c
	}
	return nil
}

// ---------------------------------------------------------------------------
// inferEngine：递归推断的状态载体
// ---------------------------------------------------------------------------

type inferEngine struct {
	r *Resolver

	funcMemo map[*Node]TypeInfo // 函数 → 返回类型（记忆化）
	funcProg map[*Node]bool     // 正在推断的函数（环检测）
	exprMemo map[*Node]TypeInfo // 表达式 → 类型（记忆化）
	varMemo  map[*Node]TypeInfo // var 声明 → 类型（记忆化）
	varProg  map[*Node]bool     // 正在推断的 var（环检测）

	funcsByName map[string][]*Node // 函数名 → 声明（用于方法调用的 receiver 消歧）
}

// InferTypes 对整棵树做一次递归推断并回填。Resolve 在 pass2 之后调用它，
// 因此 Parse 返回的树在「建树阶段」就已经带齐类型信息。
func InferTypes(root *Node, r *Resolver) {
	if root == nil || r == nil {
		return
	}
	e := &inferEngine{
		r:           r,
		funcMemo:    map[*Node]TypeInfo{},
		funcProg:    map[*Node]bool{},
		exprMemo:    map[*Node]TypeInfo{},
		varMemo:     map[*Node]TypeInfo{},
		varProg:     map[*Node]bool{},
		funcsByName: map[string][]*Node{},
	}
	walk(root, func(n *Node) bool {
		if n.Kind == NFunc {
			if v, ok := n.View.(*FuncView); ok && v.Name != nil && v.Name.Name != "" {
				e.funcsByName[v.Name.Name] = append(e.funcsByName[v.Name.Name], n)
			}
		}
		return true
	})

	// 1) 函数返回类型（显式结果直接投影，省略结果递归推断）。
	walk(root, func(n *Node) bool {
		if n.Kind != NFunc {
			return true
		}
		t := e.funcReturn(n)
		e.setNodeType(n, t)
		if v, ok := n.View.(*FuncView); ok {
			if n.FuncNeedsReturnInfer && known(t) {
				v.InferredReturn = t
			}
			if v.Name != nil && v.Name.Bind != nil && known(t) {
				v.Name.Bind.Type = t
			}
		}
		return true
	})

	// 2) var / sig 声明：非字面量初值（尤其调用）递归推断。
	walk(root, func(n *Node) bool {
		if n.Kind != NVar {
			return true
		}
		t := e.varType(n)
		e.setNodeType(n, t)
		if v, ok := n.View.(*VarView); ok {
			for i, leaf := range v.Names {
				lt := t
				if len(v.Names) > 1 && len(t.Elem) == len(v.Names) && t.Text != "" {
					lt = t.Elem[i]
				}
				if leaf.Bind != nil && known(lt) {
					leaf.Bind.Type = lt
				}
				e.setNodeType(leaf, lt)
			}
		}
		return true
	})

	// 3) 短声明 :=：用右值类型刷新绑定的 Type（右值可能是函数调用）。
	walk(root, func(n *Node) bool {
		if n.Kind != NAssign {
			return true
		}
		v, _ := n.View.(*AssignView)
		if v == nil || v.Op == nil || v.Op.Text() != ":=" {
			return true
		}
		for i, lhs := range v.LHS {
			if lhs.Kind != NIdent || lhs.Bind == nil {
				continue
			}
			var rhs *Node
			if len(v.RHS) == 1 {
				rt := e.exprType(v.RHS[0])
				if len(v.LHS) > 1 && len(rt.Elem) == len(v.LHS) && rt.Text != "" {
					if known(rt.Elem[i]) {
						lhs.Bind.Type = rt.Elem[i]
						e.setNodeType(lhs, rt.Elem[i])
					}
					continue
				}
				rhs = v.RHS[0]
			} else if i < len(v.RHS) {
				rhs = v.RHS[i]
			}
			t := wrapSigType(e.exprType(rhs), lhs.Bind.Sig)
			if known(t) {
				lhs.Bind.Type = t
				e.setNodeType(lhs, t)
			}
		}
		return true
	})

	// 4) 任意表达式节点旁挂类型：遍历到 node 就能读到它是什么。
	walk(root, func(n *Node) bool {
		if inferExprNodeKind(n.Kind) && !n.HasInferredType {
			e.setNodeType(n, e.exprType(n))
		}
		return true
	})
}

func (e *inferEngine) setNodeType(n *Node, t TypeInfo) {
	if n == nil || !known(t) {
		return
	}
	n.InferredType = t
	n.HasInferredType = true
}

// ---------------------------------------------------------------------------
// 函数返回类型：递归 + 环保护
// ---------------------------------------------------------------------------

// funcReturn 返回函数的【结果类型】。对省略返回类型的函数，从函数体 return 推断。
// 注意：与 TypeOf(NFunc) 一致，返回的是结果类型（int），不是完整的 func 签名。
func (e *inferEngine) funcReturn(fn *Node) TypeInfo {
	if fn == nil {
		return unknownType()
	}
	if t, ok := e.funcMemo[fn]; ok {
		return t
	}
	if !fn.FuncNeedsReturnInfer {
		t := declaredFuncReturn(fn)
		e.funcMemo[fn] = t
		return t
	}
	if e.funcProg[fn] { // 环：本次查询放弃，外层仍能用其它 return 定下类型
		return unknownType()
	}
	e.funcProg[fn] = true
	t := e.inferBodyReturn(fn)
	delete(e.funcProg, fn)
	e.funcMemo[fn] = t
	return t
}

// declaredFuncReturn 投影显式写出的返回类型（不经推断缓存，避免自递归）。
func declaredFuncReturn(fn *Node) TypeInfo {
	if v, ok := fn.View.(*FuncView); ok && v.Results != nil {
		return typeOfResultList(v.Results)
	}
	return unknownType()
}

// inferBodyReturn 汇总函数体（排除嵌套函数/字面量）里所有 return 的值类型。
func (e *inferEngine) inferBodyReturn(fn *Node) TypeInfo {
	fv, _ := fn.View.(*FuncView)
	if fv == nil || fv.Body == nil {
		return unknownType()
	}
	var groups [][]TypeInfo
	walk(fv.Body, func(n *Node) bool {
		if n == fv.Body {
			return true
		}
		switch n.Kind {
		case NFunc, NFuncLit, NLambda:
			return false // 嵌套函数的 return 不属于外层
		case NReturn:
			rv, _ := n.View.(*ReturnView)
			if rv == nil || len(rv.Values) == 0 {
				groups = append(groups, nil) // 裸 return
				return true
			}
			row := make([]TypeInfo, 0, len(rv.Values))
			for _, val := range rv.Values {
				row = append(row, e.exprType(val))
			}
			groups = append(groups, row)
		}
		return true
	})
	return mergeReturnTypes(groups)
}

// mergeReturnTypes 合并多分支返回值：以第一个可判定的 return 为基准，
// 其余分支同位类型须一致；不一致视为 Unknown（编译器会报 infer-return-mismatch）。
func mergeReturnTypes(groups [][]TypeInfo) TypeInfo {
	var base []TypeInfo
	for _, g := range groups {
		if len(g) > 0 {
			base = g
			break
		}
	}
	if len(base) == 0 {
		return unknownType() // 全是裸 return → 无返回类型
	}
	for _, g := range groups {
		if len(g) != len(base) {
			continue
		}
		for i := range g {
			a, b := g[i], base[i]
			if !known(a) || !known(b) {
				continue
			}
			if a.String() != b.String() {
				return unknownType()
			}
		}
	}
	if len(base) == 1 {
		return base[0]
	}
	var b strings.Builder
	elems := append([]TypeInfo(nil), base...)
	for i, t := range elems {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(t.String())
	}
	return TypeInfo{Kind: TUnknown, Elem: elems, Text: b.String()}
}

// ---------------------------------------------------------------------------
// 变量声明类型：初值是调用时递归求返回类型
// ---------------------------------------------------------------------------

func (e *inferEngine) varType(n *Node) TypeInfo {
	if t, ok := e.varMemo[n]; ok {
		return t
	}
	if e.varProg[n] {
		return unknownType()
	}
	e.varProg[n] = true
	t := typeOfDecl(n) // 显式类型 / 字面量初值由既有逻辑处理
	// sig 声明在 typeOfDecl 里已包成 Signal[T]；若内层判不出（初值是调用），
	// 先拆包再递归推断内层，最后重新包装——避免得到 Signal[unknown]。
	if n.IsSig && t.Kind == TGeneric && t.Name == "Signal" && len(t.Elem) == 1 && !known(t.Elem[0]) {
		t = t.Elem[0]
	}
	if !known(t) {
		if v, ok := n.View.(*VarView); ok && len(v.Values) > 0 {
			t = e.exprType(v.Values[0])
			t.Inferred = true
		}
	}
	t = wrapSigType(t, n.IsSig)
	e.varMemo[n] = t
	delete(e.varProg, n)
	return t
}

// ---------------------------------------------------------------------------
// 表达式类型
// ---------------------------------------------------------------------------

func (e *inferEngine) exprType(n *Node) TypeInfo {
	if n == nil {
		return unknownType()
	}
	if t, ok := e.exprMemo[n]; ok {
		return t
	}
	t := e.exprTypeRaw(n)
	e.exprMemo[n] = t
	return t
}

func (e *inferEngine) exprTypeRaw(n *Node) TypeInfo {
	switch n.Kind {
	case NLit, NCompositeLit:
		return inferTypeFromValue(n)
	case NIdent:
		return e.identType(n)
	case NCall:
		return e.callReturn(n)
	case NBinary:
		return e.binaryType(n)
	case NUnary:
		return e.unaryType(n)
	case NParen:
		return e.exprType(firstExprNode(n))
	case NSelector:
		return e.selectorType(n)
	case NIndex:
		base := e.exprType(firstExprNode(n))
		if (base.Kind == TSlice || base.Kind == TArray || base.Kind == TMap) && len(base.Elem) > 0 {
			return base.Elem[len(base.Elem)-1]
		}
		if base.Kind == TMap && len(base.Elem) > 0 {
			return base.Elem[1]
		}
		return unknownType()
	case NSliceExpr:
		return e.exprType(firstExprNode(n)) // 切片结果仍是同类型
	case NTypeAssert:
		return e.typeAssertType(n)
	case NLambda, NFuncLit:
		return e.funcValueType(n)
	}
	return unknownType()
}

// identType 解析标识符引用的类型。指向函数时返回函数值类型 func() T；
// 指向变量/参数/字段时返回绑定类型（未知且声明是 var 时递归推断）。
func (e *inferEngine) identType(n *Node) TypeInfo {
	text := n.Text()
	if text == "true" || text == "false" {
		return namedType("bool")
	}
	if text == "nil" {
		return unknownType()
	}
	b := n.Bind
	if b == nil && e.r != nil {
		b = e.r.LookupFrom(n, n.Name)
	}
	if b == nil {
		return unknownType()
	}
	switch b.Kind {
	case BFunc:
		ret := e.funcReturn(b.Decl)
		if !known(ret) {
			return unknownType()
		}
		return TypeInfo{Kind: TFunc, Elem: []TypeInfo{ret}, Text: "func() " + ret.String()}
	case BVar, BSig, BParam, BResult, BField, BConst:
		if !known(b.Type) && b.Decl != nil {
			// 绑定的 Type 可能尚未刷新（短声明先于本节点解析）：按声明形态递归补齐。
			switch b.Decl.Kind {
			case NVar:
				return e.varType(b.Decl)
			case NAssign:
				return e.shortDeclType(b.Decl, b.Name)
			}
		}
		return b.Type
	}
	return unknownType()
}

// shortDeclType 求短声明 `n := rhs` 中某个 LHS 名字的类型（rhs 可以是调用）。
func (e *inferEngine) shortDeclType(assign *Node, name string) TypeInfo {
	v, _ := assign.View.(*AssignView)
	if v == nil {
		return unknownType()
	}
	for i, lhs := range v.LHS {
		if lhs.Kind != NIdent || lhs.Name != name {
			continue
		}
		var rhs *Node
		if len(v.RHS) == 1 {
			rt := e.exprType(v.RHS[0])
			if len(v.LHS) > 1 && len(rt.Elem) == len(v.LHS) && rt.Text != "" {
				return rt.Elem[i]
			}
			rhs = v.RHS[0]
		} else if i < len(v.RHS) {
			rhs = v.RHS[i]
		}
		return e.exprType(rhs)
	}
	return unknownType()
}

// callReturn 求调用表达式的结果类型。核心：callee 解析到 BFunc 时递归 funcReturn，
// 于是 `var x = fn()` 与 `return fn()` 都能沿调用链把类型传下去。
func (e *inferEngine) callReturn(call *Node) TypeInfo {
	cv, ok := call.View.(*CallView)
	if !ok || cv.Callee == nil {
		return unknownType()
	}
	c := cv.Callee

	// 显式类型转换 T(x)：T 绑定到类型名。
	if c.Kind == NIdent && c.Bind != nil && c.Bind.Kind == BType {
		return TypeOf(c)
	}
	if c.Kind == NIdent {
		b := c.Bind
		if b == nil && e.r != nil {
			b = e.r.LookupFrom(c, c.Name)
		}
		if b != nil && b.Kind == BFunc {
			return e.funcReturn(b.Decl)
		}
		t := e.exprType(c)
		if t.Kind == TFunc && len(t.Elem) > 0 {
			return t.Elem[len(t.Elem)-1]
		}
		return unknownType()
	}
	if c.Kind == NSelector {
		if sv, ok := c.View.(*SelectorView); ok && sv.Field != nil {
			b := sv.Field.Bind
			if b == nil {
				if fn := e.findMethod(sv.Base, sv.Field.Name); fn != nil {
					return e.funcReturn(fn)
				}
			}
			if b != nil {
				if b.Kind == BFunc {
					return e.methodReturnType(b.Decl)
				}
				if b.Type.Kind == TFunc && len(b.Type.Elem) > 0 {
					return b.Type.Elem[len(b.Type.Elem)-1]
				}
				return b.Type
			}
		}
	}
	if c.Kind == NLambda || c.Kind == NFuncLit {
		t := e.exprType(c)
		if t.Kind == TFunc && len(t.Elem) > 0 {
			return t.Elem[len(t.Elem)-1]
		}
	}
	return unknownType()
}

// findMethod 在同名函数里按 receiver 静态类型选出方法声明，避免同名普通函数误匹配。
func (e *inferEngine) findMethod(base *Node, name string) *Node {
	cands := e.funcsByName[name]
	if len(cands) == 0 {
		return nil
	}
	if len(cands) == 1 {
		return cands[0]
	}
	bt := strings.TrimPrefix(e.r.typeNameOf(base), "*")
	for _, fn := range cands {
		fv, _ := fn.View.(*FuncView)
		if fv == nil || fv.Recv == nil {
			continue
		}
		for _, pv := range projectParams(fv.Recv) {
			if pv.Type == nil {
				continue
			}
			rt := strings.TrimPrefix(TypeText(pv.Type), "*")
			if rt != "" && rt == bt {
				return fn
			}
		}
	}
	return nil
}

func (e *inferEngine) binaryType(n *Node) TypeInfo {
	bv, _ := n.View.(*BinaryView)
	if bv == nil || bv.Op == nil {
		return unknownType()
	}
	switch bv.Op.Text() {
	case "==", "!=", "<", ">", "<=", ">=", "&&", "||":
		return namedType("bool")
	case "+":
		l, r := e.exprType(bv.Left), e.exprType(bv.Right)
		if l.Name == "string" || r.Name == "string" {
			return namedType("string")
		}
		if known(l) && known(r) && l.String() != r.String() {
			return unknownType()
		}
		if known(l) {
			return l
		}
		return r
	case "-", "*", "/", "%":
		l := e.exprType(bv.Left)
		if l.Name == "float64" || l.Name == "float32" {
			return l
		}
		return namedType("int")
	}
	return unknownType()
}

func (e *inferEngine) unaryType(n *Node) TypeInfo {
	op := n.Name // parseUnary 把运算符存进 Name
	var operand *Node
	for _, c := range n.Children {
		if c.Kind != NPunct && c.Kind != NTrivia {
			operand = c
			break
		}
	}
	t := e.exprType(operand)
	switch op {
	case "!":
		return namedType("bool")
	case "&":
		return TypeInfo{Kind: TPointer, Elem: []TypeInfo{t}, Text: "*" + t.String()}
	case "*":
		if t.Kind == TPointer && len(t.Elem) > 0 {
			return t.Elem[0]
		}
		return unknownType()
	case "<-":
		if t.Kind == TChan && len(t.Elem) > 0 {
			return t.Elem[0]
		}
		return unknownType()
	default:
		return t
	}
}

func (e *inferEngine) selectorType(n *Node) TypeInfo {
	sv, _ := n.View.(*SelectorView)
	if sv == nil || sv.Field == nil {
		return unknownType()
	}
	b := sv.Field.Bind
	if b == nil {
		b = e.r.MemberBinding(e.r.typeNameOf(sv.Base), sv.Field.Name)
	}
	if b == nil {
		return unknownType()
	}
	if b.Kind == BFunc {
		// 方法值 a.b（未调用）：函数类型，结果类型取方法返回类型。
		ret := e.methodReturnType(b.Decl)
		return TypeInfo{Kind: TFunc, Elem: []TypeInfo{ret}, Text: "func() " + ret.String()}
	}
	return b.Type
}

// methodReturnType 返回方法声明的结果类型，统一 NFunc（结构化结果/推断）与
// NMethod（interface 散叶签名）两种形态。
func (e *inferEngine) methodReturnType(decl *Node) TypeInfo {
	if decl == nil {
		return unknownType()
	}
	if decl.Kind == NMethod {
		// interface 方法签名是散叶：')' 之后的第一个类型节点即结果类型。
		seenClose := false
		for _, c := range decl.Children {
			if c.Kind == NPunct && c.Text() == ")" {
				seenClose = true
				continue
			}
			if seenClose && isTypeKind(c.Kind) {
				return TypeOf(c)
			}
		}
		return unknownType()
	}
	return e.funcReturn(decl)
}

// TypeOrUnknown 是 FieldBinding 结果的安全读取（nil → Unknown）。
func (b *Binding) TypeOrUnknown() TypeInfo {
	if b == nil {
		return unknownType()
	}
	return b.Type
}

func (e *inferEngine) typeAssertType(n *Node) TypeInfo {
	for _, c := range n.Children {
		if c.Kind == NTrivia || c.Kind == NPunct {
			continue
		}
		if isTypeKind(c.Kind) {
			return TypeOf(c)
		}
	}
	return unknownType()
}

// funcValueType 推断 lambda / func 字面量的函数类型：Elem 依次是参数类型，最后是结果类型。
func (e *inferEngine) funcValueType(n *Node) TypeInfo {
	elems := []TypeInfo{}
	switch n.Kind {
	case NLambda:
		for _, lp := range n.LambdaParams {
			if lp.TypeText != "" {
				elems = append(elems, TypeOfText(lp.TypeText))
			} else {
				elems = append(elems, unknownType())
			}
		}
		if n.LambdaResult != "" {
			elems = append(elems, TypeOfText(n.LambdaResult))
		} else if v, ok := n.View.(*LambdaView); ok {
			elems = append(elems, e.exprType(v.Body))
		}
	case NFuncLit:
		for _, c := range n.Children {
			if c.Kind == NResultList {
				elems = append(elems, TypeOf(c))
			}
		}
		if len(elems) == 0 {
			// 无显式结果 → 从函数体 return 推断（复用同一套逻辑）。
			tmp := &Node{View: &FuncView{Body: firstBlockChild(n)}}
			elems = append(elems, e.inferBodyReturn(tmp))
		}
	}
	var b strings.Builder
	b.WriteString("func(")
	b.WriteString(")")
	if len(elems) > 0 {
		b.WriteString(" ")
		b.WriteString(elems[len(elems)-1].String())
	}
	return TypeInfo{Kind: TFunc, Elem: elems, Text: b.String()}
}

// firstBlockChild 返回首个 NBlock 子节点（函数体）。
func firstBlockChild(n *Node) *Node {
	if n == nil {
		return nil
	}
	for _, c := range n.Children {
		if c.Kind == NBlock {
			return c
		}
	}
	return nil
}
