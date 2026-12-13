// emit_lambda.go —— 箭头 lambda 降级：=> 表达式/块体转 func 字面量。
// 从 emit_core.go 按特性机械拆分，函数体逐字不变。
package compiler

import "strings"

// emitLambda 把箭头函数降级为 Go func 字面量。参数/返回类型在建树阶段已推断回填
// （见 infer_lambda.go），这里只做机械拼装：
//
//	x => x+1          → func(x int) int {return x+1}
//	() => 42          → func() int {return 42}
//	x => { return x } → func(x any) { return x }   （花括号体：无结果、不包 return）
//
// body 表达式走 emitNode，故 sig 读/pub 改名等横切仍生效。
func (e *Emitter) emitLambda(n *Node, b *strings.Builder) {
	// JSX body（尤其 `() => <div>`）被单独 parse、坐标丢失，用 lambda 节点本身
	// 作作用域锚点，保证插值里的 sig/computed 读能被 LookupFrom 命中补 ()。
	// 保存旧锚点以支持嵌套 lambda。
	oldAnchor := e.scopeAnchor
	if oldAnchor == nil {
		e.scopeAnchor = n
	}
	defer func() { e.scopeAnchor = oldAnchor }()

	b.WriteString("func(")
	for i, lp := range n.LambdaParams {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(lp.Name)
		// 推断结果优先（LambdaParamTypes），回退源码显式类型，最终 any。
		t := ""
		if i < len(n.LambdaParamTypes) {
			t = n.LambdaParamTypes[i]
		}
		if strings.TrimSpace(t) == "" {
			t = strings.TrimSpace(lp.TypeText)
		}
		if t == "" {
			t = "any"
		}
		b.WriteString(" ")
		b.WriteString(e.emitTypeText(t))
	}
	b.WriteString(")")

	isVoid := n.LambdaResult == "void" || n.LambdaResult == ""
	if n.LambdaBlock {
		// 花括号体：优先用旁挂的结构化 NBlock 子树（建树期 parseBlock 建、已解析
		// 作用域/Bind），使 sig 复合赋值、external selector、嵌套箭头按既有横切
		// 降级。无结构化子树（手工构造的树）时回退散叶原文透传。
		b.WriteString(" ")
		if n.LambdaBodyBlock != nil {
			e.emitNode(n.LambdaBodyBlock, b)
		} else {
			arrow := -1
			for i, c := range n.Children {
				if c.Kind == NPunct && c.Text() == "=>" {
					arrow = i
					break
				}
			}
			started := arrow < 0
			for _, c := range n.Children {
				if !started {
					if c.Kind == NPunct && c.Text() == "=>" {
						started = true
					}
					continue
				}
				e.emitNode(c, b)
			}
		}
		return
	}

	if !isVoid {
		b.WriteString(" ")
		b.WriteString(e.emitTypeText(n.LambdaResult))
	}
	b.WriteString(" {")
	if !isVoid {
		b.WriteString("return ")
	}
	if n.LambdaBodyExpr != nil {
		e.emitNode(n.LambdaBodyExpr, b)
	} else {
		b.WriteString(n.LambdaBody)
	}
	b.WriteString("}")
}
