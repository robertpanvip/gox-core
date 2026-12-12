// emitter_lit_expect.go —— 通用期望类型机制：匿名对象字面量按形参类型加前缀。
//
// 核心（回应用户诉求）：字面量在调用点 f({...}) 当作实参时，被调函数的形参上就
// 写着期望类型；直接在调用节点上查到该类型，给字面量加个类型前缀即可，字段原样
// 透传——不需要手写任何字段映射表，也不改动建树/推断层。
//
//	f({x:1, y:"a"})  其中 func f(p P)  →  f(p_P{x:1, y:"a"})
//	g(1, {x:2}, {z:"k"})  按实参序号取各自形参类型
//
// 这是 compiler.objectlit.go 的 resolveExpectType/inferArgExpectType 核心档的
// 轻量落地：只做"函数实参"这一场景（用户明确点名的），容器元素/return/赋值/
// 外部包类型等留后续切片。严格只读：只查树、另建文本。
package frontast

import (
	"strings"
)

// emitCallExpectType 尝试在 NCall 上消费"匿名对象字面量实参"：查被调函数的形参
// 类型，给实参里的裸 {...} 加类型前缀。返回 true 表示已完全接管该调用的输出。
//
// 只有满足以下全部条件才接管（否则返回 false 走默认递归，零影响）：
//   - 能从 callee 查到 BFunc Binding 且 Decl 是 NFunc（有 FuncView.ParamsList）；
//   - 至少一个实参是"匿名 {...}"（实参区间首有效叶是 '{'，非具名类型前缀）；
//   - 该实参序号在形参表范围内且形参有具名类型。
func (e *Emitter) emitCallExpectType(n *Node, b *strings.Builder) bool {
	if n == nil || n.Kind != NCall || e.ctx == nil || e.ctx.resolver == nil {
		return false
	}
	cv, ok := n.View.(*CallView)
	if !ok || cv.Callee == nil || cv.Paren == nil {
		return false
	}
	// 查被调函数的形参类型列表。
	paramTypes := e.calleeParamTypes(cv.Callee)
	if len(paramTypes) == 0 {
		return false
	}
	// 按顶层逗号把 paren 内 children 切成实参区间（保留首尾 '(' ')'）。
	args := splitCallArgs(cv.Paren)
	// 预先判断：是否存在"匿名 {...}"实参且其序号有形参类型。无则零影响返回 false。
	need := false
	for i, a := range args {
		if i >= len(paramTypes) || paramTypes[i] == "" {
			continue
		}
		if argIsAnonObject(a.children) {
			need = true
			break
		}
	}
	if !need {
		return false
	}

	// 接管输出：callee 走正常 emit（sig/pub 横切生效）。
	e.emitNode(cv.Callee, b)
	b.WriteString("(")
	for ai, a := range args {
		if ai > 0 {
			b.WriteString(",")
		}
		typ := ""
		if ai < len(paramTypes) {
			typ = paramTypes[ai]
		}
		if typ != "" && argIsAnonObject(a.children) {
			// 类型名也要走 pub 改名（P → p_P）：复用 identName 的映射规则。
			b.WriteString(e.coerceTypeName(typ))
			// 匿名 {...} 花括号内容原样递归（叶子横切照常生效）。
			for _, leaf := range a.children {
				e.emitNode(leaf, b)
			}
			continue
		}
		for _, leaf := range a.children {
			e.emitNode(leaf, b)
		}
	}
	b.WriteString(")")
	return true
}

// calleeParamTypes 从调用 callee 查 BFunc 绑定 → NFunc 声明 → 形参类型文本列表。
// selector 调用（pkg.f / x.m）暂不处理，返回空。
func (e *Emitter) calleeParamTypes(callee *Node) []string {
	if callee.Kind != NIdent || callee.Name == "" {
		return nil
	}
	bd := e.ctx.resolver.LookupFrom(callee, callee.Text())
	if bd == nil || bd.Kind != BFunc || bd.Decl == nil || bd.Decl.Kind != NFunc {
		return nil
	}
	fv, ok := bd.Decl.View.(*FuncView)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(fv.ParamsList))
	for _, p := range fv.ParamsList {
		if p.Type == nil {
			out = append(out, "")
			continue
		}
		out = append(out, TypeText(p.Type))
	}
	return out
}

// coerceTypeName 把形参类型文本按 pub 规则改名（P → p_P）。类型可能是简单标识符
// 或限定名/指针，这里只处理匿名对象字面量期望的常见形态：单标识符（可带 * 前缀）。
func (e *Emitter) coerceTypeName(typ string) string {
	t := strings.TrimSpace(typ)
	if t == "" {
		return t
	}
	if strings.HasPrefix(t, "*") {
		return "&" + e.coerceTypeName(strings.TrimSpace(strings.TrimPrefix(t, "*")))
	}
	// 单标识符：查 nameCase 改名。限定名/泛型等复杂形态原样返回（后续切片）。
	if isGoIdentText(t) {
		if mapped, ok := e.ctx.nameCase[t]; ok {
			return mapped
		}
	}
	return t
}

func isGoIdentText(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (i > 0 && r >= '0' && r <= '9') {
			continue
		}
		return false
	}
	return true
}

// callArg 是一个实参区间：children 是该实参的 token 叶（不含分隔逗号与外层括号）。
type callArg struct{ children []*Node }

// splitCallArgs 把 NParen 的 children（含首尾 '(' ')'）按顶层逗号切成实参区间。
// 花括号/圆括号/方括号内部的逗号不切分。空参数列表返回空切片。
func splitCallArgs(paren *Node) []callArg {
	all := paren.Children
	// 去掉首尾括号（按 token 文本，跳过 trivia 不影响：这里用的是结构 children）。
	lo, hi := 0, len(all)
	if lo < hi && isPunctText(all[lo], "(") {
		lo++
	}
	if hi > lo && isPunctText(all[hi-1], ")") {
		hi--
	}
	var args []callArg
	depth := 0
	start := lo
	has := false
	for i := lo; i < hi; i++ {
		c := all[i]
		switch {
		case isPunctText(c, "{") || isPunctText(c, "(") || isPunctText(c, "["):
			depth++
			has = true
		case isPunctText(c, "}") || isPunctText(c, ")") || isPunctText(c, "]"):
			if depth > 0 {
				depth--
			}
			has = true
		case isPunctText(c, ",") && depth == 0:
			args = append(args, callArg{children: all[start:i]})
			start = i + 1
			has = false
		default:
			has = true
		}
	}
	if start < hi || has {
		args = append(args, callArg{children: all[start:hi]})
	}
	return args
}

func isPunctText(n *Node, text string) bool {
	return n != nil && n.Kind == NPunct && n.Text() == text
}

// argIsAnonObject 判断一个实参是否为"匿名 {...}"（首个有效叶是 '{'）。
// 具名复合字面量 T{...} 首叶是类型名标识，不在此列（compiler 原样保留）。
func argIsAnonObject(children []*Node) bool {
	for _, c := range children {
		if isTriviaNode(c) {
			continue
		}
		return isPunctText(c, "{")
	}
	return false
}

func isTriviaNode(n *Node) bool {
	return n != nil && n.Kind == NTrivia
}
