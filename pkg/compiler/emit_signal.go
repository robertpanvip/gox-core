// emit_signal.go —— signal / sig 降级：sig 声明读写、自增、selector 调用与 Signal import 注入。
// 从 emit_core.go 按特性机械拆分，函数体逐字不变。
package compiler

import "strings"

// signalImportLine 是 sig 声明降级所需注入的 Signal 包 import（与 compiler 默认 module 一致）。
const signalImportLine = `import Signal "github.com/robertpanvip/gox-core/runtime/signal"`

// signalPath 是 runtime/signal 包的稳定后缀（syntax.isSignalImportPath 同口径）。
const signalPathSuffix = "/runtime/signal"

// collectSignalAlias 扫描源码 NImport，返回 runtime/signal 包的实际别名：
// 有显式别名则取别名，否则取路径末段 signal；未导入返回空串。
func collectSignalAlias(root *Node) string {
	out := ""
	if root == nil {
		return out
	}
	walk(root, func(n *Node) bool {
		if n.Kind != NImport {
			return true
		}
		alias, path := "", ""
		for _, c := range n.Children {
			switch c.Kind {
			case NIdent:
				if alias == "" && c.Name != "" {
					alias = c.Name
				}
			case NLit:
				if path == "" && strings.HasPrefix(c.Text(), "\"") {
					path = strings.Trim(c.Text(), "\"`")
				}
			}
		}
		if path != "" && strings.HasSuffix(path, signalPathSuffix) {
			if alias != "" {
				out = alias
			} else {
				out = "signal"
			}
		}
		return true
	})
	return out
}

// signalPrefix 返回生成代码里 Signal 包限定名应使用的别名：
// 源码已导入用其别名（对齐 compiler rename），否则用占位名 Signal（会注入 import）。
func (c *EmitCtx) signalPrefix() string {
	if c.signalAlias != "" {
		return c.signalAlias
	}
	return "Signal"
}

// needSignalImport 登记 Signal import：源码已导入该包时跳过（避免重复），否则注入。
func (c *EmitCtx) needSignalImport() {
	if c.signalAlias != "" {
		return
	}
	c.needImport(signalImportLine)
}

// isSigRef 判定标识符引用是否绑定到 sig（含 sig 字段），已正确处理遮蔽。
func (c *EmitCtx) isSigRef(n *Node) bool {
	return n != nil && n.Bind != nil && n.Bind.IsSig()
}

// emitSigDecl 降级 sig 声明（对齐 syntax.signalExprEnd 三分支），右侧表达式走 emitNode
// （裸 sig 读自动加 ()、大写名自动 pub 改名）。
func (e *Emitter) emitSigDecl(n *Node, b *strings.Builder) {
	v, ok := n.View.(*VarView)
	if !ok || len(v.Names) == 0 {
		for _, c := range n.Children {
			e.emitNode(c, b)
		}
		return
	}
	eqIdx := -1
	for i, c := range n.Children {
		if c.Kind == NPunct && c.Text() == "=" {
			eqIdx = i
			break
		}
	}
	hasType := v.Type != nil
	skipSpaceAfterEq := false
	for i, c := range n.Children {
		if c.Kind == NKeyword && c.Text() == "sig" {
			b.WriteString("var")
			continue
		}
		if hasType && c == v.Type {
			b.WriteString("any ")
			e.emitNode(c, b)
			continue
		}
		if i == eqIdx {
			if hasType {
				b.WriteString(c.Text())
			} else {
				b.WriteString("= ")
				b.WriteString(e.ctx.signalPrefix())
				b.WriteString(".New(")
				e.ctx.needSignalImport()
				skipSpaceAfterEq = true
			}
			continue
		}
		if skipSpaceAfterEq && c.Kind == NTrivia {
			skipSpaceAfterEq = false
			if strings.TrimSpace(c.Text()) == "" {
				continue
			}
		}
		skipSpaceAfterEq = false
		e.emitNode(c, b)
	}
	if eqIdx >= 0 && !hasType {
		b.WriteString(")")
	} else if eqIdx < 0 {
		b.WriteString(" any")
	}
}

// ---------- struct sig 字段：sig f T → f Signal.Signal[T] ----------

// emitSigFieldDecl 降级 struct 内的 sig 字段声明：丢弃 sig 修饰符、把字段类型包成
// Signal.Signal[T]、登记 Signal import；pub 修饰符/名字/trivia 走 emitNode（pub 横切生效）。
// 字段的读/写调用化（t.f → t.f()、t.f=e → t.f(e)）由叶子/selector 分发按 Bind.Sig 完成，
// 与本声明改写各管各的位置、无顺序依赖。
func (e *Emitter) emitSigFieldDecl(n *Node, b *strings.Builder) {
	v, ok := n.View.(*FieldView)
	if !ok || v.Type == nil {
		for _, c := range n.Children {
			e.emitNode(c, b)
		}
		return
	}
	e.ctx.needSignalImport()
	for _, c := range n.Children {
		// 丢弃 sig 修饰符（NIdent("sig")，位于 NField 内）。
		if c.Kind == NIdent && c.Text() == "sig" {
			continue
		}
		if c == v.Type {
			b.WriteString(e.ctx.signalPrefix())
			b.WriteString(".Signal[")
			e.emitNode(c, b)
			b.WriteString("]")
			continue
		}
		e.emitNode(c, b)
	}
}

// ---------- lambda：x => expr → func(x T) R { return expr } ----------

// isSigLValue 判断赋值左值是否为 sig（单标识符或 selector 尾字段），判据走 Bind。
func isSigLValue(n *Node, ctx *EmitCtx) bool {
	if n.Kind == NIdent {
		return ctx.isSigRef(n)
	}
	if n.Kind == NSelector {
		if v, ok := n.View.(*SelectorView); ok && v.Field != nil {
			return ctx.isSigRef(v.Field)
		}
	}
	return false
}

// isSigAssignNode 判断 NAssign 是否为 sig 左值的写：简单 `=` 或复合赋值 `+=` 等
// （对齐 syntax.IsWriteOp 的复合赋值口径；++ / -- 单独由 NExprStmt 处理）。
func isSigAssignNode(n *Node, ctx *EmitCtx) bool {
	v, ok := n.View.(*AssignView)
	if !ok || v.Op == nil || len(v.LHS) != 1 || len(v.RHS) != 1 {
		return false
	}
	op := v.Op.Text()
	if op != "=" && !flatCompoundOps[op] {
		return false
	}
	return isSigLValue(v.LHS[0], ctx)
}

// emitSigAssign 输出 sig 写：
//
//	n = e     → n(e)
//	n += e    → n(n() + e)     （对齐 syntax.signal.go 复合写展开）
//	p.f += e  → p.f(p.f() + e)
func (e *Emitter) emitSigAssign(n *Node, b *strings.Builder) {
	v := n.View.(*AssignView)
	op := v.Op.Text()
	e.emitSigCallTarget(v.LHS[0], b)
	if op == "=" {
		b.WriteString("(")
		e.emitNode(v.RHS[0], b)
		b.WriteString(")")
		return
	}
	// 复合赋值：n(n() binop e)。binop = op 去掉尾部 '='。
	b.WriteString("(")
	e.emitSigCallTarget(v.LHS[0], b)
	b.WriteString("() ")
	b.WriteString(strings.TrimSuffix(op, "="))
	b.WriteString(" ")
	e.emitNode(v.RHS[0], b)
	b.WriteString(")")
}

// emitSigIncDec 处理 sig 的后缀 ++/--（对齐 syntax.signal.go 的 ExSignalIncDec）。
// parser 把 `count++` 拆成父块下相邻的两个 NExprStmt：前者仅含 sig 标识符，
// 后者仅含 ++/-- 标点。这里合并发射 `count(count() + 1)` 并标记后继跳过。
func (e *Emitter) emitSigIncDec(n *Node, b *strings.Builder) bool {
	// 当前 NExprStmt 的唯一有效子节点须是 sig 左值（标识符或 selector 尾字段）。
	var target *Node
	for _, c := range n.Children {
		if c.Kind == NTrivia {
			continue
		}
		if target != nil {
			return false // 多个有效子节点 → 不是裸 `count`
		}
		target = c
	}
	if target == nil || !isSigLValue(target, e.ctx) {
		return false
	}
	// 在父的兄弟里找紧随的 ++/-- NExprStmt（跳过 trivia / 空语句）。
	inc, incIdx := e.findFollowingIncDec(n)
	if inc == nil {
		return false
	}
	op := incDecOp(inc)
	if op == "" {
		return false
	}
	if e.skipNodes == nil {
		e.skipNodes = make(map[*Node]bool)
	}
	e.skipNodes[inc] = true
	_ = incIdx

	// 发射 target(target() ± 1)。
	e.emitSigCallTarget(target, b)
	b.WriteString("(")
	e.emitSigCallTarget(target, b)
	b.WriteString("() ")
	if op == "++" {
		b.WriteString("+")
	} else {
		b.WriteString("-")
	}
	b.WriteString(" 1)")
	return true
}

// findFollowingIncDec 在 n 的父块里，从 n 之后找第一个 ++/-- 的 NExprStmt。
// 中间允许 trivia 与空语句（parser 会在语句间插入 `;` 的 NEmptyStmt）。
func (e *Emitter) findFollowingIncDec(n *Node) (*Node, int) {
	if n.Parent == nil {
		return nil, -1
	}
	sibs := n.Parent.Children
	idx := -1
	for i, c := range sibs {
		if c == n {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil, -1
	}
	for i := idx + 1; i < len(sibs); i++ {
		c := sibs[i]
		if c.Kind == NTrivia || (c.Kind == NEmptyStmt) {
			continue
		}
		if c.Kind == NExprStmt && incDecOp(c) != "" {
			return c, i
		}
		return nil, -1 // 遇到的下一个有效语句不是 ++/--
	}
	return nil, -1
}

// incDecOp 返回 NExprStmt 携带的 ++/-- 运算符（其唯一有效子节点是标点），否则空串。
func incDecOp(n *Node) string {
	if n == nil || n.Kind != NExprStmt {
		return ""
	}
	for _, c := range n.Children {
		if c.Kind == NTrivia {
			continue
		}
		if c.Kind == NPunct && (c.Text() == "++" || c.Text() == "--") {
			return c.Text()
		}
		return ""
	}
	return ""
}

// isSigSelectorRead 判断 NSelector 的尾字段是 sig 字段（读调用化）。
func isSigSelectorRead(n *Node, ctx *EmitCtx) bool {
	v, ok := n.View.(*SelectorView)
	return ok && v.Field != nil && ctx.isSigRef(v.Field)
}

// emitSigSelector 输出 `p.f()`：base 走 emitNode、字段名走 identName（pub 改名）。
func (e *Emitter) emitSigSelector(n *Node, b *strings.Builder) {
	v := n.View.(*SelectorView)
	e.emitNode(v.Base, b)
	b.WriteString(".")
	b.WriteString(e.identName(v.Field))
	b.WriteString("()")
}

// emitSigCallTarget 输出 sig 写目标的 callee（n 或 p.f），不加读 ()。
func (e *Emitter) emitSigCallTarget(n *Node, b *strings.Builder) {
	if n.Kind == NIdent {
		b.WriteString(e.identName(n))
		return
	}
	if n.Kind == NSelector {
		if v, ok := n.View.(*SelectorView); ok {
			if len(v.Base.Children) == 0 {
				b.WriteString(e.leafEmitted(v.Base))
			} else {
				for _, c := range v.Base.Children {
					b.WriteString(leafText(c))
				}
			}
			b.WriteString(".")
			b.WriteString(e.identName(v.Field))
			return
		}
	}
	b.WriteString(leafText(n))
}
