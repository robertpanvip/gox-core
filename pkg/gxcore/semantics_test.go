package gxcore

import (
	"testing"
)

// namedNodeAt 找指定 name+kind 且起始偏移匹配的节点。
func namedNodeAt(a *AST, name string, kind NodeKind) *Node {
	for i := range a.Nodes {
		n := &a.Nodes[i]
		if n.Name == name && (kind == 0 || n.Kind == kind) {
			return n
		}
	}
	return nil
}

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
	a := Parse(src)
	s := Analyze(a)
	if s == nil {
		t.Fatal("Analyze returned nil")
	}

	// 声明：Greet 函数
	def := namedNodeAt(a, "Greet", NFunctionDecl)
	if def == nil {
		t.Fatal("no Greet function node")
	}
	defSym := s.SymbolAt(def.ID)
	if defSym == nil || defSym.Kind != SymDeclaration || defSym.Role != RoleFunction {
		t.Fatalf("Greet decl symbol = %+v", defSym)
	}

	// 两处调用解析到同一声明
	refs := refsOfName(s, "Greet")
	if len(refs) != 2 {
		t.Fatalf("Greet refs = %d, want 2 (symbols: %+v)", len(refs), s.Symbols)
	}
	for _, r := range refs {
		if got := s.Resolve(r.NodeID); got != def.ID {
			t.Errorf("Greet ref at %d resolved to %d, want %d", r.StartUTF16, got, def.ID)
		}
	}

	// 反向查引用
	backRefs := s.References(def.ID)
	if len(backRefs) != 2 {
		t.Fatalf("References(Greet) = %d, want 2", len(backRefs))
	}
}

func TestSemanticsResolveParameterShadowing(t *testing.T) {
	src := `pub func Greet(name string) string {
    let msg = name
    return msg
}
`
	a := Parse(src)
	s := Analyze(a)

	paramDef := namedNodeAt(a, "name", NParameter)
	if paramDef == nil {
		t.Fatal("no name parameter node")
	}
	// 右值里的 name 引用应解析到参数（词法作用域，非按名全局）
	nameRefs := refsOfName(s, "name")
	if len(nameRefs) != 1 {
		t.Fatalf("name refs = %d, want 1 (symbols: %+v)", len(nameRefs), s.Symbols)
	}
	if got := s.Resolve(nameRefs[0].NodeID); got != paramDef.ID {
		t.Errorf("name ref resolved to %d, want param %d", got, paramDef.ID)
	}
}

func TestSemanticsUnresolvedNoEdge(t *testing.T) {
	src := `func main() {
    unknownFunc()
}
`
	a := Parse(src)
	s := Analyze(a)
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
	a := Parse(src)
	s := Analyze(a)
	def := namedNodeAt(a, "A", NFunctionDecl)
	// A 在声明处与调用处各有一个 NIdentExpr；取偏移较大者（调用处）。
	var ref *Node
	for i := range a.Nodes {
		n := &a.Nodes[i]
		if n.Name == "A" && n.Kind == NIdentExpr && (ref == nil || n.Start > ref.Start) {
			ref = n
		}
	}
	if def == nil || ref == nil {
		t.Fatalf("missing nodes: def=%v ref=%v", def, ref)
	}
	// 全部查询都 by NodeID，不暴露 token 下标/名字查找。
	got := s.Resolve(ref.ID)
	if got != def.ID {
		t.Fatalf("Resolve(%d) = %d, want %d", ref.ID, got, def.ID)
	}
	if len(s.References(def.ID)) != 1 {
		t.Fatalf("References(%d) should be 1", def.ID)
	}
	// Hover 返回类型文本（by id）
	_ = s.Hover(def.ID)
	if sym := s.SymbolAt(ref.ID); sym == nil || sym.Kind != SymReference {
		t.Fatalf("SymbolAt(ref) = %+v", sym)
	}
}

func TestSemanticsDeterministic(t *testing.T) {
	src := `func A() {}
func B() { A() }
`
	s1, s2 := Analyze(Parse(src)), Analyze(Parse(src))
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
	// 所有 ref→def 边的目标必须是声明节点（IsDeclaration=true）。
	src := `pub func Greet(name string) string { return name }
func main() { Greet("x") }
`
	a := Parse(src)
	s := Analyze(a)
	for refID, defID := range s.RefToDef {
		ref := a.NodeByID(refID)
		def := a.NodeByID(defID)
		if ref == nil || def == nil {
			t.Fatalf("edge %d→%d has missing node", refID, defID)
		}
		if !def.IsDeclaration {
			t.Errorf("edge target %d (%s) is not a declaration", defID, def.Kind)
		}
	}
}
