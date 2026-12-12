// emitter.go —— 基于只读 AST 树的「节点级旁路生成」范式（用户钦定方向）
//
// 用户的原话设计：遍历到某个 node 时就知道它是什么，读 sig 就加 `()`，
// 写就改成 `name(value)` 的函数调用形式——直接在写的时候改写，不回写输入树。
//
// 与 lower.go 的本质区别：
//   - lower.go：原地改 TextOverride/Dropped/Children，靠叶子序列 + offset 补丁。
//   - Emitter：只读树做一次前序遍历，每个节点由 kindDispatch 决定「原样输出 / 改写 /
//     跳过 / 包裹」，输出另建字符串；节点自带 From/To + Tok.Pos，sourcemap 天然可得。
//
// 这里给出可扩展的 Emitter 骨架 + sig 读写钩子作为实证（证明"基于树生成很简单"），
// 后续每个旧 lower pass 都可搬成一个 emitRule，组合成完整的 Go 生成器。
package frontast

import "strings"

// EmitCtx 是生成期的语义上下文（只读输入树，不写回树）。
//
// 关键修正：sig 判定不再用「全局名字集合」——那会在遮蔽场景全错
// （参数/局部变量与 sig 同名时误加 ()）。现在直接读每个标识符节点的 Bind：
// Parse 时已按词法作用域解析，引用叶 Bind 指向最近的声明，遮蔽自然生效。
type EmitCtx struct {
	resolver *Resolver

	// imports 是生成期需要注入到 package 之后的 import 行（文件级、去重）。
	// 各 emitRule 命中语法时登记需求（如 sig 声明 → Signal import），Emit 收尾时
	// 统一插入——与 compiler.ReconcileImports 的「集中注入」语义一致，且多个
	// 同类声明只注入一次。
	imports    []string
	importSeen map[string]bool
}

// signalImportLine 是 sig 声明降级所需注入的 Signal 包 import（与 compiler 默认 module 一致）。
const signalImportLine = `import Signal "github.com/robertpanvip/gox-core/runtime/signal"`

// NewEmitCtx 复用 Parse 时投影好的绑定（若树未解析则补做一次，保证独立可用）。
func NewEmitCtx(root *Node) *EmitCtx {
	r := Resolve(root)
	return &EmitCtx{resolver: r, importSeen: map[string]bool{}}
}

// needImport 登记一条待注入 import（去重）。规则在遍历中调用，Emit 收尾统一插入。
func (c *EmitCtx) needImport(line string) {
	if c.importSeen == nil {
		c.importSeen = map[string]bool{}
	}
	if !c.importSeen[line] {
		c.importSeen[line] = true
		c.imports = append(c.imports, line)
	}
}

// isSigRef 判定标识符引用是否绑定到 sig（含 sig 字段），已正确处理遮蔽。
func (c *EmitCtx) isSigRef(n *Node) bool {
	if n == nil || n.Bind == nil {
		return false
	}
	return n.Bind.IsSig()
}

// emitRule 是单个节点的生成规则：返回 true 表示已自行输出（含子节点），
// 框架不再遍历其 Children；返回 false 走默认（递归输出 Children / 叶 Tok.Text）。
type emitRule func(n *Node, out *strings.Builder, ctx *EmitCtx) bool

// Emitter 是节点级旁路生成器。规则按注册顺序匹配，命中首个即止。
type Emitter struct {
	rules []emitRule
	ctx   *EmitCtx
}

// NewEmitter 创建 emitter，内置默认规则集（sig 读/写 + 基础 passthrough）。
func NewEmitter(ctx *EmitCtx) *Emitter {
	return &Emitter{ctx: ctx, rules: []emitRule{
		ruleLetDecl,         // let 声明：let n = e → n := e；let n T = e → var n T = e
		ruleSigDecl,         // sig 声明：sig n = e → var n = Signal.New(e) 等三分支
		ruleUnionGuardBlock, // union 参数守卫：函数体 { 后插入 switch 类型守卫
		ruleUnion,           // 联合类型擦除：A|B → any（参数/返回/var/type/字段）
		ruleSigAssign,       // sig 写：n = e → n(e)；selector p.f = e → p.f(e)
		ruleSigSelector,     // sig 字段读：p.f → p.f()
		ruleSigIdent,        // sig 变量读：n → n()
	}}
}

// AddRule 追加自定义生成规则（新语言特性 = 加一条规则，不改输入树）。
func (e *Emitter) AddRule(r emitRule) { e.rules = append(e.rules, r) }

// Emit 从只读树生成 Go 文本。遍历各节点由规则改写，收尾时把规则登记的
// import 统一注入到 package 子句之后（多声明只注入一次）。
func (e *Emitter) Emit(root *Node) string {
	var b strings.Builder
	e.emitNode(root, &b)
	body := b.String()
	if len(e.ctx.imports) == 0 {
		return body
	}
	return injectImports(body, e.ctx.imports)
}

// injectImports 在 package 子句其后（首个换行后）插入 import 行。
// compiler 的产物格式为 `package p\n\n<import...>\n<原后续>`，即在 package 行的
// 换行之后插入一个空行 + 各 import 行。源码原有 import 由规则原样输出，保留在后。
func injectImports(body string, imports []string) string {
	if len(imports) == 0 {
		return body
	}
	// 找 package 子句行尾的第一个 '\n'。
	pkgIdx := strings.Index(body, "package ")
	if pkgIdx < 0 {
		return body
	}
	nl := strings.IndexByte(body[pkgIdx:], '\n')
	if nl < 0 {
		return body
	}
	at := pkgIdx + nl + 1
	var b strings.Builder
	b.WriteString(body[:at])
	b.WriteString("\n")
	for _, imp := range imports {
		b.WriteString(imp)
		b.WriteString("\n")
	}
	b.WriteString(body[at:])
	return b.String()
}

func (e *Emitter) emitNode(n *Node, b *strings.Builder) {
	if n == nil {
		return
	}
	for _, r := range e.rules {
		if r(n, b, e.ctx) {
			return // 规则已完整输出该子树
		}
	}
	// 默认：叶子输出原文 token，内部节点递归 Children（只读，不改树）。
	if len(n.Children) == 0 {
		b.WriteString(n.Tok.Text)
		return
	}
	for _, c := range n.Children {
		e.emitNode(c, b)
	}
}

// ---------- let 声明规则：let n = e → n := e；let n T = e → var n T = e ----------

// emitSubtree 用当前 emitter 的同一套规则生成子树（供改写型规则递归消费子节点，
// 使表达式里的 sig 读写等规则仍生效）。
func (e *Emitter) emitSubtree(n *Node, out *strings.Builder) {
	e.emitNode(n, out)
}

// ruleLetDecl 降级 let 声明。命中 NVar{IsLet} 后逐 Children 输出：
//   - 关键字 let：无类型时丢弃、有类型时改写成 var；
//   - 赋值符 =：无类型时改写成 :=（短声明）、有类型时保留 =；
//   - 名字/类型/trivia/初始化表达式：原样递归（表达式仍走 sig 读写等规则）。
//
// 无 = 的非声明形态（let n，下游报错）不改，原样透传交默认遍历。
func ruleLetDecl(n *Node, out *strings.Builder, ctx *EmitCtx) bool {
	if n.Kind != NVar || !n.IsLet {
		return false
	}
	v, ok := n.View.(*VarView)
	if !ok || len(v.Names) == 0 {
		return false
	}
	// 找顶层赋值符 '='（跳过 trivia 与名字/类型子树内部）；无 '=' 则非声明形态。
	eqIdx := -1
	for i, c := range n.Children {
		if c.Kind == NPunct && c.Text() == "=" {
			eqIdx = i
			break
		}
	}
	if eqIdx < 0 {
		return false
	}
	e := NewEmitter(ctx)
	for i, c := range n.Children {
		if c.Kind == NKeyword && c.Text() == "let" {
			if v.Type == nil {
				continue // let n = e：丢弃 let，'=→:=' 在后处理
			}
			out.WriteString("var") // let n T = e → var n T = e
			continue
		}
		if i == eqIdx {
			if v.Type == nil {
				out.WriteString(":=")
			} else {
				out.WriteString("=")
			}
			continue
		}
		e.emitSubtree(c, out)
	}
	return true
}

// ---------- sig 声明规则：sig n = e → var n = Signal.New(e) 等三分支 ----------

// ruleSigDecl 降级 sig 声明（NVar{IsSig}），对齐 compiler.signalExprEnd 的三分支：
//   - 无类型 + 有初值：sig n = e → var n = Signal.New(e)，登记 Signal import；
//   - 有类型 + 有初值：sig n T = e → var n any T = e（历史分支，不 New、不注入 import）；
//   - 无初值：sig n → var n any（合法 Go 占位）。
//
// 右侧表达式原样递归——裸 sig 读会由 ruleSigIdent 加 ()（如 sig b = a → New(a())）。
// 无标识符形态（sig 后非名字）原样透传，交下游报错。
func ruleSigDecl(n *Node, out *strings.Builder, ctx *EmitCtx) bool {
	if n.Kind != NVar || !n.IsSig {
		return false
	}
	v, ok := n.View.(*VarView)
	if !ok || len(v.Names) == 0 {
		return false
	}
	// 找顶层 '='（跳过 trivia，不进表达式子树）。
	eqIdx := -1
	for i, c := range n.Children {
		if c.Kind == NPunct && c.Text() == "=" {
			eqIdx = i
			break
		}
	}
	hasType := v.Type != nil
	e := NewEmitter(ctx)
	skipSpaceAfterEq := false
	for i, c := range n.Children {
		if c.Kind == NKeyword && c.Text() == "sig" {
			out.WriteString("var")
			continue
		}
		// 带类型分支：在类型节点前插 any → var n any T = e。
		if hasType && c == v.Type {
			out.WriteString("any ")
			e.emitSubtree(c, out)
			continue
		}
		if i == eqIdx {
			if hasType {
				out.WriteString(c.Text()) // '=' 原样
			} else {
				out.WriteString("= Signal.New(") // 无类型：Signal.New 包裹
				ctx.needImport(signalImportLine)
				skipSpaceAfterEq = true
			}
			continue
		}
		// 跳过 '=' 后的首个纯空白 trivia，避免生成 Signal.New( e)。
		if skipSpaceAfterEq && c.Kind == NTrivia {
			skipSpaceAfterEq = false
			if strings.TrimSpace(c.Text()) == "" {
				continue
			}
		}
		skipSpaceAfterEq = false
		e.emitSubtree(c, out)
	}
	// 收尾：无类型有初值闭合 New(...)，无初值补 ` any` 占位。
	if eqIdx >= 0 && !hasType {
		out.WriteString(")")
	} else if eqIdx < 0 {
		out.WriteString(" any")
	}
	return true
}

// ---------- union 规则：类型擦除 + 函数参数守卫 ----------

// ruleUnion 擦除联合类型：NUnion（A|B）→ any。成员节点与 trivia 不再输出。
// 覆盖函数参数、结果、var、type 别名、struct 字段等所有出现 NUnion 的位置。
func ruleUnion(n *Node, out *strings.Builder, ctx *EmitCtx) bool {
	if n.Kind != NUnion {
		return false
	}
	out.WriteString("any")
	return true
}

// unionParam 是一个需要守卫的联合参数：名字叶 + 成员类型文本（如 "int|string"）。
type unionParam struct {
	name    *Node
	members string
}

// funcUnionParams 收集函数声明参数里的联合类型参数（含共享类型回填后的视图）。
// 返回 nil 表示无联合参数。
func funcUnionParams(fn *Node) []unionParam {
	if fn == nil || fn.Kind != NFunc {
		return nil
	}
	v, ok := fn.View.(*FuncView)
	if !ok {
		return nil
	}
	var out []unionParam
	for _, p := range v.ParamsList {
		if p.Name == nil || p.Type == nil || p.Type.Kind != NUnion {
			continue
		}
		out = append(out, unionParam{name: p.Name, members: TypeText(p.Type)})
	}
	return out
}

// ruleUnionGuardBlock 在函数体块开头插入联合参数守卫。签名里的 NUnion 由 ruleUnion
// 擦成 any；这里只在 '{' 之后插入 compiler 一致形态的 switch 类型守卫：
//
//	switch x.(type) {
//	    case int, string:
//	    default:
//	        panic("gx: f: x expects int|string, got a non-matching type")
//	 }
//
// 函数名取 FuncView.Name，参数名/成员取 funcUnionParams。仅当父节点是 NFunc 且有
// 联合参数时命中；其余块走默认遍历。
func ruleUnionGuardBlock(n *Node, out *strings.Builder, ctx *EmitCtx) bool {
	if n.Kind != NBlock || n.Parent == nil || n.Parent.Kind != NFunc {
		return false
	}
	params := funcUnionParams(n.Parent)
	if len(params) == 0 {
		return false
	}
	fv, ok := n.Parent.View.(*FuncView)
	if !ok || fv.Name == nil {
		return false
	}
	e := NewEmitter(ctx)
	for i, c := range n.Children {
		e.emitSubtree(c, out)
		// 在 '{' 之后插入全部守卫。
		if i == 0 && c.Kind == NPunct && c.Text() == "{" {
			for _, p := range params {
				name := p.name.Text()
				members := p.members
				// 成员文本里的 '|' 在 case 中改为逗号。
				caseTypes := strings.ReplaceAll(members, "|", ", ")
				out.WriteString("\nswitch " + name + ".(type) {\n")
				out.WriteString("    case " + caseTypes + ":\n")
				out.WriteString("    default:\n")
				out.WriteString("        panic(\"gx: " + fv.Name.Name + ": " + name +
					" expects " + members + ", got a non-matching type\")\n")
				out.WriteString(" }")
			}
		}
	}
	return true
}

// ---------- sig 读写规则：用户例子「读加 ()，写改 name(v)」的直接实现 ----------

// ruleSigAssign 处理 sig 赋值：`n = e` → `n(e)`，`p.f = e` → `p.f(e)`。
// 只认简单左值（单个 NIdent 或 NSelector），复合左值走默认（保守）。
func ruleSigAssign(n *Node, out *strings.Builder, ctx *EmitCtx) bool {
	if n.Kind != NAssign {
		return false
	}
	v, ok := n.View.(*AssignView)
	if !ok || v.Op == nil || v.Op.Text() != "=" || len(v.LHS) != 1 || len(v.RHS) != 1 {
		return false
	}
	lhs := v.LHS[0]
	if !isSigLValue(lhs, ctx) {
		return false
	}
	// 写：直接输出左值的"调用形式" + ( + 右值 + )。
	emitSigCallTarget(lhs, out, ctx) // 写目标本身不加 ()，作为参数函数名的 callee
	out.WriteString("(")
	e := NewEmitter(ctx)
	e.emitNode(v.RHS[0], out)
	out.WriteString(")")
	return true
}

// ruleSigSelector 处理 sig 字段读：`p.f` → `p.f()`（只改尾部字段名，base 保持原样递归）。
func ruleSigSelector(n *Node, out *strings.Builder, ctx *EmitCtx) bool {
	if n.Kind != NSelector {
		return false
	}
	v, ok := n.View.(*SelectorView)
	if !ok || v.Field == nil || !ctx.isSigRef(v.Field) {
		return false
	}
	e := NewEmitter(ctx)
	e.emitNode(v.Base, out)
	out.WriteString(".")
	out.WriteString(v.Field.Text())
	out.WriteString("()")
	return true
}

// ruleSigIdent 处理 sig 变量读：`n` → `n()`。排除声明名（左值位置由 ruleSigAssign 处理）
// 与已被调化的 CallConverted 叶。
func ruleSigIdent(n *Node, out *strings.Builder, ctx *EmitCtx) bool {
	if n.Kind != NIdent || !ctx.isSigRef(n) || n.CallConverted {
		return false
	}
	// 声明名叶（参数/变量/字段名）不做读调用化。
	if ctx.resolver.IsDeclName(n) {
		return false
	}
	out.WriteString(n.Text())
	out.WriteString("()")
	return true
}

// isSigLValue 判断赋值左值是否为 sig（单标识符或 selector 尾字段）。
// 判据统一走节点 Bind（按作用域解析），遮蔽后同名局部变量不再误判为 sig。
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

// emitSigCallTarget 输出 sig 写目标的 callee 文本（n 或 p.f），不加读 ()。
func emitSigCallTarget(n *Node, out *strings.Builder, ctx *EmitCtx) {
	if n.Kind == NIdent {
		out.WriteString(n.Text())
		return
	}
	if n.Kind == NSelector {
		if v, ok := n.View.(*SelectorView); ok {
			// base 原样输出（不套 sig 读规则），避免把写目标误加了 ()。
			if len(v.Base.Children) == 0 {
				out.WriteString(v.Base.Text())
			} else {
				for _, c := range v.Base.Children {
					out.WriteString(leafText(c))
				}
			}
			out.WriteString(".")
			out.WriteString(v.Field.Text())
			return
		}
	}
	// 兜底：原样输出叶子/子树。
	out.WriteString(leafText(n))
}

// leafText 递归拼接子树的所有叶子原文（不套任何规则），用于写目标等"原样"位置。
func leafText(n *Node) string {
	if n == nil {
		return ""
	}
	if len(n.Children) == 0 {
		return n.Tok.Text
	}
	var b strings.Builder
	for _, c := range n.Children {
		b.WriteString(leafText(c))
	}
	return b.String()
}

// GenerateGoFromTree 是基于只读树的完整生成入口：扫描语义 → 节点级改写 → 输出 Go 文本。
// 树保持不变（Print(root) 仍等于源码原文）。
func GenerateGoFromTree(root *Node) string {
	return NewEmitter(NewEmitCtx(root)).Emit(root)
}
