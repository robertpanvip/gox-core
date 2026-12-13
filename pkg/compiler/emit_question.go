// emit_question.go —— ? 错误传播降级：调用后缀 ? 的 err 检查、返回类型与零值补齐。
// 从 emit_core.go 按特性机械拆分，函数体逐字不变。
package compiler

import "strings"

// emitQuestion 降级带 `?` 后缀的语句（NAssign 短声明 / NExprStmt 语句形式），对齐
// syntax.transformQuestion：
//
//	n := g()?  → n , __gx_err_N := g()\nif __gx_err_N != nil {\n return __gx_err_N\n}\n
//	g()?       → __gx_err_N := g()\nif __gx_err_N != nil {\n return __gx_err_N\n}\n
//
// 错误变量名后缀取 QMarkFrom（`?` 原始 token 下标），与 compiler 一致。调用表达式走
// emitNode（其内 sig 读/pub 横切生效）；`?` 叶不输出。语句后的 `;`（NEmptyStmt）由
// 默认遍历原样保留。
func (e *Emitter) emitQuestion(n *Node, b *strings.Builder) {
	// 找调用表达式与赋值运算符，跳过 '?' 叶。
	var call *Node
	var op *Node
	var lhs []*Node
	for _, c := range n.Children {
		switch {
		case c.Kind == NQuestion:
			continue
		case c.Kind == NCall && call == nil:
			call = c
		case c.Kind == NAssign || (c.Kind == NPunct && isAssignOp(c.Text())):
			op = c
		case c.Kind == NIdent && op == nil && call == nil:
			lhs = append(lhs, c)
		case c.Kind == NPunct && c.Text() == ",":
			// 多名字短声明的逗号，原样保留
		}
	}
	errName := " __gx_err_" + itoa(n.QMarkFrom)
	if n.Kind == NAssign {
		// 短声明形态：n , __gx_err_N := g()
		for i, id := range lhs {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(e.identName(id))
		}
		b.WriteString(" ," + errName)
		if op != nil {
			b.WriteString(" " + op.Text())
		} else {
			b.WriteString(" :=")
		}
		b.WriteString(" ")
	} else {
		// 语句形式：__gx_err_N := g()
		b.WriteString("__gx_err_" + itoa(n.QMarkFrom) + " := ")
	}
	if call != nil {
		e.emitNode(call, b)
	} else {
		for _, c := range n.Children {
			if c.Kind != NQuestion {
				e.emitNode(c, b)
			}
		}
	}
	b.WriteString("\nif __gx_err_" + itoa(n.QMarkFrom) + " != nil {\n")
	// 错误返回需补齐函数签名里除末尾 error 外的每个返回位的零值，
	// 否则 `func handle(...) (string, error)` 里 `return __gx_err_N` 少一个值。
	// 对齐 syntax.transformQuestion + questionZero。
	var decls, retArgs []string
	results := questionReturnTypes(n)
	for i := 0; i < len(results)-1; i++ { // 最后一位是 error，不补零值
		z := questionZeroText(results[i])
		if z == "" {
			// 复杂/未知类型：var __gx_z_N T 拿零值（对齐 syntax.questionZero 兜底）。
			zn := "__gx_z_" + itoa(n.QMarkFrom) + "_" + itoa(i)
			decls = append(decls, "    var "+zn+" "+results[i]+"\n")
			z = zn
		}
		retArgs = append(retArgs, z)
	}
	for _, d := range decls {
		b.WriteString(d)
	}
	b.WriteString("    return ")
	if len(retArgs) > 0 {
		b.WriteString(strings.Join(retArgs, ", ") + ", ")
	}
	b.WriteString("__gx_err_" + itoa(n.QMarkFrom) + "\n")
	b.WriteString("}\n")
}

// questionReturnTypes 返回 ? 所在函数的结果类型文本列表（含末尾 error）。
// 优先显式结果列表（FuncView.Results），否则用推断出的 InferredReturn。
func questionReturnTypes(n *Node) []string {
	fn := enclosingNamedFunc(n)
	if fn == nil {
		return nil
	}
	v, ok := fn.View.(*FuncView)
	if !ok || v == nil {
		return nil
	}
	var results []string
	if v.Results != nil {
		t := typeOfResultList(v.Results)
		if len(t.Elem) > 0 {
			for _, e := range t.Elem {
				results = append(results, e.String())
			}
		} else if t.Text != "" {
			results = append(results, t.Text)
		}
	}
	if len(results) == 0 && known(v.InferredReturn) {
		ir := v.InferredReturn
		if len(ir.Elem) > 0 && ir.Text != "" && strings.HasPrefix(ir.Text, "(") {
			for _, e := range ir.Elem {
				results = append(results, e.String())
			}
		} else {
			results = append(results, ir.String())
		}
	}
	return results
}

// questionZeroText 生成一个类型在 return 里用的零值文本（对齐 syntax.questionZero）。
// 基础类型用字面量；nilable 用 nil；复杂/未知返回空串（由调用方 var 兜底）。
func questionZeroText(typ string) string {
	switch typ {
	case "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64",
		"uintptr", "byte", "rune", "float32", "float64", "complex64", "complex128":
		return "0"
	case "string":
		return `""`
	case "bool":
		return "false"
	}
	t := strings.TrimSpace(typ)
	if strings.HasPrefix(t, "*") || strings.HasPrefix(t, "[]") || strings.HasPrefix(t, "map[") ||
		strings.HasPrefix(t, "chan ") || strings.HasPrefix(t, "func(") ||
		t == "any" || t == "interface{}" || t == "error" {
		return "nil"
	}
	return ""
}
