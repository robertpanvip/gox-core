package gxcore

// query.go —— gxcore 面向 LSP/IDE 的「位置 → 语义」门面（docs/24 §2.3 P3）。
//
// 背景：gox-lsp（internal/lsp 与 pkg/goxlsp）原先用各自的正则 SymbolMap.At()
// 做定义/悬停——那是「按名字取首个」的近似，无法处理遮蔽/作用域，且与 PSI 侧
// 的 gxcore 精确语义漂移。P3 把两套 LSP 的语义查询统一改调本门面：
//
//   - 输入是 LSP 坐标（0 基 line + 0 基 UTF-8 字节列，与编译器内部一致）；
//   - 门面把坐标落到 AST 的 NodeID，再经 Semantics 的精确边回答；
//   - 查询一律 by NodeID，内部不按名字全局扫描（用户明确否定过按名解析）。
//
// 消费者仍可保留各自的补全/大纲/rename 词法逻辑；定义与悬停这类「语义」查询
// 优先走这里，std/外部符号（类型图）缺席时自然回退原有路径。

import "sort"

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

// Query 绑定一份源码的 AST + 语义，提供位置查询。非并发安全（每个 Session 一份）。
type Query struct {
	AST  *AST
	Sema *Semantics
	src  string
	// lineStart[i] 是第 i 行的首字节偏移（0 基行）。
	lineStart []int
}

// NewQuery 对源码建 AST + 语义并返回查询门面。空源码也返回非 nil（查询全 miss）。
func NewQuery(src string) *Query {
	a := Parse(src)
	q := &Query{AST: a, Sema: Analyze(a), src: src}
	q.lineStart = []int{0}
	for i := 0; i < len(src); i++ {
		if src[i] == '\n' {
			q.lineStart = append(q.lineStart, i+1)
		}
	}
	return q
}

// nodeSpan 返回节点覆盖的 [Start,End) 字节偏移（对声明节点下探到其标识符锚点，
// 使跳转定位到名字而非整个函数体）。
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

// NamedNodeAtOffset 返回覆盖 GX 字节偏移 off 的最内层命名节点（NIdentExpr 优先）。
// 供外部消费者（如 gxserver 的 std 类型层回退）在光标落在标识符内部时锚定节点——
// 与 Definition/Hover 位置查询同一套命中规则，避免各端重写遍历。未命中返回 nil。
func (q *Query) NamedNodeAtOffset(off int) *Node {
	return q.nodeAt(off)
}

// nodeAt 返回覆盖 off 的最内层命名节点（NIdentExpr 优先），供位置查询锚定 NodeID。
// 光标语义：off 落在 [Start, End] 闭区间内即命中（LSP character 常指向标识符内某处）。
func (q *Query) nodeAt(off int) *Node {
	if off < 0 || q.AST == nil {
		return nil
	}
	// 邻近查找（对标 gopls definition/nearby.txt）：光标落在 `*T` 的 '*' 上时，
	// 语义上应解析到类型名 T。类型引用节点的范围精确覆盖 T（供 rename/references
	// 精确编辑），故此处特判 '*'：向后跳过空白，找起点在该处、且父为声明节点的
	// NIdentExpr（即类型标注引用）。乘法/解引用的标识符父节点非声明，不会误伤。
	if off < len(q.src) && q.src[off] == '*' {
		if n := q.typeRefAfterStar(off); n != nil {
			return n
		}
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
		// 声明节点覆盖整个函数/块；光标落在函数体内部未解析的调用上时，
		// 不能把外层声明当成光标符号（曾导致点导入裸名误跳到 function run）。
		// 声明节点只在名字锚点区间内参与命中。
		if n.IsDeclaration && !q.inDeclarationName(n, off) {
			continue
		}
		// 优先 NIdentExpr（最细粒度锚点）；同等取区间更短者。
		if best == nil ||
			(n.Kind == NIdentExpr && best.Kind != NIdentExpr) ||
			(n.Kind == best.Kind && (n.End-n.Start) < (best.End-best.Start)) {
			best = n
		}
	}
	return best
}

// inDeclarationName 判断光标是否落在声明节点的名字锚点上。
// 声明节点本身覆盖整个函数/块，若不限定名字区间，函数体内未解析的标识符
// 会误命中外层声明（返回外层函数名），掩盖真正的跨包/点导入解析。
func (q *Query) inDeclarationName(n *Node, off int) bool {
	if n == nil || n.Name == "" {
		return false
	}
	for _, ci := range n.Children {
		if ci < 0 || ci >= len(q.AST.Nodes) {
			continue
		}
		c := &q.AST.Nodes[ci]
		if c.Kind == NIdentExpr && c.Name == n.Name {
			return off >= c.Start && off <= c.End
		}
	}
	// 没有独立名字锚点的声明（如枚举成员）自身即锚点。
	if n.End-n.Start <= len(n.Name)+2 {
		return off >= n.Start && off <= n.End
	}
	return false
}

// typeRefAfterStar 在 off（指向 '*'）之后寻找类型标注的 NIdentExpr 引用节点：
// 跳过空白后，取起点恰在该位置、且父节点是声明节点的 NIdentExpr。
// 仅服务 nearby 跳转，不改变节点本身的编辑范围。
func (q *Query) typeRefAfterStar(off int) *Node {
	p := off + 1
	for p < len(q.src) && (q.src[p] == ' ' || q.src[p] == '\t') {
		p++
	}
	for i := range q.AST.Nodes {
		n := &q.AST.Nodes[i]
		if n.Kind != NIdentExpr || n.Start != p {
			continue
		}
		if n.Parent < 0 || !q.AST.Nodes[n.Parent].IsDeclaration {
			continue
		}
		return n
	}
	return nil
}

// resolveDefID 把光标命中的节点解析到声明节点 ID：
//   - 声明节点本身 → 自身；
//   - 声明的名字锚点（NIdentExpr，父为声明）→ 上溯到父声明；
//   - 引用节点 → 走精确边 RefToDef。
//
// 未解析的引用返回 NullNodeID。
func (q *Query) resolveDefID(n *Node) NodeID {
	if n == nil {
		return NullNodeID
	}
	if n.IsDeclaration {
		return n.ID
	}
	if n.Parent >= 0 {
		p := &q.AST.Nodes[n.Parent]
		if p.IsDeclaration && p.Name == n.Name {
			return p.ID
		}
	}
	return q.Sema.Resolve(n.ID)
}

// Definition 返回光标处符号的定义位置。仅本地精确语义；未解析或远离标识符返回 nil。
// 调用方在其上叠加类型图（std）兜底即可覆盖全部场景。
func (q *Query) Definition(line, byteCol int) *DefResult {
	off := q.byteOffset(line, byteCol)
	n := q.nodeAt(off)
	if n == nil {
		return nil
	}
	defID := q.resolveDefID(n)
	if defID == NullNodeID {
		return nil
	}
	def := q.AST.NodeByID(defID)
	if def == nil || def.Name == "" {
		return nil
	}
	start, end := q.nodeSpan(def)
	sym := q.Sema.SymbolAt(defID)
	role := RoleVariable
	if sym != nil {
		role = sym.Role
	}
	return &DefResult{
		Loc: q.lineCol(start), End: q.lineCol(end), Name: def.Name, Role: role,
		RefID: n.ID, DefID: defID,
	}
}

// ResolveIDAt 返回光标处节点解析到的声明 NodeID（by 精确边）。
// 声明锚点上溯到父声明；未解析引用返回 nil。供 byId 架构的服务端按节点消费。
func (q *Query) ResolveIDAt(line, byteCol int) *NodeID {
	off := q.byteOffset(line, byteCol)
	n := q.nodeAt(off)
	if n == nil {
		return nil
	}
	id := q.resolveDefID(n)
	if id == NullNodeID {
		return nil
	}
	return &id
}

// HoverByID 按节点 ID 返回类型/说明（byId 架构服务端用）。
func (q *Query) HoverByID(id NodeID) *HoverResult {
	def := q.AST.NodeByID(id)
	if def == nil || def.Name == "" {
		return nil
	}
	sym := q.Sema.SymbolAt(id)
	if sym == nil {
		return &HoverResult{Name: def.Name, Doc: "symbol " + def.Name, NodeID: id}
	}
	doc := "symbol " + sym.Name
	switch sym.Role {
	case RoleFunction:
		doc = "函数 " + sym.Name
	case RoleParameter:
		doc = "参数 " + sym.Name
	case RoleType:
		doc = "类型 " + sym.Name
	case RoleEnum:
		doc = "枚举成员 " + sym.Name
	}
	return &HoverResult{Name: sym.Name, TypeText: sym.TypeText, Doc: doc, Role: sym.Role, NodeID: id}
}

// Hover 返回光标处符号的类型/说明。优先取声明侧符号（类型文本更完整），再退到引用侧。
func (q *Query) Hover(line, byteCol int) *HoverResult {
	off := q.byteOffset(line, byteCol)
	n := q.nodeAt(off)
	if n == nil {
		return nil
	}
	id := q.resolveDefID(n)
	if id == NullNodeID {
		// 未解析引用（如 std/外部符号）：returns nil，让调用方回退类型图。
		return nil
	}
	return q.HoverByID(id)
}

// References 返回光标处符号的全部引用位置（精确边 def→refs）。
// 若光标在声明上，直接取其 defToRefs；若在引用上，先解析到声明再取。
func (q *Query) References(line, byteCol int) []Range {
	off := q.byteOffset(line, byteCol)
	n := q.nodeAt(off)
	if n == nil {
		return nil
	}
	defID := q.resolveDefID(n)
	if defID == NullNodeID {
		return nil
	}
	refs := q.Sema.References(defID) // 已按源码顺序
	out := make([]Range, 0, len(refs))
	for _, rid := range refs {
		rn := q.AST.NodeByID(rid)
		if rn == nil {
			continue
		}
		start, end := q.nodeSpan(rn)
		out = append(out, Range{Start: q.lineCol(start), End: q.lineCol(end)})
	}
	return out
}

// RenameTarget 是一次精确重命名的目标集合：声明锚点 + 该声明的全部精确引用。
// 仅包含词法作用域内解析到同一 NodeID 的位置，同名但不同作用域的符号不会混入
// （对标 gopls rename：遮蔽符号只改内层声明与其引用）。
// 未解析（std/外部符号）返回 nil，供调用方回退类型图/符号表路径。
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
