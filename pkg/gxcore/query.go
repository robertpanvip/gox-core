package gxcore

// query.go —— gxcore 面向 LSP/IDE 的「位置 → 语义」门面（docs/24 §2.3 P3）。
//
// 语义权威来自 frontast 的只读 AST：每棵语法树的标识符叶在 Parse 时已按词法作用域
// 解析好 Bind（声明名叶指向自身 Binding，引用叶指向最近的同名声明，遮蔽天然处理），
// IsDeclName 区分声明锚点与引用。本门面只做「坐标 → 标识符叶 → Bind → 声明叶」的
// 投影，不再自建 token 解析器、不按名字全局扫描。
//
// 对外 API（Loc/Range/DefResult/HoverResult/RenameTarget、NodeID）保持不变：
// NodeID 仍取旧 AST 的稳定身份，由声明/引用叶的字节偏移反查得到，供 HoverByID 等
// byId 消费者与 q.Sema 的既有边继续协作；本轮只替换位置查询的语义来源。

import (
	"sort"

	"github.com/robertpanvip/gox-core/pkg/frontast"
)

// Loc 是一个 0 基源码位置。Col 为 UTF-8 字节列（与 compiler.Position 一致）。
type Loc struct {
	Line int
	Col  int
}

// Range 是半开区间 [Start, End)，列均为 UTF-8 字节列。
type Range struct {
	Start Loc
	End   Loc
}

// DefResult 是一次定义查询的结果：声明标识符的位置与名字。
type DefResult struct {
	Loc   Loc
	End   Loc
	Name  string
	Role  SymbolRole
	RefID NodeID // 触发查询的引用节点（供调用方做 shadowing 断言）
	DefID NodeID // 命中的声明节点
}

// HoverResult 是一次悬停查询的结果。
type HoverResult struct {
	Name     string
	TypeText string
	Doc      string
	Role     SymbolRole
	NodeID   NodeID
}

// Query 绑定一份源码的 frontast 语法树，提供位置查询。非并发安全（每 Session 一份）。
type Query struct {
	// AST/Sema 是遗留兼容字段：尚未迁移的 workspace/typednav/typelink/editorapi
	// 仍经由它们取 bindings/AST。位置查询本身已不再依赖二者。
	AST  *AST
	Sema *Semantics

	src  string
	root *frontast.Node // frontast 语法树（Parse 时已完成名字解析）
	// lineStart[i] 是第 i 行的首字节偏移（0 基行）。
	lineStart []int
	// idAtOffset 把标识符叶的起始字节偏移映射到旧 AST 的 NodeID（兼容 byId 消费者）。
	idAtOffset map[int]NodeID
}

// NewQuery 对源码建 frontast 语法树并返回查询门面。空源码也返回非 nil（查询全 miss）。
func NewQuery(src string) *Query {
	q := &Query{src: src}
	q.lineStart = []int{0}
	for i := 0; i < len(src); i++ {
		if src[i] == '\n' {
			q.lineStart = append(q.lineStart, i+1)
		}
	}
	q.root = frontast.Parse(src)
	// 兼容：仍建旧 AST/Sema 供未迁移模块使用；并从旧 AST 建立 offset→NodeID 索引。
	q.AST = Parse(src)
	q.Sema = Analyze(q.AST)
	// 算法层的语义查询源指向与 q.root 同一棵树的 facade，避免二次 Parse 带来的
	// binding 实例不一致；Node.Bind 在 Parse 时已解析好，遮蔽/字段/方法均可靠。
	if q.Sema != nil {
		q.Sema.bindings = newFrontBindings(q.root)
	}
	q.idAtOffset = map[int]NodeID{}
	if q.AST != nil {
		for i := range q.AST.Nodes {
			n := &q.AST.Nodes[i]
			if n.Name != "" {
				// 同一偏移可能有 PARAMETER 与 IDENT_EXPR，取最内层（最后写入者）。
				q.idAtOffset[n.Start] = n.ID
			}
		}
	}
	return q
}

// byteOffset 把 0 基 (line, byteCol) 转成字节偏移；越界返回 -1。
func (q *Query) byteOffset(line, byteCol int) int {
	if line < 0 || line >= len(q.lineStart) || byteCol < 0 {
		return -1
	}
	off := q.lineStart[line] + byteCol
	if off > len(q.src) {
		return -1
	}
	// 不允许跨到下一行（列超过本行长度视为落空）。
	if line+1 < len(q.lineStart) && off >= q.lineStart[line+1] {
		return -1
	}
	return off
}

// lineCol 把字节偏移转成 0 基 (line, byteCol)。
func (q *Query) lineCol(off int) Loc {
	if off < 0 {
		off = 0
	}
	if off > len(q.src) {
		off = len(q.src)
	}
	li := sort.Search(len(q.lineStart), func(i int) bool {
		return q.lineStart[i] > off
	}) - 1
	if li < 0 {
		li = 0
	}
	return Loc{Line: li, Col: off - q.lineStart[li]}
}

// leafAtOffset 返回起点恰好为 off 的 frontast 标识符叶（NIdent 且有名）。
// 光标语义：off 落在 [start, start+len(Name)] 内视为命中，取覆盖它的最内层叶。
func (q *Query) leafAtOffset(off int) *frontast.Node {
	if off < 0 || q.root == nil {
		return nil
	}
	var best *frontast.Node
	var walk func(*frontast.Node)
	walk = func(n *frontast.Node) {
		if n == nil {
			return
		}
		if n.Kind == frontast.NIdent && n.Name != "" {
			start := n.Tok.Pos.Offset
			end := start + len(n.Text())
			// 光标落在标识符内部或紧邻起点即命中；优先更短（更内层）者。
			if off >= start && off <= end {
				if best == nil || len(n.Text()) < len(best.Text()) {
					best = n
				}
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(q.root)
	return best
}

// declLeafOf 从 Binding 找到声明名叶。
//
// Binding.Decl 指向声明节点（NFunc/NVar/NField/NEnumMember/...），声明锚点是它
// 子树里第一个同名的标识符叶。这里不要求叶的 Bind 指针与 b 相等：frontast 对方法
// 引用（f.open）会经 methodTable 生成一个同信息的新 Binding 实例，指针与声明侧不同，
// 但二者的 Decl 指向同一个 func 节点——按 Decl 子树 + 名字定位才是稳定的声明锚点。
func (q *Query) declLeafOf(b *frontast.Binding) *frontast.Node {
	if b == nil {
		return nil
	}
	if b.Decl != nil {
		// 先找 Bind 指针相等的叶（普通声明/引用共享 Binding 的常见情形）。
		var found *frontast.Node
		var walkBind func(*frontast.Node) bool
		walkBind = func(n *frontast.Node) bool {
			if found != nil || n == nil {
				return false
			}
			if n.Kind == frontast.NIdent && n.Name == b.Name && n.Bind == b {
				found = n
				return false
			}
			for _, c := range n.Children {
				if !walkBind(c) {
					return false
				}
			}
			return true
		}
		walkBind(b.Decl)
		if found != nil {
			return found
		}
		// 退化：按名字在 Decl 子树里定位（方法引用的新 Binding 实例）。
		var walkName func(*frontast.Node) bool
		walkName = func(n *frontast.Node) bool {
			if found != nil || n == nil {
				return false
			}
			if n.Kind == frontast.NIdent && n.Name == b.Name {
				found = n
				return false
			}
			for _, c := range n.Children {
				if !walkName(c) {
					return false
				}
			}
			return true
		}
		walkName(b.Decl)
		if found != nil {
			return found
		}
	}
	// 兜底：binding 未带 Decl 时，从整棵树按 Bind 指针相等找声明锚点。
	var found *frontast.Node
	var walkAll func(*frontast.Node)
	walkAll = func(n *frontast.Node) {
		if found != nil || n == nil {
			return
		}
		if n.Kind == frontast.NIdent && n.Name == b.Name && n.Bind == b {
			found = n
			return
		}
		for _, c := range n.Children {
			walkAll(c)
		}
	}
	walkAll(q.root)
	return found
}

// roleOfFrontBinding 把 frontast 的 BindKind 映射到对外 SymbolRole。
func roleOfFrontBinding(bk frontast.BindKind) SymbolRole {
	switch bk {
	case frontast.BFunc:
		return RoleFunction
	case frontast.BParam, frontast.BRecv, frontast.BResult:
		return RoleParameter
	case frontast.BType, frontast.BTypeParam:
		return RoleType
	case frontast.BEnumMember:
		return RoleEnum
	}
	return RoleVariable
}

// idOfLeaf 取标识符叶对应的兼容 NodeID。
func (q *Query) idOfLeaf(n *frontast.Node) NodeID {
	if n == nil {
		return NullNodeID
	}
	if id, ok := q.idAtOffset[n.Tok.Pos.Offset]; ok {
		return id
	}
	return NullNodeID
}

// resolveLeaf 把光标命中的叶解析到声明叶与绑定。
// 规则：声明名叶 → 自身；引用叶 → 其 Bind 指向的声明叶。
func (q *Query) resolveLeaf(n *frontast.Node) (*frontast.Node, *frontast.Binding) {
	if n == nil || n.Bind == nil {
		return nil, nil
	}
	decl := q.declLeafOf(n.Bind)
	if decl == nil {
		return nil, nil
	}
	return decl, n.Bind
}

// NamedNodeAtOffset 返回覆盖 GX 字节偏移 off 的最内层标识符叶。
// 保留其对外用途（std 类型层回退锚定），内部已走 frontast 命中规则。
func (q *Query) NamedNodeAtOffset(off int) *frontast.Node {
	return q.leafAtOffset(off)
}

// typeRefAfterStar 在 off（指向 '*'）之后寻找类型标注的标识符叶：
// 跳过空白后取起点恰在该位置的叶。仅服务 nearby 跳转，不改变节点编辑范围。
func (q *Query) typeRefAfterStar(off int) *frontast.Node {
	p := off + 1
	for p < len(q.src) && (q.src[p] == ' ' || q.src[p] == '\t') {
		p++
	}
	return q.leafAtOffset(p)
}

// leafForOffset 先按精确命中找叶；'*' 上再走 nearby 兜底。
func (q *Query) leafForOffset(off int) *frontast.Node {
	if n := q.leafAtOffset(off); n != nil {
		return n
	}
	if off >= 0 && off < len(q.src) && q.src[off] == '*' {
		return q.typeRefAfterStar(off)
	}
	return nil
}

// Definition 返回光标处符号的定义位置。仅本地精确语义；未解析或远离标识符返回 nil。
func (q *Query) Definition(line, byteCol int) *DefResult {
	off := q.byteOffset(line, byteCol)
	leaf := q.leafForOffset(off)
	if leaf == nil {
		return nil
	}
	decl, b := q.resolveLeaf(leaf)
	if decl == nil {
		return nil
	}
	start := decl.Tok.Pos.Offset
	end := start + len(decl.Text())
	return &DefResult{
		Loc:   q.lineCol(start),
		End:   q.lineCol(end),
		Name:  decl.Name,
		Role:  roleOfFrontBinding(b.Kind),
		RefID: q.idOfLeaf(leaf),
		DefID: q.idOfLeaf(decl),
	}
}

// ResolveIDAt 返回光标处节点解析到的声明 NodeID。未解析引用返回 nil。
func (q *Query) ResolveIDAt(line, byteCol int) *NodeID {
	d := q.Definition(line, byteCol)
	if d == nil || d.DefID == NullNodeID {
		return nil
	}
	id := d.DefID
	return &id
}

// HoverByID 按 NodeID 返回类型/说明（byId 架构服务端用）。
func (q *Query) HoverByID(id NodeID) *HoverResult {
	decl := q.AST.NodeByID(id)
	if decl == nil || decl.Name == "" {
		return nil
	}
	// 从声明名叶取 frontast 绑定，给出更完整的类型文本与 Role。
	leaf := q.leafAtOffset(decl.Start)
	var b *frontast.Binding
	if leaf != nil {
		b = leaf.Bind
	}
	role := RoleVariable
	if b != nil {
		role = roleOfFrontBinding(b.Kind)
	}
	doc := "symbol " + decl.Name
	switch role {
	case RoleFunction:
		doc = "函数 " + decl.Name
	case RoleParameter:
		doc = "参数 " + decl.Name
	case RoleType:
		doc = "类型 " + decl.Name
	case RoleEnum:
		doc = "枚举成员 " + decl.Name
	}
	typeText := ""
	if b != nil {
		typeText = b.Type.String()
	}
	return &HoverResult{Name: decl.Name, TypeText: typeText, Doc: doc, Role: role, NodeID: id}
}

// Hover 返回光标处符号的类型/说明。优先取声明侧绑定（类型文本更完整）。
func (q *Query) Hover(line, byteCol int) *HoverResult {
	off := q.byteOffset(line, byteCol)
	leaf := q.leafForOffset(off)
	if leaf == nil || leaf.Bind == nil {
		return nil
	}
	decl, b := q.resolveLeaf(leaf)
	if decl == nil {
		return nil
	}
	typeText := b.Type.String()
	role := roleOfFrontBinding(b.Kind)
	doc := "symbol " + decl.Name
	switch role {
	case RoleFunction:
		doc = "函数 " + decl.Name
	case RoleParameter:
		doc = "参数 " + decl.Name
	case RoleType:
		doc = "类型 " + decl.Name
	case RoleEnum:
		doc = "枚举成员 " + decl.Name
	}
	return &HoverResult{Name: decl.Name, TypeText: typeText, Doc: doc, Role: role, NodeID: q.idOfLeaf(decl)}
}

// References 返回光标处符号的全部引用位置。
// 遍历 frontast 树，收集所有 Bind 指向同一声明的标识符叶；声明名叶本身不计入。
func (q *Query) References(line, byteCol int) []Range {
	off := q.byteOffset(line, byteCol)
	leaf := q.leafForOffset(off)
	if leaf == nil || leaf.Bind == nil {
		return nil
	}
	b := leaf.Bind
	decl := q.declLeafOf(b)
	var out []Range
	var walk func(*frontast.Node)
	walk = func(n *frontast.Node) {
		if n == nil {
			return
		}
		if n.Kind == frontast.NIdent && n.Name == b.Name && n.Bind == b && n != decl {
			start := n.Tok.Pos.Offset
			out = append(out, Range{Start: q.lineCol(start), End: q.lineCol(start + len(n.Text()))})
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(q.root)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Start.Line != out[j].Start.Line {
			return out[i].Start.Line < out[j].Start.Line
		}
		return out[i].Start.Col < out[j].Start.Col
	})
	return out
}

// --- 遗留兼容：nodeAt/nodeSpan 供未迁移的 semantics.ControlFlowRange 使用，基于旧 AST。 ---
// 后续把 ControlFlowRange 迁到 frontast 后可删除。

// nodeSpan 返回旧 AST 节点覆盖的 [Start,End) 字节偏移（声明节点下探到名字锚点）。
func (q *Query) nodeSpan(n *Node) (int, int) {
	if n == nil {
		return -1, -1
	}
	start, end := n.Start, n.End
	if n.IsDeclaration && n.Name != "" {
		for _, ci := range n.Children {
			c := &q.AST.Nodes[ci]
			if c.Kind == NIdentExpr && c.Name == n.Name {
				start, end = c.Start, c.End
				break
			}
		}
	}
	return start, end
}

// nodeAt 返回旧 AST 中覆盖 off 的最内层命名节点。
func (q *Query) nodeAt(off int) *Node {
	if off < 0 || q.AST == nil {
		return nil
	}
	var best *Node
	for i := range q.AST.Nodes {
		n := &q.AST.Nodes[i]
		if n.Name == "" || !n.Named {
			continue
		}
		if off < n.Start || off > n.End {
			continue
		}
		if n.IsDeclaration {
			// 声明节点只在名字锚点区间内参与命中。
			ok := false
			for _, ci := range n.Children {
				c := &q.AST.Nodes[ci]
				if c.Kind == NIdentExpr && c.Name == n.Name && off >= c.Start && off <= c.End {
					ok = true
					break
				}
			}
			if !ok {
				continue
			}
		}
		if best == nil ||
			(n.Kind == NIdentExpr && best.Kind != NIdentExpr) ||
			(n.Kind == best.Kind && (n.End-n.Start) < (best.End-best.Start)) {
			best = n
		}
	}
	return best
}

// RenameTarget 是一次精确重命名的目标集合：声明锚点 + 该声明的全部精确引用。
type RenameTarget struct {
	Name      string  // 声明的标识符名（旧名）
	DeclRange Range   // 声明锚点区间
	RefRanges []Range // 全部引用区间（按源码顺序）
}

// RenameTargetAt 返回光标处本地符号的精确重命名目标。
func (q *Query) RenameTargetAt(line, byteCol int) *RenameTarget {
	d := q.Definition(line, byteCol)
	if d == nil {
		return nil
	}
	return &RenameTarget{
		Name:      d.Name,
		DeclRange: Range{Start: d.Loc, End: d.End},
		RefRanges: q.References(line, byteCol),
	}
}
