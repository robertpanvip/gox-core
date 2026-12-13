package gxcore

// semantics_test.go —— 语义符号表的「行为」验证（遮蔽/解析/确定性/边目标）。
// 定位改用 frontast 标识符叶（NodeID = 字节偏移 +1），不再依赖自建 AST 结构。

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/frontast"
)

// refsOfName 收集语义符号里所有名为 name 的引用。
func refsOfName(s *Semantics, name string) []*Symbol {
	var out []*Symbol
	for i := range s.Symbols {
		if s.Symbols[i].Kind == SymReference && s.Symbols[i].Name == name {
			out = append(out, &s.Symbols[i])
		}
	}
	return out
}

// declIDOf 从 frontast 树里找名为 name 的声明锚点叶，返回其 NodeID。
// 声明锚点叶 = Bind.Decl 子树里第一个标识符叶且等于自身。
func declIDOf(q *Query, name string) NodeID {
	id := NullNodeID
	frontWalk(q.root, func(n *frontast.Node) bool {
		if id != NullNodeID || n == nil {
			return true
		}
		if n.Kind == frontast.NIdent && n.Name == name && n.Bind != nil {
			if frontDeclLeaf(n.Bind) == n {
				id = nodeIDAt(n.Tok.Pos.Offset)
				return false
			}
		}
		return true
	})
	return id
}

func TestSemanticsResolveFuncCalls(t *testing.T) {
	src := `package main

pub func Greet(name string) string {
    return name
}

func main() {
    let x = Greet("hi")
    Greet(x)
}
`
	q := NewQuery(src)
	s := q.Sema
	def := declIDOf(q, "Greet")
	if def == NullNodeID {
		t.Fatal("no Greet declaration anchor")
	}
	defSym := s.SymbolAt(def)
	if defSym == nil || defSym.Kind != SymDeclaration || defSym.Role != RoleFunction {
		t.Fatalf("Greet decl symbol = %+v", defSym)
	}
	refs := refsOfName(s, "Greet")
	if len(refs) != 2 {
		t.Fatalf("Greet refs = %d, want 2 (symbols: %+v)", len(refs), s.Symbols)
	}
	for _, r := range refs {
		if got := s.Resolve(r.NodeID); got != def {
			t.Errorf("Greet ref at %d resolved to %d, want %d", r.StartUTF16, got, def)
		}
	}
	if backRefs := s.References(def); len(backRefs) != 2 {
		t.Fatalf("References(Greet) = %d, want 2", len(backRefs))
	}
}

func TestSemanticsResolveParameterShadowing(t *testing.T) {
	src := `pub func Greet(name string) string {
    let msg = name
    return msg
}
`
	q := NewQuery(src)
	s := q.Sema
	paramDef := declIDOf(q, "name")
	if paramDef == NullNodeID {
		t.Fatal("no name parameter anchor")
	}
	nameRefs := refsOfName(s, "name")
	if len(nameRefs) != 1 {
		t.Fatalf("name refs = %d, want 1 (symbols: %+v)", len(nameRefs), s.Symbols)
	}
	if got := s.Resolve(nameRefs[0].NodeID); got != paramDef {
		t.Errorf("name ref resolved to %d, want param %d", got, paramDef)
	}
}

func TestSemanticsUnresolvedNoEdge(t *testing.T) {
	src := `func main() {
    unknownFunc()
}
`
	s := NewQuery(src).Sema
	refs := refsOfName(s, "unknownFunc")
	if len(refs) != 1 {
		t.Fatalf("unknownFunc refs = %d, want 1", len(refs))
	}
	if got := s.Resolve(refs[0].NodeID); got != NullNodeID {
		t.Errorf("unresolved ref should have NullNodeID, got %d", got)
	}
}

func TestSemanticsByIDQueries(t *testing.T) {
	src := `func A() {}
func B() { A() }
`
	q := NewQuery(src)
	s := q.Sema
	def := declIDOf(q, "A")
	// A 在调用处的引用叶（非声明锚点）。
	ref := NullNodeID
	frontWalk(q.root, func(n *frontast.Node) bool {
		if ref != NullNodeID || n == nil {
			return true
		}
		if n.Kind == frontast.NIdent && n.Name == "A" && n.Bind != nil && frontDeclLeaf(n.Bind) != n {
			ref = nodeIDAt(n.Tok.Pos.Offset)
			return false
		}
		return true
	})
	if def == NullNodeID || ref == NullNodeID {
		t.Fatalf("missing anchors: def=%d ref=%d", def, ref)
	}
	if got := s.Resolve(ref); got != def {
		t.Fatalf("Resolve(%d) = %d, want %d", ref, got, def)
	}
	if len(s.References(def)) != 1 {
		t.Fatalf("References(%d) should be 1", def)
	}
	_ = s.Hover(def)
	if sym := s.SymbolAt(ref); sym == nil || sym.Kind != SymReference {
		t.Fatalf("SymbolAt(ref) = %+v", sym)
	}
}

func TestSemanticsDeterministic(t *testing.T) {
	src := `func A() {}
func B() { A() }
`
	s1 := NewQuery(src).Sema
	s2 := NewQuery(src).Sema
	if len(s1.Symbols) != len(s2.Symbols) {
		t.Fatalf("symbolcount drift: %d vs %d", len(s1.Symbols), len(s2.Symbols))
	}
	for i := range s1.Symbols {
		if s1.Symbols[i].NodeID != s2.Symbols[i].NodeID ||
			s1.Symbols[i].ResolvedTo != s2.Symbols[i].ResolvedTo {
			t.Fatalf("symbol[%d] drift", i)
		}
	}
}

func TestSemanticsEdgeTargetIsDecl(t *testing.T) {
	// 所有 ref→def 边的目标必须是声明锚点叶（frontast 标识符叶）。
	src := `pub func Greet(name string) string { return name }
func main() { Greet("x") }
`
	q := NewQuery(src)
	s := q.Sema
	declAnchors := map[NodeID]bool{}
	frontWalk(q.root, func(n *frontast.Node) bool {
		if n.Kind == frontast.NIdent && n.Name != "" && n.Bind != nil && frontDeclLeaf(n.Bind) == n {
			declAnchors[nodeIDAt(n.Tok.Pos.Offset)] = true
		}
		return true
	})
	for refID, defID := range s.RefToDef {
		if !declAnchors[defID] {
			t.Errorf("edge target %d is not a declaration anchor (ref %d)", defID, refID)
		}
	}
}
