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

// EmitCtx 是生成期的语义上下文（只读输入树一次扫描得到，不写回树）。
type EmitCtx struct {
	// sigNames 是 sig 声明/字段的名字集合——读加 ()、写改 name(v) 的判据。
	sigNames map[string]bool
	// sigFieldNames 是 struct sig 字段名（selector 尾匹配用）。
	sigFieldNames map[string]bool
}

// NewEmitCtx 从只读树扫描 sig 语义事实（NVar{IsSig} / NField{IsSig}）。
func NewEmitCtx(root *Node) *EmitCtx {
	c := &EmitCtx{sigNames: map[string]bool{}, sigFieldNames: map[string]bool{}}
	walk(root, func(n *Node) bool {
		if n.IsSig && n.Name != "" {
			c.sigNames[n.Name] = true
			if n.Kind == NField {
				c.sigFieldNames[n.Name] = true
			}
		}
		return true
	})
	return c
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
		ruleSigAssign,   // sig 写：n = e → n(e)；selector p.f = e → p.f(e)
		ruleSigSelector, // sig 字段读：p.f → p.f()
		ruleSigIdent,    // sig 变量读：n → n()
	}}
}

// AddRule 追加自定义生成规则（新语言特性 = 加一条规则，不改输入树）。
func (e *Emitter) AddRule(r emitRule) { e.rules = append(e.rules, r) }

// Emit 从只读树生成 Go 文本。
func (e *Emitter) Emit(root *Node) string {
	var b strings.Builder
	e.emitNode(root, &b)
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
	if !ok || v.Field == nil || !ctx.sigFieldNames[v.Field.Name] {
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
	if n.Kind != NIdent || !ctx.sigNames[n.Name] || n.CallConverted {
		return false
	}
	// 声明里的名字叶不做读调用化（父是声明节点）。
	if p := n.Parent; p != nil && (p.Kind == NVar || p.Kind == NField) {
		return false
	}
	out.WriteString(n.Text())
	out.WriteString("()")
	return true
}

// isSigLValue 判断赋值左值是否为 sig（单标识符或 selector 尾字段）。
func isSigLValue(n *Node, ctx *EmitCtx) bool {
	if n.Kind == NIdent {
		return ctx.sigNames[n.Name]
	}
	if n.Kind == NSelector {
		if v, ok := n.View.(*SelectorView); ok && v.Field != nil {
			return ctx.sigFieldNames[v.Field.Name]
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
