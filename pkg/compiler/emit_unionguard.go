// emit_unionguard.go —— 联合类型 is 守卫的 block 级降级（多分支类型断言）。
// 从 emit_core.go 按特性机械拆分，函数体逐字不变。
package compiler

import "strings"

// emitUnionGuardBlock 在函数体 '{' 后插入 compiler 一致的 switch 类型守卫。
func (e *Emitter) emitUnionGuardBlock(n *Node, b *strings.Builder) {
	params := funcUnionParams(n.Parent)
	fv, ok := n.Parent.View.(*FuncView)
	if !ok || fv.Name == nil {
		for _, c := range n.Children {
			e.emitNode(c, b)
		}
		return
	}
	for i, c := range n.Children {
		e.emitNode(c, b)
		if i == 0 && c.Kind == NPunct && c.Text() == "{" {
			for _, p := range params {
				name := p.name.Text()
				caseTypes := strings.ReplaceAll(p.members, "|", ", ")
				b.WriteString("\nswitch " + name + ".(type) {\n")
				b.WriteString("    case " + caseTypes + ":\n")
				b.WriteString("    default:\n")
				b.WriteString("        panic(\"gx: " + fv.Name.Name + ": " + name +
					" expects " + p.members + ", got a non-matching type\")\n")
				b.WriteString(" }")
			}
		}
	}
}

// ---------- question 错误传播：f()? → comma-ok + 提前 return ----------
