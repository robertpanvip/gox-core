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

// isSignalSugarPrefix 判定源码书写的选择器前缀是否为 signal 语法糖占位包名。
// 历史上只认大写 `Signal.`；现已放开小写 `signal.` 同义（大小写无关）。
// 小写 `signal` 有一个防误伤口径：若它同时是本文件【其它包】的 import 包名
// （importPkgs 命中且 signalAlias != "signal"），说明用户引用的是自己的包，
// 不按占位符处理；否则（未导入任何名为 signal 的包，或导入的正是
// runtime/signal 无别名形态）按语法糖还原。
func (c *EmitCtx) isSignalSugarPrefix(name string) bool {
	if name == "Signal" {
		return true
	}
	if name == "signal" {
		return c.signalAlias == "signal" || !c.importPkgs["signal"]
	}
	return false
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
	if n == nil {
		return false
	}
	// 本文件解析到声明：Bind 优先（遮蔽的局部 var/param 以此保持非 sig，零回归）。
	if n.Bind != nil {
		return n.Bind.IsSig()
	}
	// 本文件无声明（Bind==nil）：名字可能由同包兄弟文件的包级 sig 声明。
	// Go 同包所有文件共享符号表，sig 降级为包级 var，跨文件引用应读调用化。
	// 仅注入了跨文件契约快照（-root/dist 模式）时清单非空，单文件模式零影响。
	return c.packageSigs[n.Name]
}

// emitSigDecl 降级 sig 声明：无论有无显式类型，都生成可调用的 Signal[T] 值，
// 使后续裸读调用化（n()）与 struct sig 字段的 Signal.Signal[T] 语义一致。
//
//	sig n = e     → var n = Signal.New(e)              （T 由初值推断）
//	sig n T = e   → var n = Signal.New[T](e)           （显式类型参数）
//	sig n         → var n = Signal.New[any](*new(any)) （无初值，any 零值）
//	sig n T       → var n = Signal.New[T](*new(T))      （无初值，T 零值）
//
// *new(T) 是 Go 泛型产生任意类型零值的惯用法，无需额外 runtime 支持。
// 右侧表达式走 emitNode（裸 sig 读自动加 ()、大写名自动 pub 改名）。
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
	// 所有 sig 声明都需要 Signal 包（构造器 New）；无论有无显式类型。
	e.ctx.needSignalImport()
	prefix := e.ctx.signalPrefix()
	skipTrivia := false
	for i, c := range n.Children {
		if c.Kind == NKeyword && c.Text() == "sig" {
			b.WriteString("var")
			continue
		}
		if hasType && c == v.Type {
			// 显式类型：在类型位置输出构造器前缀 Signal.New[T](
			b.WriteString("= ")
			b.WriteString(prefix)
			b.WriteString(".New[")
			e.emitNode(c, b)
			b.WriteString("](")
			skipTrivia = true
			continue
		}
		if i == eqIdx {
			if !hasType {
				b.WriteString("= ")
				b.WriteString(prefix)
				b.WriteString(".New(")
				skipTrivia = true
			} else {
				// 显式类型分支：'=' 由上面的类型锚点已吸收，跳过它与其后的空白。
				skipTrivia = true
			}
			continue
		}
		if skipTrivia && c.Kind == NTrivia {
			skipTrivia = false
			if strings.TrimSpace(c.Text()) == "" {
				continue
			}
		}
		skipTrivia = false
		e.emitNode(c, b)
	}
	if eqIdx >= 0 {
		// 有初值：闭合 New 调用（类型分支的类型锚点已写 '('，无类型分支 New( 已写）。
		b.WriteString(")")
	} else if hasType {
		// 有类型无初值：类型锚点已写 '= Signal.New[T]('，补零值并闭合。
		b.WriteString("*new(")
		e.emitNode(v.Type, b)
		b.WriteString("))")
	} else {
		// 无类型无初值：循环里既无类型锚点也无 eq，构造器前缀尚未输出，整段补上。
		b.WriteString(" = ")
		b.WriteString(prefix)
		b.WriteString(".New[any](*new(any))")
		e.ctx.needSignalImport()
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
	if op != "=" && !isFlatCompoundOp(op) {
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
// parser 已把 `count++` 建成 NExprStmt→NIncDec（Name=++/--, Children=[操作数, op叶]），
// 这里直接消费该节点发射 `count(count() + 1)`，不再扫描父块相邻散叶（AST 第六轮）。
func (e *Emitter) emitSigIncDec(n *Node, b *strings.Builder) bool {
	// 找 NExprStmt 下唯一的 NIncDec：或直接子节点，或包在 NExprStmt 里。
	inc := n
	if n.Kind == NExprStmt {
		var found *Node
		for _, c := range n.Children {
			if c.Kind == NTrivia {
				continue
			}
			if c.Kind == NIncDec {
				if found != nil {
					return false
				}
				found = c
			}
		}
		if found == nil {
			return false
		}
		inc = found
	}
	if inc.Kind != NIncDec || (inc.Name != "++" && inc.Name != "--") {
		return false
	}
	// NIncDec 的操作数须是 sig 左值（标识符或 selector 尾字段）。
	var target *Node
	for _, c := range inc.Children {
		if c.Kind == NTrivia || c.Kind == NPunct {
			continue
		}
		target = c
		break
	}
	if target == nil || !isSigLValue(target, e.ctx) {
		return false
	}

	// 发射 target(target() ± 1)。
	e.emitSigCallTarget(target, b)
	b.WriteString("(")
	e.emitSigCallTarget(target, b)
	b.WriteString("() ")
	if inc.Name == "++" {
		b.WriteString("+")
	} else {
		b.WriteString("-")
	}
	b.WriteString(" 1)")
	return true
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
