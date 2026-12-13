package gxcore

import (
	"sort"

	"github.com/robertpanvip/gox-core/pkg/frontast"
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

// Analyze 在源码之上构建语义表：语义权威来自 frontast 的 Node.Bind
// （Parse 时已按词法作用域解析，遮蔽/字段/方法/enum 均由 frontast 语义地基保证）。
func Analyze(src string) *Semantics {
	// 语义查询源走 frontast facade；符号表 NodeID 取标识符叶字节偏移 +1。
	bindings := newFrontBindingsWithSrc(src)

	s := &Semantics{
		src:       src,
		RefToDef:  map[NodeID]NodeID{},
		DefToRefs: map[NodeID][]NodeID{},
		bindings:  bindings,
	}

	// 语义权威来自 frontast：Parse 时每个标识符叶已按词法作用域挂好 Bind，
	// 声明名叶与引用叶共享同一 Binding（遮蔽天然处理）。这里直接物化为
	// Symbols/RefToDef/DefToRefs，NodeID 取标识符叶的字节偏移 +1，与 Query 一致。
	root := bindings.root
	// 声明锚点：对每个 Binding，取其声明名叶 → NodeID。
	declByBinding := map[*frontast.Binding]NodeID{}
	seenDecl := map[NodeID]bool{}
	var collectDecl func(*frontast.Node)
	collectDecl = func(n *frontast.Node) {
		if n == nil {
			return
		}
		if n.Kind == frontast.NIdent && n.Name != "" && n.Bind != nil {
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
	var collectRef func(*frontast.Node)
	collectRef = func(n *frontast.Node) {
		if n == nil {
			return
		}
		if n.Kind == frontast.NIdent && n.Name != "" && !isFrontDeclModifier(n) {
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
	s.buildControlFlowLinks()
	return s
}

// isFrontDeclModifier 判断标识符叶是否是声明修饰符/关键字（非引用）。
func isFrontDeclModifier(n *frontast.Node) bool {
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
func frontDeclLeaf(b *frontast.Binding) *frontast.Node {
	if b == nil || b.Decl == nil {
		return nil
	}
	var found *frontast.Node
	var walk func(*frontast.Node)
	walk = func(n *frontast.Node) {
		if n == nil || found != nil {
			return
		}
		if n.Kind == frontast.NIdent && n.Name == b.Name {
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
// 最近的 NFor，同组内互相链接（对标 gopls highlight.txt 的 highlightall 语义）。
func (s *Semantics) buildControlFlowLinks() {
	s.ControlFlowLinks = map[NodeID][]NodeID{}
	s.controlFlowSpans = map[NodeID]Range{}
	if s.src == "" {
		return
	}
	root := frontast.Parse(s.src)
	// frontast 对嵌套 for 可能只建一个 NFor 节点（内层 for 关键字作为子树叶存在），
	// 故不依赖 NFor 父链，而是收集所有 for/break/continue 关键字叶，按源码顺序用
	// "最近的前置 for" 归属每个 break/continue——这与词法嵌套一致。
	type cfSym struct {
		off, end int
		kind     string // for / break / continue
	}
	var syms []cfSym
	frontWalk(root, func(n *frontast.Node) bool {
		if n == nil {
			return true
		}
		if n.Kind == frontast.NKeyword || n.Kind == frontast.NIdent {
			t := n.Text()
			if t == "for" || t == "break" || t == "continue" {
				syms = append(syms, cfSym{off: n.Tok.Pos.Offset, end: n.Tok.Pos.Offset + len(t), kind: t})
			}
		}
		return true
	})
	sort.SliceStable(syms, func(i, j int) bool { return syms[i].off < syms[j].off })
	byFor := map[int][]NodeID{} // for 关键字偏移 → 该循环的控制流符号 NodeID
	lastFor := -1
	for _, cf := range syms {
		if cf.kind == "for" {
			lastFor = cf.off
			if _, ok := byFor[lastFor]; !ok {
				byFor[lastFor] = []NodeID{}
			}
		}
		if lastFor < 0 {
			continue
		}
		id := nodeIDAt(cf.off)
		byFor[lastFor] = append(byFor[lastFor], id)
		s.controlFlowSpans[id] = Range{Start: qLineCol(s.src, cf.off), End: qLineCol(s.src, cf.end)}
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
