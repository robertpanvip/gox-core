// infer_objlit.go —— 匿名对象字面量 `{ field: value }` 的期望类型推断。
//
// 用户钦定方向：不为匿名对象字面量新建专门节点类型，也不在 emit 阶段偷看 token。
// 建树时把它识别成 NCompositeLit（复用结构体字面量节点），在 InferTypes 阶段就
// 依据父上下文把期望类型推断出来，旁挂到节点 InferredType（AST 只读旁挂）。
// emit 只读这个旁挂结果，给 `{...}` 加类型前缀。
//
// 期望类型来源（与 compiler.resolveExpectType 的调用/返回档对齐）：
//   - 调用实参 f({...})：被调函数对应形参类型；
//   - return {...}：所在函数的返回类型；
//   - var p T = {...}：声明的显式类型；
//   - p = {...}：赋值左值声明的类型。
//
// 无有效期望类型（any / interface{} / 查不到声明）→ 返回 Unknown，emit 走默认
// 原样输出 `{...}`，与 compiler 退化为匿名 struct 之外的情况保持零影响。

package frontast

import "strings"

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
		// p = {...}：左值类型（Bind 指向的声明类型）。
		if v, ok := p.View.(*AssignView); ok && len(v.LHS) > 0 {
			return expectableType(e.exprType(v.LHS[0]))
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
	if !ok || cv.Callee == nil || cv.Callee.Kind != NIdent || cv.Callee.Name == "" {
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
