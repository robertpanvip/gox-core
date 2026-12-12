package frontast

import "testing"

func TestTypeOfDeclarations(t *testing.T) {
	cases := []struct {
		src      string
		findKind NodeKind
		wantKind TypeKind
		wantText string
	}{
		{"package main\nvar x int = 1\n", NVar, TNamed, "int"},
		{"package main\nvar xs []int = nil\n", NVar, TSlice, "[]int"},
		{"package main\nvar p *int = nil\n", NVar, TPointer, "*int"},
		{"package main\nvar m map[string]int = nil\n", NVar, TMap, "map[string]int"},
		{"package main\nvar v int | string\n", NVar, TUnion, "int|string"},
		{"package main\ntype P struct { age int }\n", NVar, TNamed, ""}, // 仅为触发解析
	}
	for _, c := range cases {
		root := Parse(c.src)
		var got TypeInfo
		found := false
		walk(root, func(n *Node) bool {
			if !found && n.Kind == c.findKind && n.Name != "" {
				got = TypeOf(n)
				found = true
				return false
			}
			return true
		})
		if !found && c.wantText == "" {
			continue
		}
		if got.Kind != c.wantKind {
			t.Errorf("%q: TypeOf kind=%v want %v (info=%+v)", c.src, got.Kind, c.wantKind, got)
		}
		if c.wantText != "" && got.String() != c.wantText {
			t.Errorf("%q: TypeOf text=%q want %q", c.src, got.String(), c.wantText)
		}
	}
}

func TestTypeOfTextForms(t *testing.T) {
	cases := []struct {
		text string
		kind TypeKind
	}{
		{"int", TNamed},
		{"http.Client", TNamed},
		{"Signal[int]", TGeneric},
		{"*int", TPointer},
		{"[]string", TSlice},
		{"map[string]int", TMap},
		{"func(int) error", TFunc},
		{"struct { a int }", TStruct},
		{"interface { Read() error }", TInterface},
		{"int | string", TUnion},
		{"", TInferred},
	}
	for _, c := range cases {
		got := TypeOfText(c.text)
		if got.Kind != c.kind {
			t.Errorf("TypeOfText(%q) = %v, want %v", c.text, got.Kind, c.kind)
		}
	}
}

func TestTypeOfGenericSelector(t *testing.T) {
	root := Parse("package main\nvar b Signal[int] = nil\n")
	var got TypeInfo
	walk(root, func(n *Node) bool {
		if n.Kind == NVar && n.Name == "b" {
			got = TypeOf(n)
			return false
		}
		return true
	})
	if got.Kind != TGeneric || got.Name != "Signal" {
		t.Errorf("TypeOf(Signal[int]) = %+v, want generic Signal", got)
	}
	if len(got.Elem) != 1 || got.Elem[0].Name != "int" {
		t.Errorf("generic args = %+v, want [int]", got.Elem)
	}
}

func TestTypeOfUnionMembers(t *testing.T) {
	root := Parse("package main\nvar v int | string | bool\n")
	var got TypeInfo
	walk(root, func(n *Node) bool {
		if n.Kind == NVar && n.Name == "v" {
			got = TypeOf(n)
			return false
		}
		return true
	})
	if got.Kind != TUnion || len(got.Elem) != 3 {
		t.Errorf("TypeOf(union) = %+v, want union of 3", got)
	}
}

// 用户的四个契约例子：类型信息"长在树上"。
func TestTypeInfoSpecExamples(t *testing.T) {
	// var count = 0 → int（推断）
	root := Parse("package main\nvar count = 0\n")
	var ti TypeInfo
	walk(root, func(n *Node) bool {
		if n.Kind == NVar && n.Name == "count" {
			ti = TypeOf(n)
			return false
		}
		return true
	})
	if ti.Name != "int" || !ti.Inferred {
		t.Errorf("var count = 0 → %+v, want int inferred", ti)
	}

	// sig name string → Signal[string]
	root = Parse("package main\nsig name string\n")
	ti = TypeInfo{}
	walk(root, func(n *Node) bool {
		if n.Kind == NVar && n.IsSig && n.Name == "name" {
			ti = TypeOf(n)
			return false
		}
		return true
	})
	if ti.Kind != TGeneric || ti.Name != "Signal" || !ti.Signal {
		t.Errorf("sig name string → %+v, want Signal[string]", ti)
	}
	if len(ti.Elem) != 1 || ti.Elem[0].Name != "string" {
		t.Errorf("sig elem = %+v, want [string]", ti.Elem)
	}

	// sig count = 0 → Signal[int]（值推断 + 包装）
	root = Parse("package main\nsig count = 0\n")
	ti = TypeInfo{}
	walk(root, func(n *Node) bool {
		if n.Kind == NVar && n.IsSig && n.Name == "count" {
			ti = TypeOf(n)
			return false
		}
		return true
	})
	if ti.Kind != TGeneric || ti.Name != "Signal" || len(ti.Elem) != 1 || ti.Elem[0].Name != "int" {
		t.Errorf("sig count = 0 → %+v, want Signal[int]", ti)
	}
}

// TestTypeOfStructuralKinds 验证 AST 完备性补全的新类型节点都能被 TypeOf 正确投影
// （曾漏投影 NArrayType/NChanType/NFuncType，落到兜底返回 Unknown）。
func TestTypeOfStructuralKinds(t *testing.T) {
	cases := []struct {
		name, src string
		wantKind  TypeKind
		wantText  string
		wantElem  int
	}{
		{"数组 [3]int", "package p\nvar a [3]int\n", TArray, "[3]int", 1},
		{"切片 []int", "package p\nvar a []int\n", TSlice, "[]int", 1},
		{"chan int", "package p\nvar ch chan int\n", TChan, "chan int", 1},
		{"函数类型", "package p\nvar f func(int) string\n", TFunc, "func(int)string", 1},
		{"匿名 struct", "package p\nvar v struct{ A int }\n", TStruct, "", 0},
		{"匿名 interface", "package p\nvar v interface{ Foo() }\n", TInterface, "", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := Parse(c.src)
			var decl *Node
			walk(root, func(n *Node) bool {
				if n.Kind == NVar && decl == nil {
					decl = n
					return false
				}
				return true
			})
			ti := TypeOf(decl)
			if ti.Kind != c.wantKind {
				t.Errorf("Kind=%s want %s (%q)", ti.Kind, c.wantKind, c.wantText)
			}
			if c.wantText != "" && ti.String() != c.wantText {
				t.Errorf("Text=%q want %q", ti.String(), c.wantText)
			}
			if c.wantElem > 0 && len(ti.Elem) != c.wantElem {
				t.Errorf("Elem=%d want %d", len(ti.Elem), c.wantElem)
			}
			if ti.Kind == TUnknown || ti.Unknown {
				t.Errorf("不应为 Unknown: %+v", ti)
			}
		})
	}
}
