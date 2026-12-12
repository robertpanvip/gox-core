// emitter_typeguard.go —— GX is 类型守卫降级（对齐 compiler.transformTypeGuard）。
//
// if x is T { body }         → if v, ok := x.(T); ok { x := v; body }
// if !(x is T) { body }      → if _, ok := x.(T); !ok { body }
// if lead && x is T { body } → if v, ok := x.(T); lead && ok { x := v; body }
// if x is T && tail { body } → if v, ok := x.(T); ok && tail { x := v; body }
//
// else 链（对齐 compiler 分析层排除法收窄）：
//   if x is T {..} else {..}  → 末 else 块首注入 `x := x.(<联合减 T>)`
//   （仅当剩余为单一具体类型且 else 块确实引用 x，避免 Go「declared and not used」）
//   `else if x is U` 以嵌套 NIf 表示，逐环继续排除。
//
// 临时变量名后缀取 if token 的行列（GuardPosLine/Col），与 compiler 一致。
// 严格只读：不改树，块首 shadow 为旁路输出；Print(Parse(src))==src 不变。
package frontast

import (
	"strings"
)

// isTypeGuardIf 判断 NIf 的条件子节点是否为 NTypeGuard，返回该守卫节点。
func isTypeGuardIf(n *Node) *Node {
	if n == nil || n.Kind != NIf {
		return nil
	}
	for _, c := range n.Children {
		if c.Kind == NTypeGuard {
			return c
		}
	}
	return nil
}

// emitTypeGuardIf 接管整个 NIf 输出（守卫条件 + then/else 块首 shadow）。
// 公开入口不带排除上下文，首环从 recv 的声明联合类型开始。
func (e *Emitter) emitTypeGuardIf(n *Node, b *strings.Builder) {
	e.emitGuardIfChain(n, b, nil)
}

// emitGuardIfChain 输出一条守卫链。excluded 为进入本环时已排除的联合成员
// （nil 表示首环，从绑定声明类型取；else-if 递归时带入上一环的剩余成员）。
func (e *Emitter) emitGuardIfChain(n *Node, b *strings.Builder, excluded []string) {
	g := isTypeGuardIf(n)
	if g == nil {
		for _, c := range n.Children {
			e.emitNode(c, b)
		}
		return
	}

	// 排除法收窄：首环从声明联合类型取成员，逐环减去守卫目标。
	remaining := excluded
	if remaining == nil {
		remaining = e.unionMembersOf(n, g)
	}
	if len(remaining) > 0 && !g.GuardNegated {
		remaining = typeWithout(remaining, strings.TrimSpace(g.GuardType))
	}

	// then 块及其在 Children 中的下标。
	thenIdx := -1
	var block *Node
	for i, c := range n.Children {
		if c.Kind == NBlock {
			block = c
			thenIdx = i
			break
		}
	}

	suffix := itoa(g.GuardPosLine) + "_" + itoa(g.GuardPosCol)
	vName := "__gx_v_" + suffix
	okName := "__gx_ok_" + suffix

	recv := strings.Join(g.RecvToks, ".") // selector 链 b.val 用整链做断言目标
	typ := strings.TrimSpace(g.GuardType)

	// then 块内是否用到 recv（决定是否绑定具名值变量还是 '_'）。
	bodyText := ""
	if block != nil {
		bodyText = nodeFlatText(block)
	}
	usesRecv := strings.Contains(bodyText, g.Name) || g.GuardTail != ""
	bindName := vName
	if g.GuardNegated || !usesRecv {
		bindName = "_"
	}

	// if <bind>, <ok> := <recv>.(<T>);
	b.WriteString("if ")
	b.WriteString(bindName)
	b.WriteString(", ")
	b.WriteString(okName)
	b.WriteString(" := ")
	b.WriteString(recv)
	b.WriteString(".(")
	b.WriteString(typ)
	b.WriteString("); ")

	// 条件：lead && ok/tail。
	condOK := okName
	if g.GuardNegated {
		condOK = "!" + okName
	}
	lead := strings.TrimSpace(g.GuardLead)
	tail := strings.TrimSpace(g.GuardTail)
	// GuardTail 自带前导 '&&'，去掉它，由下方统一拼一个 ' && '。
	tail = strings.TrimSpace(strings.TrimPrefix(tail, "&&"))
	// tail 里的 recv 替换为 vName（收窄后变量）。
	if tail != "" && bindName != "_" {
		tail = replaceRecvInTail(tail, g.RecvToks, vName)
	}
	if lead != "" {
		b.WriteString(lead)
		b.WriteString(" && ")
	}
	b.WriteString(condOK)
	if tail != "" {
		b.WriteString(" && ")
		b.WriteString(tail)
	}
	b.WriteString(" ")

	// then 块。
	if block == nil {
		b.WriteString("{}")
	} else {
		e.emitGuardBlockBody(block, b, recv, vName, bindName, g)
	}

	// then 之后的 else 链：gap trivia / else 关键字 / else-if 嵌套 NIf / else NBlock。
	if thenIdx < 0 {
		return
	}
	for i := thenIdx + 1; i < len(n.Children); i++ {
		c := n.Children[i]
		if c.Kind == NIf && isTypeGuardIf(c) != nil {
			// else if：递归携带剩余成员继续排除。
			e.emitGuardIfChain(c, b, remaining)
			continue
		}
		if c.Kind == NBlock {
			// 末端 else 块：单一具体剩余类型且块内用到 recv 时注入收窄 shadow。
			narrow := ""
			if len(remaining) == 1 && canAssertSingleText(remaining[0]) &&
				strings.Contains(nodeFlatText(c), g.Name) {
				narrow = remaining[0]
			}
			e.emitElseBlock(c, b, g.Name, narrow)
			continue
		}
		e.emitNode(c, b)
	}
}

// emitGuardBlockBody 输出 then 块（跳过首尾花括号），按需注入块首 shadow。
// selector 守卫不注入短声明，改为把块内 recv 链读替换为 vName（写目标除外由
// compiler 侧处理；此处 token 级对齐读取形态）。
func (e *Emitter) emitGuardBlockBody(block *Node, b *strings.Builder, recv, vName, bindName string, g *Node) {
	b.WriteString("{")
	isSelector := strings.Contains(recv, ".")
	if bindName != "_" && !isSelector {
		b.WriteString(" ")
		b.WriteString(recv)
		b.WriteString(" := ")
		b.WriteString(vName)
		b.WriteString(";")
	}
	inner := blockInnerStmts(block)
	if isSelector && bindName != "_" {
		var tmp strings.Builder
		for _, c := range inner {
			e.emitNode(c, &tmp)
		}
		b.WriteString(strings.ReplaceAll(tmp.String(), recv, vName))
	} else {
		for _, c := range inner {
			e.emitNode(c, b)
		}
	}
	b.WriteString("}")
}

// emitElseBlock 输出末端 else 块（跳过首尾花括号），按 narrow 注入排除法 shadow。
func (e *Emitter) emitElseBlock(block *Node, b *strings.Builder, recvName, narrow string) {
	b.WriteString("{")
	if narrow != "" {
		b.WriteString(" ")
		b.WriteString(recvName)
		b.WriteString(" := ")
		b.WriteString(recvName)
		b.WriteString(".(")
		b.WriteString(narrow)
		b.WriteString(");")
	}
	for _, c := range blockInnerStmts(block) {
		e.emitNode(c, b)
	}
	b.WriteString("}")
}

// blockInnerStmts 去掉 NBlock 的首 '{' 与末尾 '}'，只留块内语句节点。
func blockInnerStmts(block *Node) []*Node {
	inner := block.Children
	if len(inner) > 0 && inner[0].Kind == NPunct && inner[0].Text() == "{" {
		inner = inner[1:]
	}
	if len(inner) > 0 && inner[len(inner)-1].Kind == NPunct && inner[len(inner)-1].Text() == "}" {
		inner = inner[:len(inner)-1]
	}
	return inner
}

// unionMembersOf 从 recv 的绑定声明类型取联合成员；非联合返回 nil。
func (e *Emitter) unionMembersOf(n *Node, g *Node) []string {
	name := g.Name
	if name == "" || strings.Contains(name, ".") {
		return nil // selector 链字段无声明联合类型信息
	}
	bd := e.ctx.resolver.LookupFrom(n, name)
	if bd == nil || bd.Type.Kind != TUnion || len(bd.Type.Elem) == 0 {
		return nil
	}
	var out []string
	for _, m := range bd.Type.Elem {
		out = append(out, m.String())
	}
	return out
}

// typeWithout 对齐 compiler.Type.Without：仅联合（成员>1）可排除；
// 单成员/空按原样返回（compiler 对非联合 Without 恒等），排空返回 never。
func typeWithout(members []string, target string) []string {
	if len(members) <= 1 {
		return members
	}
	var rest []string
	for _, m := range members {
		if strings.TrimSpace(m) != target {
			rest = append(rest, m)
		}
	}
	if len(rest) == 0 {
		return []string{"never"}
	}
	return rest
}

// canAssertSingleText 对齐 compiler.canAssertSingle：非空且非 never/any/unknown。
func canAssertSingleText(t string) bool {
	switch strings.TrimSpace(t) {
	case "", "never", "any", "unknown":
		return false
	}
	return true
}

// replaceRecvInTail 把尾部条件文本里的 recv 链替换为收窄变量 vName。
// 单标识符：词边界替换；selector 链 b.val：整链文本替换。
func replaceRecvInTail(tail string, recvToks []string, vName string) string {
	recv := strings.Join(recvToks, ".")
	if recv == "" {
		return tail
	}
	var sb strings.Builder
	i := 0
	for i < len(tail) {
		if isIdentByte(tail[i]) && strings.HasPrefix(tail[i:], recv) {
			end := i + len(recv)
			if end == len(tail) || !isIdentByte(tail[end]) {
				sb.WriteString(vName)
				i = end
				continue
			}
		}
		sb.WriteByte(tail[i])
		i++
	}
	return sb.String()
}

func isIdentByte(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}
