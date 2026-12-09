package gxcore

import "testing"

// TestQueryDefinition 位置查询：光标落在函数调用标识符内，应精确跳到声明名字锚点。
func TestQueryDefinition(t *testing.T) {
	src := `package main

pub func Greet(name string) string { return name }

func main() {
    let x = Greet("hi")
}
`
	q := NewQuery(src)
	// 第 5 行 "    let x = Greet(\"hi\")"，Greet 起于字节列 12。
	d := q.Definition(5, 14)
	if d == nil {
		t.Fatal("Definition(5,14) returned nil")
	}
	if d.Name != "Greet" {
		t.Fatalf("Definition name = %q, want Greet", d.Name)
	}
	if d.Loc.Line != 2 {
		t.Fatalf("Definition line = %d, want 2", d.Loc.Line)
	}
	// 声明锚点应落在 "Greet" 上（第 2 行 "pub func Greet..."，列 9）。
	if d.Loc.Col != 9 {
		t.Fatalf("Definition col = %d, want 9", d.Loc.Col)
	}
	if d.End.Col-d.Loc.Col != len("Greet") {
		t.Fatalf("Definition span = %d, want %d", d.End.Col-d.Loc.Col, len("Greet"))
	}
	if d.Role != RoleFunction {
		t.Fatalf("Definition role = %d, want RoleFunction", d.Role)
	}
}

// TestQueryHover 位置查询：悬停应给出声明侧类型文本，而非按名首个。
func TestQueryHover(t *testing.T) {
	src := `package main

pub func Greet(name string) string { return name }
func main() { Greet("hi") }
`
	q := NewQuery(src)
	h := q.Hover(3, 14) // 第 3 行 "func main() { Greet(\"hi\") }"，Greet 起于 14
	if h == nil {
		t.Fatal("Hover(3,14) returned nil")
	}
	if h.Name != "Greet" {
		t.Fatalf("Hover name = %q, want Greet", h.Name)
	}
	if h.Role != RoleFunction {
		t.Fatalf("Hover role = %d, want RoleFunction", h.Role)
	}
}

// TestQueryShadowingDefeatsNameFirst 遮蔽场景：正则符号表按名取首个会跳错，
// gxcore 词法作用域应跳到内层的局部声明。这是 P3 接入统一核心的核心价值。
func TestQueryShadowingDefeatsNameFirst(t *testing.T) {
	src := `package main

var x = 100
func outer() {
    x := 7
    y := x
    _ = y
}
`
	q := NewQuery(src)
	// 第 5 行 "    y := x"，右侧 x 在字节列 9；应解析到第 4 行的局部 x（:=），
	// 而非第 2 行的包级 var x（名字相同、在源码中更早出现）。
	d := q.Definition(5, 9)
	if d == nil {
		t.Fatal("Definition(5,9) returned nil")
	}
	if d.Loc.Line != 4 {
		t.Fatalf("shadowed x should resolve to line 4 (local :=), got line %d", d.Loc.Line)
	}
}

// TestQueryReferences 精确反向边：声明处的引用集合应只含真实引用。
func TestQueryReferences(t *testing.T) {
	src := `func A() {}
func B() { A(); A() }
`
	q := NewQuery(src)
	refs := q.References(0, 5) // 第 0 行 "func A() {}"，A 在列 5
	if len(refs) != 2 {
		t.Fatalf("References(A) = %d, want 2", len(refs))
	}
	for _, r := range refs {
		if r.Start.Line != 1 {
			t.Fatalf("ref line = %d, want 1", r.Start.Line)
		}
	}
}

// TestQueryOffIdentifier 光标不在标识符上应 miss（未解析/空白）。
func TestQueryOffIdentifier(t *testing.T) {
	src := `package main

func main() {}
`
	q := NewQuery(src)
	if d := q.Definition(0, 0); d != nil {
		t.Fatalf("Definition at package clause should miss, got %+v", d)
	}
	if d := q.Definition(99, 0); d != nil {
		t.Fatalf("Definition out of range should miss, got %+v", d)
	}
}
