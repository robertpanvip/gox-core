package gxcore

import (
	"sort"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// 本文件实现 gxcore 语义层：用 gox-core 已有的词法作用域引擎 compiler.Bind/ResolveAt
// 物化精确引用边（ref→def / def→refs），全部以 AST 的 NodeID 为身份。
//
// 为什么不用 goxlsp.Session 的 SymbolMap：那是按名字的近似（SymbolMap.At 只按 name
// 取首个），无法处理遮蔽/作用域；compiler.Bindings.ResolveAt 是编译器同款词法作用域
// 引擎（沿作用域链从内到外），才是 PSI 语义该有的 ground truth。
//
// 边界：语义查询 by NodeID，不做任何按名全局扫描（用户明确否定过"按名字解析"）。

// Symbol 是一个语义符号（声明或引用），锚定到 AST NodeID。
type Symbol struct {
	NodeID        NodeID
	Name          string
	Kind          SymbolKind
	Role          SymbolRole
	StartUTF16    int
	EndUTF16      int
	ResolvedTo    NodeID // 仅引用有效：目标声明的 NodeID；未解析为 NullNodeID
	TypeText      string // 类型文本（尽力推断）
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
	ast       *AST
	Symbols   []Symbol
	RefToDef  map[NodeID]NodeID
	DefToRefs map[NodeID][]NodeID
	// ControlFlowLinks 把同一循环的控制流符号（for 关键字 + 其 body 内的
	// break/continue）互相链接，供 documentHighlight 成对高亮（对标 gopls
	// highlight.txt）。嵌套循环按 parent 链最近的 NForStmt 归组，不串层。
	ControlFlowLinks map[NodeID][]NodeID
	bindings  *compiler.Bindings
	analysis  *compiler.Analysis
}

// Analyze 在 AST 之上构建语义：复用 compiler.Bind 作用域引擎 + compiler.Analysis 类型信息。
func Analyze(ast *AST) *Semantics {
	if ast == nil {
		return nil
	}
	toks := compiler.New(ast.Src).AllTokens()
	bindings := compiler.Bind(toks)
	analysis := compiler.Analyze(toks)

	s := &Semantics{
		ast:       ast,
		RefToDef:  map[NodeID]NodeID{},
		DefToRefs: map[NodeID][]NodeID{},
		bindings:  bindings,
		analysis:  analysis,
	}

	// 声明索引：byte offset → 声明节点 ID。
	// compiler.Binding.DeclPos.Offset 落在标识符上，AST 里该偏移通常是 NIdentExpr
	// 锚点；沿 parent 上溯到最近的 IsDeclaration 节点（FUNCTION_DECL/PARAMETER/...），
	// 作为"声明"的稳定身份——精确边的目标必须是声明节点，不是标识符锚点。
	declByOffset := map[int]NodeID{}
	for _, bd := range bindings.AllBindings() {
		off := bd.DeclPos.Offset
		anchor := ast.NodeAtOffset(off)
		if anchor == nil || !anchor.Named {
			continue
		}
		declNode := anchor
		for declNode.Parent >= 0 && !declNode.IsDeclaration {
			declNode = &ast.Nodes[declNode.Parent]
		}
		if !declNode.IsDeclaration {
			continue
		}
		role := roleOfBinding(bd.Kind)
		s.Symbols = append(s.Symbols, Symbol{
			NodeID: declNode.ID, Name: bd.Name, Kind: SymDeclaration, Role: role,
			StartUTF16: anchor.StartUTF16, EndUTF16: anchor.EndUTF16, TypeText: bd.Type,
		})
		declByOffset[off] = declNode.ID
	}
	// 稳定输出顺序（按 StartUTF16），避免 map/扫描顺序导致的非确定性。
	sort.SliceStable(s.Symbols, func(i, j int) bool {
		return s.Symbols[i].StartUTF16 < s.Symbols[j].StartUTF16
	})

	// 引用绑定：遍历 AST 的引用型节点（非声明的 Named 节点 + NIdentExpr），
	// 用 ResolveAt(name, pos) 解析到声明，物化精确边。
	// 按 offset 去重：同一个源码标识符可能被建为多个锚点节点（如 call 名同时有
	// NIdentExpr 与外层 Named 节点），语义上只算一次引用。
	seenRef := map[int]bool{}
	for i := range ast.Nodes {
		n := &ast.Nodes[i]
		if n.Name == "" || n.IsDeclaration {
			continue
		}
		// 只绑定"真正是标识符引用"的节点：NIdentExpr 或 Named 复合节点。
		if n.Kind != NIdentExpr && !n.Named {
			continue
		}
		if seenRef[n.Start] {
			continue
		}
		seenRef[n.Start] = true
		// 声明位置的标识符不算引用（函数名/参数名自身）。
		if _, isDeclPos := declByOffset[n.Start]; isDeclPos {
			continue
		}
		bd := bindings.ResolveAt(n.Name, compiler.Pos{Offset: n.Start})
		if bd == nil {
			// 词法作用域解析 miss：字段访问 `recv.Field` 的 Field 不在任何词法作用域里
			// （struct 字段住在接收者类型的作用域，不在源码作用域链上）。走 selector
			// 解析：从 `.` 左侧接收者推断类型，再在该类型的字段表里查 Field。
			// 这补齐 p.Name / Person{Name:...} 这类字段引用，让 hover/跳转按精确边命中
			// FIELD_DECL（不按名字全局扫描——类型来自 receiver 的 binding）。
			bd = resolveFieldBinding(ast, bindings, n)
		}
		role := roleOfExpr(n.Kind)
		sym := Symbol{
			NodeID: n.ID, Name: n.Name, Kind: SymReference, Role: role,
			StartUTF16: n.StartUTF16, EndUTF16: n.EndUTF16,
		}
		if bd == nil {
			// 未解析：仍记录 REF 符号（ResolvedTo=Null），但不建精确边——
			// 与 Kotlin resolve()==null 一致，framework 消费方据此显示无跳转。
			s.Symbols = append(s.Symbols, sym)
			continue
		}
		defID, ok := declByOffset[bd.DeclPos.Offset]
		if !ok || defID == n.ID {
			continue
		}
		sym.ResolvedTo = defID
		sym.TypeText = bd.Type
		s.Symbols = append(s.Symbols, sym)
		s.RefToDef[n.ID] = defID
		s.DefToRefs[defID] = append(s.DefToRefs[defID], n.ID)
	}

	sort.SliceStable(s.Symbols, func(i, j int) bool {
		return s.Symbols[i].StartUTF16 < s.Symbols[j].StartUTF16
	})
	s.buildControlFlowLinks()
	return s
}

// buildControlFlowLinks 物化控制流符号关联：沿 parent 链把每个 for/break/continue
// 锚点归到最近的 NForStmt，同组内互相链接。这样光标落在任一控制流符号上，都能
// 高亮该循环的所有控制流符号（对标 gopls highlight.txt 的 highlightall 语义）。
func (s *Semantics) buildControlFlowLinks() {
	s.ControlFlowLinks = map[NodeID][]NodeID{}
	byFor := map[NodeID][]NodeID{}
	ast := s.ast
	for i := range ast.Nodes {
		n := &ast.Nodes[i]
		if n.Kind != NIdentExpr || (n.Name != "for" && n.Name != "break" && n.Name != "continue") {
			continue
		}
		// 沿 parent 链找最近的 NForStmt（for 锚点自身 parent 即为 for）。
		cur := n
		loop := NodeID(0)
		if cur.Parent >= 0 && ast.Nodes[cur.Parent].Kind == NForStmt {
			loop = ast.Nodes[cur.Parent].ID
		} else {
			for p := n.Parent; p >= 0; p = ast.Nodes[p].Parent {
				if ast.Nodes[p].Kind == NForStmt {
					loop = ast.Nodes[p].ID
					break
				}
			}
		}
		if loop == 0 {
			continue
		}
		byFor[loop] = append(byFor[loop], n.ID)
	}
	for _, ids := range byFor {
		// 按源码顺序稳定化。
		sort.SliceStable(ids, func(i, j int) bool {
			a := ast.NodeByID(ids[i])
			b := ast.NodeByID(ids[j])
			if a == nil || b == nil {
				return false
			}
			return a.Start < b.Start
		})
		for _, id := range ids {
			s.ControlFlowLinks[id] = ids
		}
	}
}

// ControlFlowRange 返回光标处控制流符号所在循环的全部控制流符号区间；非控制流符号返回 nil。
func (q *Query) ControlFlowRange(line, byteCol int) []Range {
	off := q.byteOffset(line, byteCol)
	n := q.nodeAt(off)
	if n == nil || q.Sema == nil {
		return nil
	}
	ids := q.Sema.ControlFlowLinks[n.ID]
	if len(ids) == 0 {
		return nil
	}
	out := make([]Range, 0, len(ids))
	for _, id := range ids {
		cn := q.AST.NodeByID(id)
		if cn == nil {
			continue
		}
		start, end := q.nodeSpan(cn)
		out = append(out, Range{Start: q.lineCol(start), End: q.lineCol(end)})
	}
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

// Hover 返回节点的类型文本（来自 compiler.Bindings 的推断类型）。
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

// roleOfBinding 把 compiler.BindingKind 映射到 framework 语义 role。
func roleOfBinding(k compiler.BindingKind) SymbolRole {
	switch k {
	case compiler.BkFunc:
		return RoleFunction
	case compiler.BkParam:
		return RoleParameter
	case compiler.BkType:
		return RoleType
	case compiler.BkEnumMember:
		return RoleEnum
	default:
		return RoleVariable
	}
}

func roleOfExpr(k NodeKind) SymbolRole {
	switch k {
	case NFunctionDecl, NMethodDecl:
		return RoleFunction
	default:
		return RoleVariable
	}
}

// resolveFieldBinding 解析两种字段引用到其 struct 字段声明：
//
//  1. selector 形态 `recv.Field`（p.Name / p.Age）：从 `.` 左侧 receiver 的推断类型
//     查字段——compiler.Bindings.SelAt 从 receiver binding 的类型定位 struct 作用域，
//     不按名字全局扫描。
//  2. 对象字面量键形态 `Type{Field: ...}`（Person{Name: ...}）：键与类型名是同一
//     字面量容器下的兄弟锚点，取该类型名经 Bindings.FieldOf 查字段作用域。
//
// 背景：compiler.Bindings.ResolveAt 只查源码词法作用域链；struct 字段住在「类型
// 作用域」里、不在词法链上，故 Field 在引用绑定循环里 ResolveAt 会 miss。这里补的
// 精确边让 hover/跳转命中 FIELD_DECL。类型名/receiver 都来自 AST 局部锚点，非全局按名扫描。
func resolveFieldBinding(ast *AST, b *compiler.Bindings, n *Node) *compiler.Binding {
	src := ast.Src

	// 形态 1：字段名左侧（跳过空白）是 '.'。
	j := n.Start - 1
	for j >= 0 && (src[j] == ' ' || src[j] == '\t') {
		j--
	}
	if j >= 0 && src[j] == '.' {
		// '.' 左侧 receiver 标识符首字节。
		e := j - 1
		for e >= 0 && (src[e] == ' ' || src[e] == '\t') {
			e--
		}
		s := e
		for s >= 0 && isIdentByte(src[s]) {
			s--
		}
		s++ // 跳回 receiver 首字节
		if s <= e {
			return b.SelAt(n.Name, compiler.Pos{Offset: s}, compiler.Pos{Offset: n.Start})
		}
		return nil
	}

	// 形态 2：对象字面量键 `Type{Field: ...}`——同父容器下找类型名锚点。
	// 字面量键节点的 parent 是承载 `Type{...}` 的复合节点；其兄弟 NIdentExpr 中，
	// 能解析为 BkType 且名字被 structScopes 收录的那个即类型名。
	if n.Parent < 0 || n.Parent >= len(ast.Nodes) {
		return nil
	}
	parent := &ast.Nodes[n.Parent]
	for _, ci := range parent.Children {
		if ci < 0 || ci >= len(ast.Nodes) {
			continue
		}
		c := &ast.Nodes[ci]
		if c == n || c.Kind != NIdentExpr || c.Name == "" || c.Start >= n.Start {
			continue // 跳过自身；类型名锚点在键之前
		}
		bd := b.ResolveAt(c.Name, compiler.Pos{Offset: c.Start})
		if bd != nil && bd.Kind == compiler.BkType {
			if f := b.FieldOf(c.Name, n.Name); f != nil {
				return f
			}
		}
	}
	return nil
}
