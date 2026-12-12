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

import (
	"strings"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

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
	return GenerateWithMap(root, plan).Text
}

// SourceSpan 是生成输出中的一段文本与其源码位置的对应关系（sourcemap 单条）。
// 这是「生成的树/文本映射回源码」的核心：plan 的键是输入树的节点指针，节点自带
// Tok.Pos 与 From/To，因此每个输出片段都能反查到唯一源码区间，不依赖下标漂移。
type SourceSpan struct {
	OutStart, OutEnd int          // 输出文本 [OutStart,OutEnd) 字节区间
	SrcStart         compiler.Pos // 对应源码起点（含 Offset/Line/Col）
	SrcEnd           compiler.Pos // 对应源码终点（按来源叶原文长度推算）
	Origin           *Node        // 来源叶节点（只读指针）；插入片段为 nil
	Generated        bool         // true=由 plan 插入/替换产生，非源码原文
}

// GenResult 是带 sourcemap 的生成产物。Text 为生成的 Go 文本，Spans 按输出顺序
// 覆盖每一段非空输出；查询用 SourceToOutput / OutputToSource。
type GenResult struct {
	Text  string
	Spans []SourceSpan
}

// GenerateWithMap 从只读 AST + plan 生成文本并同时产出 sourcemap。
func GenerateWithMap(root *Node, plan *GenPlan) GenResult {
	if plan == nil {
		plan = NewGenPlan()
	}
	var b strings.Builder
	var spans []SourceSpan
	genInto(&b, root, plan, &spans)
	return GenResult{Text: b.String(), Spans: spans}
}

func genInto(b *strings.Builder, n *Node, plan *GenPlan, spans *[]SourceSpan) {
	if n == nil {
		return
	}
	if plan.drop[n] {
		return
	}
	if t, ok := plan.insertBefore[n]; ok {
		emit(b, spans, t, nil, true)
	}
	if len(n.Children) == 0 {
		if t, ok := plan.replace[n]; ok {
			emit(b, spans, t, n, true) // 替换文本映射回原叶的源码位置
		} else {
			emit(b, spans, n.Tok.Text, n, false) // 只读原始 token，不看 TextOverride
		}
	} else {
		for _, c := range n.Children {
			genInto(b, c, plan, spans)
		}
	}
	if t, ok := plan.insertAfter[n]; ok {
		emit(b, spans, t, nil, true)
	}
}

// emit 写入一段文本并记录 sourcemap。origin 为 nil（插入片段）时只记输出区间。
func emit(b *strings.Builder, spans *[]SourceSpan, text string, origin *Node, generated bool) {
	start := b.Len()
	b.WriteString(text)
	if spans == nil || text == "" || origin == nil {
		return
	}
	se := origin.Tok.Pos
	se.Offset += len(origin.Tok.Text)
	se.Col += len(origin.Tok.Text) // 单行 token 的列偏移，足够定位
	*spans = append(*spans, SourceSpan{
		OutStart:  start,
		OutEnd:    b.Len(),
		SrcStart:  origin.Tok.Pos,
		SrcEnd:    se,
		Origin:    origin,
		Generated: generated,
	})
}

// SourceToOutput 把源码字节偏移映射到输出偏移。若该偏移落在某来源叶的原文区间，
// 返回对应输出起点；被 plan 改写/插入产生的片段按其 Origin 反查。找不到返回 ok=false。
func (r GenResult) SourceToOutput(srcOff int) (int, bool) {
	for _, sp := range r.Spans {
		if sp.Origin == nil {
			continue
		}
		if srcOff >= sp.SrcStart.Offset && srcOff < sp.SrcEnd.Offset {
			return sp.OutStart, true
		}
	}
	return 0, false
}

// OutputToSource 把输出偏移映射到源码位置（IDE hover / 诊断回填用）。
func (r GenResult) OutputToSource(outOff int) (compiler.Pos, bool) {
	for _, sp := range r.Spans {
		if outOff >= sp.OutStart && outOff < sp.OutEnd {
			return sp.SrcStart, true
		}
	}
	return compiler.NoPos, false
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
