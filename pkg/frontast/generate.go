// generate.go —— 旁路代码生成层（AST 只读 + 旁路生成，用户钦定方向）
//
// 与旧 Lower 的本质区别：
//   - 旧 Lower：在【输入树】上设 TextOverride/Dropped、替换 Children，破坏性原地改树。
//   - 新 Generate：输入树【只读】；各 transform 产出一份 GenPlan（改写计划），
//     Generate 按 Children 顺序遍历叶子、查 plan 决定输出，全程不碰输入树。
//
// GenPlan 是「对哪些节点做什么」的声明式描述：
//   - Replace: 叶节点输出替换为指定文本（等价旧 TextOverride）
//   - Drop:    节点输出跳过（等价旧 Dropped）
//   - InsertBefore/InsertAfter: 在节点前/后插入文本（等价旧 Children 插入）
//
// 这样 AST 保持 Parse 时的原貌（Print(Parse(src))==src 恒久成立），所有降级都表达为
// plan，可组合、可回放、可对拍。当前阶段先打通恒等原型与 plan 数据结构，
// 后续把 lower pass 逐个改写为「读视图 → 产出 plan」。
package frontast

import "strings"

// GenPlan 是旁路生成的改写计划。键均为输入树中的节点指针（稳定身份）。
type GenPlan struct {
	replace      map[*Node]string
	drop         map[*Node]bool
	insertBefore map[*Node]string
	insertAfter  map[*Node]string
}

// NewGenPlan 创建空计划。
func NewGenPlan() *GenPlan {
	return &GenPlan{
		replace:      map[*Node]string{},
		drop:         map[*Node]bool{},
		insertBefore: map[*Node]string{},
		insertAfter:  map[*Node]string{},
	}
}

// Replace 声明把节点 n 的输出文本替换为 text。
func (p *GenPlan) Replace(n *Node, text string) {
	if n != nil {
		p.replace[n] = text
	}
}

// Drop 声明跳过节点 n 的输出。
func (p *GenPlan) Drop(n *Node) {
	if n != nil {
		p.drop[n] = true
	}
}

// InsertBefore 声明在节点 n 的输出之前插入 text。
func (p *GenPlan) InsertBefore(n *Node, text string) {
	if n != nil {
		p.insertBefore[n] += text
	}
}

// InsertAfter 声明在节点 n 的输出之后插入 text。
func (p *GenPlan) InsertAfter(n *Node, text string) {
	if n != nil {
		p.insertAfter[n] += text
	}
}

// merged 合并另一份计划（后写入者覆盖同键，insert 追加）。供多个 transform 组合。
func (p *GenPlan) merged(other *GenPlan) {
	for n, t := range other.replace {
		p.replace[n] = t
	}
	for n := range other.drop {
		p.drop[n] = true
	}
	for n, t := range other.insertBefore {
		p.insertBefore[n] += t
	}
	for n, t := range other.insertAfter {
		p.insertAfter[n] += t
	}
}

// Generate 从只读 AST + 改写计划产出 Go 文本。它只读取节点与 plan，
// 绝不修改输入树（不设 TextOverride/Dropped、不动 Children）。
func Generate(root *Node, plan *GenPlan) string {
	if plan == nil {
		plan = NewGenPlan()
	}
	var b strings.Builder
	genNode(&b, root, plan)
	return b.String()
}

func genNode(b *strings.Builder, n *Node, plan *GenPlan) {
	if n == nil {
		return
	}
	if plan.drop[n] {
		return
	}
	if t, ok := plan.insertBefore[n]; ok {
		b.WriteString(t)
	}
	if len(n.Children) == 0 {
		if t, ok := plan.replace[n]; ok {
			b.WriteString(t)
		} else {
			b.WriteString(n.Tok.Text) // 只读原始 token，不看 TextOverride
		}
	} else {
		for _, c := range n.Children {
			genNode(b, c, plan)
		}
	}
	if t, ok := plan.insertAfter[n]; ok {
		b.WriteString(t)
	}
}

// GenerateIdentity 是旁路生成的恒等原型：空计划下 Generate(Parse(src)) == src。
// 用于验证「只读 AST + 查表输出」管道无损，是后续 transform 的基线。
func GenerateIdentity(root *Node) string {
	return Generate(root, NewGenPlan())
}

// ---------------------------------------------------------------------------
// 旁路生成示例：基于只读视图生成全新的规范化文本（不查原文、不碰树）
// ---------------------------------------------------------------------------

// GenerateFuncSignature 演示「基于树生成源码很容易」：只读 FuncView + TypeInfo，
// 拼出规范化的 Go 函数签名 `func Name(p T, ...) R`。它不读取任何原始 token 文本，
// 全部信息来自第2层视图与第3层类型查询，产出的是全新字符串。
func GenerateFuncSignature(fn *Node) string {
	if fn == nil || fn.Kind != NFunc {
		return ""
	}
	v, ok := fn.View.(*FuncView)
	if !ok {
		return ""
	}
	var b strings.Builder
	b.WriteString("func ")
	if v.Name != nil {
		b.WriteString(v.Name.Name)
	}
	if len(v.TypeParamsList) > 0 {
		b.WriteString("[")
		for i, tp := range v.TypeParamsList {
			if i > 0 {
				b.WriteString(", ")
			}
			if tp.Name != nil {
				b.WriteString(tp.Name.Name)
			}
			if tp.Constraint != nil {
				b.WriteString(" ")
				b.WriteString(TypeOf(tp.Constraint).String())
			}
		}
		b.WriteString("]")
	}
	b.WriteString("(")
	for i, p := range v.ParamsList {
		if i > 0 {
			b.WriteString(", ")
		}
		if p.Name != nil {
			b.WriteString(p.Name.Name)
			b.WriteString(" ")
		}
		if p.Type != nil {
			b.WriteString(TypeOf(p.Type).String())
		}
		if p.Default != nil {
			b.WriteString(" = ")
			b.WriteString(TypeText(p.Default))
		}
	}
	b.WriteString(")")
	if v.Results != nil {
		r := TypeOf(v.Results)
		if s := r.String(); s != "" {
			b.WriteString(" ")
			b.WriteString(s)
		}
	}
	return b.String()
}
