package gxcore

import (
	"sort"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// 本文件实现 gxcore 语义层：用 gox-core 已有的词法作用域引擎 syntax.Bind/ResolveAt
// 物化精确引用边（ref→def / def→refs），全部以 AST 的 NodeID 为身份。
//
// 为什么不用 goxlsp.Session 的 SymbolMap：那是按名字的近似（SymbolMap.At 只按 name
// 取首个），无法处理遮蔽/作用域；syntax.Bindings.ResolveAt 是编译器同款词法作用域
// 引擎（沿作用域链从内到外），才是 PSI 语义该有的 ground truth。
//
// 边界：语义查询 by NodeID，不做任何按名全局扫描（用户明确否定过"按名字解析"）。

// Symbol 是一个语义符号（声明或引用），锚定到 AST NodeID。
type Symbol struct {
	NodeID     NodeID
	Name       string
	Kind       SymbolKind
	Role       SymbolRole
	StartUTF16 int
	EndUTF16   int
	ResolvedTo NodeID // 仅引用有效：目标声明的 NodeID；未解析为 NullNodeID
	TypeText   string // 类型文本（尽力推断）
}

type SymbolKind uint8

const (
	SymDeclaration SymbolKind = iota + 1
	SymReference
)

// SymbolRole 对齐 framework 的 semantic role：1=function 2=parameter 3=variable 4=type 5=enum。
type SymbolRole uint8

const (
	RoleFunction  SymbolRole = 1
	RoleParameter SymbolRole = 2
	RoleVariable  SymbolRole = 3
	RoleType      SymbolRole = 4
	RoleEnum      SymbolRole = 5
)

// Semantics 是物化后的语义表。refToDef/defToRefs 正是 framework semantic.Table 的同构结构。
type Semantics struct {
	src       string
	Symbols   []Symbol
	RefToDef  map[NodeID]NodeID
	DefToRefs map[NodeID][]NodeID
	// ControlFlowLinks 把同一循环的控制流符号（for 关键字 + 其 body 内的
	// break/continue）互相链接，供 documentHighlight 成对高亮（对标 gopls
	// highlight.txt）。嵌套循环按 parent 链最近的 NForStmt 归组，不串层。
	ControlFlowLinks map[NodeID][]NodeID
	controlFlowSpans map[NodeID]Range // 控制流符号 NodeID → 精确区间（供 ControlFlowRange）
	bindings         *frontBindings
}

// Analyze 在源码之上构建语义表：语义权威来自 compiler 的 Node.Bind
// （Parse 时已按词法作用域解析，遮蔽/字段/方法/enum 均由 compiler 语义地基保证）。
//
// 兼容包装：等价于 AnalyzeTree(compiler.ParseContext(src))。已有前端上下文的调用方
// 应改用 AnalyzeTree 以共享同一棵树（一次 NewQuery 只 parse 一次）。
func Analyze(src string) *Semantics {
	return AnalyzeTree(compiler.ParseContext(src))
}

// AnalyzeTree 在给定的前端上下文（唯一 AST + 唯一 Resolver，见 compiler.
// FrontendContext）上构建语义表，不再重新解析源码。与 compiler 生态共享同一棵树
// 与同一批 Binding 实例，是「一棵 AST、一套语义事实」在 gxcore 侧的消费入口。
func AnalyzeTree(fe *compiler.FrontendContext) *Semantics {
	if fe == nil || fe.Root == nil {
		return nil
	}
	src := fe.Source
	// 语义查询源走 compiler facade（复用已有树，零解析）。
	bindings := newFrontBindings(fe.Root)

	s := &Semantics{
		src:       src,
		RefToDef:  map[NodeID]NodeID{},
		DefToRefs: map[NodeID][]NodeID{},
		bindings:  bindings,
	}

	// 语义权威来自 compiler：Parse 时每个标识符叶已按词法作用域挂好 Bind，
	// 声明名叶与引用叶共享同一 Binding（遮蔽天然处理）。这里直接物化为
	// Symbols/RefToDef/DefToRefs，NodeID 取标识符叶的字节偏移 +1，与 Query 一致。
	root := bindings.root
	// 声明锚点：对每个 Binding，取其声明名叶 → NodeID。
	declByBinding := map[*compiler.Binding]NodeID{}
	seenDecl := map[NodeID]bool{}
	var collectDecl func(*compiler.Node)
	collectDecl = func(n *compiler.Node) {
		if n == nil {
			return
		}
		if n.Kind == compiler.NIdent && n.Name != "" && n.Bind != nil {
			declLeaf := frontDeclLeaf(n.Bind)
			if declLeaf == n && !seenDecl[nodeIDAt(n.Tok.Pos.Offset)] {
				id := nodeIDAt(n.Tok.Pos.Offset)
				seenDecl[id] = true
				declByBinding[n.Bind] = id
				start := n.Tok.Pos.Offset
				end := start + len(n.Text())
				s.Symbols = append(s.Symbols, Symbol{
					NodeID: id, Name: n.Name, Kind: SymDeclaration,
					Role:       roleOfFrontBinding(n.Bind.Kind),
					StartUTF16: utf16At(src, start), EndUTF16: utf16At(src, end),
					TypeText: n.Bind.Type.String(),
				})
			}
		}
		for _, c := range n.Children {
			collectDecl(c)
		}
	}
	collectDecl(root)

	// 引用叶：Bind 指向声明但自身非声明锚点 → 物化精确边；Bind=nil 的标识符
	// （未解析符号，如外部函数）仍记为未解析引用（ResolvedTo=Null）。
	var collectRef func(*compiler.Node)
	collectRef = func(n *compiler.Node) {
		if n == nil {
			return
		}
		if n.Kind == compiler.NIdent && n.Name != "" && !isFrontDeclModifier(n) {
			id := nodeIDAt(n.Tok.Pos.Offset)
			if n.Bind != nil {
				declLeaf := frontDeclLeaf(n.Bind)
				if declLeaf != n {
					defID, ok := declByBinding[n.Bind]
					sym := Symbol{
						NodeID: id, Name: n.Name, Kind: SymReference,
						Role:       roleOfFrontBinding(n.Bind.Kind),
						StartUTF16: utf16At(src, n.Tok.Pos.Offset),
						EndUTF16:   utf16At(src, n.Tok.Pos.Offset+len(n.Text())),
					}
					if ok && defID != id {
						sym.ResolvedTo = defID
						sym.TypeText = n.Bind.Type.String()
						s.RefToDef[id] = defID
						s.DefToRefs[defID] = append(s.DefToRefs[defID], id)
					}
					s.Symbols = append(s.Symbols, sym)
				}
			} else if !seenDecl[id] {
				// 未解析标识符引用（external/unknown）：记为 REF，无精确边。
				s.Symbols = append(s.Symbols, Symbol{
					NodeID: id, Name: n.Name, Kind: SymReference, Role: RoleVariable,
					StartUTF16: utf16At(src, n.Tok.Pos.Offset),
					EndUTF16:   utf16At(src, n.Tok.Pos.Offset+len(n.Text())),
				})
			}
		}
		for _, c := range n.Children {
			collectRef(c)
		}
	}
	collectRef(root)

	sort.SliceStable(s.Symbols, func(i, j int) bool {
		return s.Symbols[i].StartUTF16 < s.Symbols[j].StartUTF16
	})
	s.buildControlFlowLinks(fe.Root)
	return s
}

// isFrontDeclModifier 判断标识符叶是否是声明修饰符/关键字（非引用）。
func isFrontDeclModifier(n *compiler.Node) bool {
	if n == nil {
		return true
	}
	switch n.Name {
	case "pub", "sig", "let", "const", "static", "package", "import", "func", "return", "var", "type":
		return true
	}
	return false
}

// frontDeclLeaf 返回绑定对应的声明名叶：Binding.Decl 子树里第一个与 b.Name 同名
// 的标识符叶。必须按名字匹配——参数的 Decl 指向整个 NFunc，子树首个标识符是函数名，
// 按名字才能定位到参数名本身。与 Query.declLeafOf 同口径。
func frontDeclLeaf(b *compiler.Binding) *compiler.Node {
	if b == nil || b.Decl == nil {
		return nil
	}
	var found *compiler.Node
	var walk func(*compiler.Node)
	walk = func(n *compiler.Node) {
		if n == nil || found != nil {
			return
		}
		if n.Kind == compiler.NIdent && n.Name == b.Name {
			found = n
			return
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(b.Decl)
	return found
}

// buildControlFlowLinks 物化控制流符号关联：把每个 for/break/continue 锚点归到
// 其所属循环，同组内互相链接（对标 gopls highlight.txt 的 highlightall 语义）。
//
// 归属算法（P1-C，基于 AST 嵌套关系，不再按源码顺序猜）：
//   - break/continue 归到「其祖先链上的最近 NFor」：loopNode(F) 是 for 关键字叶
//     F 向上的第一个 NFor；B 归属 F 当且仅当 loopNode(F) 是 B 的祖先。候选中取
//     源码位置最靠后者（最内层）。
//   - 函数边界：B 与 loopNode(F) 之间的祖先链上出现函数字面量（NLambda / NFunc）
//     时切断——lambda 里的 break/continue 不归属外层循环。
//   - compiler 对个别形态的嵌套 for 可能只建一个 NFor（内层 for 关键字作为子树叶
//     存在）；此时两个 for 关键字的 loopNode 相同，按「偏移最大且 ≤ B」取内层。
//     for 叶无 NFor 祖先的退化形态回退为「最近前置 for」（保持旧行为）。
func (s *Semantics) buildControlFlowLinks(root *compiler.Node) {
	s.ControlFlowLinks = map[NodeID][]NodeID{}
	s.controlFlowSpans = map[NodeID]Range{}
	if s.src == "" || root == nil {
		return
	}
	// 收集关键字叶（带节点指针，供祖先链判定）。
	type cfLeaf struct {
		off, end int
		kind     string // for / break / continue
		node     *compiler.Node
	}
	var forLeaves, branchLeaves []cfLeaf
	frontWalk(root, func(n *compiler.Node) bool {
		if n == nil {
			return true
		}
		if n.Kind == compiler.NKeyword || n.Kind == compiler.NIdent {
			t := n.Text()
			switch t {
			case "for":
				forLeaves = append(forLeaves, cfLeaf{off: n.Tok.Pos.Offset, end: n.Tok.Pos.Offset + len(t), kind: t, node: n})
			case "break", "continue":
				branchLeaves = append(branchLeaves, cfLeaf{off: n.Tok.Pos.Offset, end: n.Tok.Pos.Offset + len(t), kind: t, node: n})
			}
		}
		return true
	})
	sort.SliceStable(forLeaves, func(i, j int) bool { return forLeaves[i].off < forLeaves[j].off })

	// loopNodeOf 返回 for 关键字叶所属循环的结构节点：向上的第一个 NFor；
	// 无 NFor 祖先的退化形态回退到文件根（视为全局范围，保持旧最近前置行为）。
	loopNodeOf := func(f cfLeaf) *compiler.Node {
		for a := f.node.Parent; a != nil; a = a.Parent {
			if a.Kind == compiler.NFor {
				return a
			}
		}
		return root
	}
	// funcBoundaryBetween 报告 B 与 loop 之间的祖先链上是否存在函数字面量
	// （lambda / 嵌套 func）——存在即切断归属。
	funcBoundaryBetween := func(b, loop *compiler.Node) bool {
		for a := b.Parent; a != nil && a != loop; a = a.Parent {
			if a.Kind == compiler.NLambda || a.Kind == compiler.NFunc {
				return true
			}
		}
		return false
	}
	isAncestor := func(anc, n *compiler.Node) bool {
		for a := n; a != nil; a = a.Parent {
			if a == anc {
				return true
			}
		}
		return false
	}

	type owner struct {
		leaf cfLeaf
		loop *compiler.Node
	}
	byFor := map[int][]NodeID{} // for 关键字偏移 → 该循环的控制流符号 NodeID
	regSpan := func(off, end int) NodeID {
		id := nodeIDAt(off)
		s.controlFlowSpans[id] = Range{Start: qLineCol(s.src, off), End: qLineCol(s.src, end)}
		return id
	}
	// for 关键字自身先入组。
	for _, f := range forLeaves {
		byFor[f.off] = append(byFor[f.off], regSpan(f.off, f.end))
	}
	// break/continue 归属：候选 = loopNode 为 B 祖先且无函数边界切断的 for，
	// 取偏移最大（最内层）者。
	for _, b := range branchLeaves {
		var best *cfLeaf
		for i := range forLeaves {
			f := &forLeaves[i]
			if f.off >= b.off {
				continue // 循环必须在 break 之前出现
			}
			loop := loopNodeOf(*f)
			if !isAncestor(loop, b.node) {
				continue // B 不在该循环子树内（如已退出内层循环）
			}
			if funcBoundaryBetween(b.node, loop) {
				continue // 函数字面量切断
			}
			if best == nil || f.off > best.off {
				best = f
			}
		}
		if best == nil {
			continue // 孤立 break/continue：不归属任何循环，不高亮
		}
		byFor[best.off] = append(byFor[best.off], regSpan(b.off, b.end))
	}
	for _, ids := range byFor {
		sort.SliceStable(ids, func(i, j int) bool { return ids[i] < ids[j] })
		for _, id := range ids {
			s.ControlFlowLinks[id] = ids
		}
	}
}

// qLineCol 把字节偏移转成 0 基 (line, byteCol)（无 Query 时的纯函数）。
func qLineCol(src string, off int) Loc {
	if off < 0 {
		off = 0
	}
	if off > len(src) {
		off = len(src)
	}
	line := 0
	last := 0
	for i := 0; i < off; i++ {
		if src[i] == '\n' {
			line++
			last = i + 1
		}
	}
	return Loc{Line: line, Col: off - last}
}

// ControlFlowRange 返回光标处控制流符号所在循环的全部控制流符号区间；非控制流符号返回 nil。
func (q *Query) ControlFlowRange(line, byteCol int) []Range {
	off := q.byteOffset(line, byteCol)
	if off < 0 || q.Sema == nil {
		return nil
	}
	// 找光标落在哪个控制流关键字区间 [start,end) 内。
	var hitID NodeID
	found := false
	for id, r := range q.Sema.controlFlowSpans {
		so := q.locOffset(r.Start)
		eo := q.locOffset(r.End)
		if off >= so && off < eo {
			hitID = id
			found = true
			break
		}
	}
	if !found {
		return nil
	}
	ids := q.Sema.ControlFlowLinks[hitID]
	if len(ids) == 0 {
		return nil
	}
	out := make([]Range, 0, len(ids))
	for _, id := range ids {
		if r, ok := q.Sema.controlFlowSpans[id]; ok {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Start.Line != out[j].Start.Line {
			return out[i].Start.Line < out[j].Start.Line
		}
		return out[i].Start.Col < out[j].Start.Col
	})
	return out
}

// Resolve 返回引用节点解析到的声明 NodeID；非引用或未解析返回 NullNodeID。
func (s *Semantics) Resolve(id NodeID) NodeID {
	if s == nil {
		return NullNodeID
	}
	if d, ok := s.RefToDef[id]; ok {
		return d
	}
	return NullNodeID
}

// References 返回声明节点的所有引用 NodeID（按源码顺序）。
func (s *Semantics) References(id NodeID) []NodeID {
	if s == nil {
		return nil
	}
	refs := s.DefToRefs[id]
	out := make([]NodeID, len(refs))
	copy(out, refs)
	return out
}

// Hover 返回节点的类型文本（来自 syntax.Bindings 的推断类型）。
func (s *Semantics) Hover(id NodeID) string {
	if s == nil {
		return ""
	}
	for i := range s.Symbols {
		if s.Symbols[i].NodeID == id {
			return s.Symbols[i].TypeText
		}
	}
	return ""
}

// SymbolAt 返回指定节点的语义符号（声明或引用），不存在返回 nil。
func (s *Semantics) SymbolAt(id NodeID) *Symbol {
	if s == nil {
		return nil
	}
	for i := range s.Symbols {
		if s.Symbols[i].NodeID == id {
			return &s.Symbols[i]
		}
	}
	return nil
}
