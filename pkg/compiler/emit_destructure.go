// emit_destructure.go —— 对象解构降级：{ a, b } := rhs 转逐字段赋值，匿名 struct 类型反推。
// 从 emit_core.go 按特性机械拆分，函数体逐字不变。
package compiler

import (
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
	"strings"
)

// emitDestructure 降级对象解构（对齐 syntax.expandDestructures）：
//
//	{ A, B } := p        → A := p.A\nB := p.B\n
//	var { A, B } = p     → var A = p.A\nvar B = p.B\n
//
// anonStructPrefixFromLeaves 从解构右值的散叶 `{ name: v, ... }` 反推匿名
// struct 前缀 `struct{ name T; ... }`。右值未合成 NCompositeLit，故在此单独处理。
// 只识别「首有效叶是 '{'、形如 ident ':' value 的字段序列」；否则返回空串。
func anonStructPrefixFromLeaves(nodes []*Node) string {
	var sig []*Node
	for _, c := range nodes {
		if c.Kind != NTrivia {
			sig = append(sig, c)
		}
	}
	if len(sig) < 3 || !(sig[0].Kind == NPunct && sig[0].Text() == "{") {
		return ""
	}
	// sig[0]='{'；末节点应为 '}'。
	if !(sig[len(sig)-1].Kind == NPunct && sig[len(sig)-1].Text() == "}") {
		return ""
	}
	var parts []string
	for i := 1; i < len(sig)-1; {
		// 字段形如 ident ':' value（value 可含多叶，取到下一个顶层 ',' 为止）。
		if sig[i].Kind != NIdent || i+1 >= len(sig)-1 ||
			!(sig[i+1].Kind == NPunct && sig[i+1].Text() == ":") {
			return ""
		}
		name := sig[i].Name
		j := i + 2
		depth := 0
		valEnd := j
		for ; valEnd < len(sig)-1; valEnd++ {
			c := sig[valEnd]
			if c.Kind == NPunct {
				switch c.Text() {
				case "(", "[", "{":
					depth++
				case ")", "]", "}":
					if depth > 0 {
						depth--
					}
				case ",":
					if depth == 0 {
						goto fieldEnd
					}
				}
			}
		}
	fieldEnd:
		t := "any"
		if valEnd > j {
			// 取值的首个有效叶判基础类型（与 inferTypeFromValue 同口径）。
			v := sig[j]
			switch {
			case v.Kind == NLit:
				switch v.Tok.Kind {
				case syntaxapi.Number:
					if strings.Contains(v.Tok.Text, ".") {
						t = "float64"
					} else {
						t = "int"
					}
				case syntaxapi.String, syntaxapi.Template:
					t = "string"
				case syntaxapi.Rune:
					t = "rune"
				}
			case v.Kind == NIdent:
				if v.Text() == "true" || v.Text() == "false" {
					t = "bool"
				}
			}
		}
		parts = append(parts, name+" "+t)
		i = valEnd + 1 // 跳过 ','
	}
	if len(parts) == 0 {
		return ""
	}
	return "struct{ " + strings.Join(parts, "; ") + " }"
}

// 复杂右值（非单个标识符）先存临时 __gx_ds_<rhsFrom>_<n>，各字段从临时变量取（只求值一次）。
func (e *Emitter) emitDestructure(n *Node, b *strings.Builder) {
	if len(n.DsNames) == 0 {
		for _, c := range n.Children {
			e.emitNode(c, b)
		}
		return
	}
	// 找顶层赋值符（:= 或 =）与其后的右值节点（跳过 trivia）。
	assignIdx := -1
	for i, c := range n.Children {
		if c.Kind == NPunct && (c.Text() == ":=" || c.Text() == "=") {
			assignIdx = i
			break
		}
	}
	if assignIdx < 0 {
		for _, c := range n.Children {
			e.emitNode(c, b)
		}
		return
	}
	var rhsNodes []*Node
	for _, c := range n.Children[assignIdx+1:] {
		if c.Kind == NTrivia || (c.Kind == NPunct && c.Text() == ";") {
			continue
		}
		// 注意：`}` 不能一律跳过。解构右值若是裸对象字面量 `= { name: "x" }`，
		// 其闭合 `}` 是散叶（未合成 NCompositeLit），跳过会导致产物缺 `}` 而非法。
		// 语句块的 `}` 是 NDestructure 的兄弟、不在此 Children 里，故这里保留所有 `}`。
		rhsNodes = append(rhsNodes, c)
	}
	// 判断简单右值：单个 NIdent（无副作用，直接复用）。
	simple := len(rhsNodes) == 1 && rhsNodes[0].Kind == NIdent
	base := func() {
		for _, c := range rhsNodes {
			e.emitNode(c, b)
		}
	}
	if !simple && len(rhsNodes) > 0 {
		// 复杂右值：先存临时变量。
		tmp := "__gx_ds_" + itoa(n.DsRhsFrom) + "_" + itoa(len(n.DsNames))
		b.WriteString(tmp)
		b.WriteString(" := ")
		// 裸对象字面量右值 `= { name: "x" }` 是散叶（未合成 NCompositeLit），
		// 需按字段值反推匿名 struct 前缀，否则 `{...}` 不是合法 Go（对齐 syntax）。
		if prefix := anonStructPrefixFromLeaves(rhsNodes); prefix != "" {
			b.WriteString(prefix)
		}
		base()
		b.WriteString("\n")
		base = func() {
			b.WriteString(tmp)
		}
	}
	for _, name := range n.DsNames {
		if n.DsUseVar {
			b.WriteString("var ")
		}
		b.WriteString(name)
		if n.DsUseVar {
			b.WriteString(" = ")
		} else {
			b.WriteString(" := ")
		}
		base()
		b.WriteString(".")
		b.WriteString(name)
		b.WriteString("\n")
	}
}

// ---------- union：类型擦除 + 函数参数守卫 ----------
