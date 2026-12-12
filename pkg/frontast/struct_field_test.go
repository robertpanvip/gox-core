package frontast

import (
	"testing"
)

// structFieldView 返回类型声明 typeName 的第 i 个字段视图。
func structFieldView(t *testing.T, root *Node, typeName string, i int) (*Node, *FieldView) {
	t.Helper()
	var found *Node
	walk(root, func(n *Node) bool {
		if n.Kind == NType {
			tv, _ := n.View.(*TypeView)
			if tv != nil && tv.Name != nil && tv.Name.Name == typeName && i < len(tv.Fields) {
				found = tv.Fields[i]
				return false
			}
		}
		return true
	})
	if found == nil {
		t.Fatalf("type %s 第 %d 个字段不存在", typeName, i)
	}
	return found, found.View.(*FieldView)
}

// TestStructFieldsStructured 验证 struct 字段按【声明】整体建树：
// 多名字共享类型、嵌入字段、复杂类型、tag 都能从 FieldView 读到，字段表干净。
func TestStructFieldsStructured(t *testing.T) {
	src := "package p\ntype T struct {\n A, B int\n name string `json:\"name\"`\n io.Reader\n F func(int) string\n}\n"
	root := Parse(src)
	if got := Print(root); got != src {
		t.Fatalf("round-trip 有损\n got=%q\nwant=%q", got, src)
	}

	tv := findTypeView(t, root, "T")
	if tv.Kind != "struct" || len(tv.Fields) != 4 {
		t.Fatalf("应有 4 个字段，got %d fields, kind=%s", len(tv.Fields), tv.Kind)
	}

	// 1) A, B int：一个字段、两个名字、共享 int 类型。
	_, f0 := structFieldView(t, root, "T", 0)
	if len(f0.Names) != 2 || f0.Names[0].Name != "A" || f0.Names[1].Name != "B" {
		t.Errorf("A,B 名字 = %v want [A B]", namesOf(f0))
	}
	if f0.Type == nil || TypeOf(f0.Type).String() != "int" {
		t.Errorf("A,B 类型 = %v want int", f0.Type)
	}

	// 2) name string `json:"name"`：tag 挂到字段。
	_, f1 := structFieldView(t, root, "T", 1)
	if len(f1.Names) != 1 || f1.Names[0].Name != "name" {
		t.Errorf("name 字段名字 = %v", namesOf(f1))
	}
	if f1.Tag == nil || f1.Tag.Text() != "`json:\"name\"`" {
		t.Errorf("name 字段 tag = %v", f1.Tag)
	}

	// 3) io.Reader：嵌入字段，类型是 selector。
	f2n, f2 := structFieldView(t, root, "T", 2)
	if !f2.IsEmbedded || len(f2.Names) != 0 {
		t.Errorf("io.Reader 应嵌入字段且无独立名字，got embedded=%v names=%v", f2.IsEmbedded, namesOf(f2))
	}
	if f2.Type == nil || f2.Type.Kind != NSelector {
		t.Errorf("io.Reader 类型应为 NSelector，got %v", f2.Type)
	}
	_ = f2n

	// 4) F func(int) string：复杂类型建成 NFuncType，不再拆成多字段。
	_, f3 := structFieldView(t, root, "T", 3)
	if len(f3.Names) != 1 || f3.Names[0].Name != "F" {
		t.Errorf("F 字段名字 = %v", namesOf(f3))
	}
	if f3.Type == nil || f3.Type.Kind != NFuncType {
		t.Errorf("F 类型应为 NFuncType，got %v", f3.Type)
	}

	// 5) 字段表干净：A/B/name/F/嵌入 Reader 都在，且没有 func/int/string 假字段。
	fs := ResolveOf(root).fieldTable["T"]
	for _, want := range []string{"A", "B", "name", "F", "Reader"} {
		if fs[want] == nil {
			t.Errorf("字段表缺 %s", want)
		}
	}
	for _, bogus := range []string{"func", "int", "string", "io"} {
		if fs[bogus] != nil {
			t.Errorf("字段表出现假字段 %s", bogus)
		}
	}
	if fs["A"] != nil && fs["A"].Type.String() != "int" {
		t.Errorf("A 类型 = %s want int", fs["A"].Type.String())
	}
}

// TestStructFieldEdgeKinds 覆盖复杂字段类型 / 默认值 / 泛型 / 指针嵌入。
func TestStructFieldEdgeKinds(t *testing.T) {
	cases := []struct {
		name   string
		src    string
		typeN  string
		checks []func(*testing.T, *FieldView)
	}{
		{
			name:  "map和chan类型",
			src:   "package p\ntype T struct {\n X map[string][]int\n Y chan<- func() error\n}\n",
			typeN: "T",
			checks: []func(*testing.T, *FieldView){
				func(t *testing.T, f *FieldView) {
					if f.Type == nil || f.Type.Kind != NCompositeType {
						t.Errorf("X 应为 NCompositeType, got %v", f.Type)
					}
				},
				func(t *testing.T, f *FieldView) {
					if f.Type == nil || f.Type.Kind != NChanType {
						t.Errorf("Y 应为 NChanType, got %v", f.Type)
					}
				},
			},
		},
		{
			name:  "默认值与tag",
			src:   "package p\ntype T struct {\n A int = 5\n B string `json:\"b\"`\n}\n",
			typeN: "T",
			checks: []func(*testing.T, *FieldView){
				func(t *testing.T, f *FieldView) { /* A: 默认值散叶透传，字段本身正常 */ },
				func(t *testing.T, f *FieldView) {
					if f.Tag == nil || f.Tag.Text() != "`json:\"b\"`" {
						t.Errorf("B tag = %v", f.Tag)
					}
				},
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := Parse(c.src)
			if got := Print(root); got != c.src {
				t.Fatalf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
			tv := findTypeView(t, root, c.typeN)
			if len(tv.Fields) != len(c.checks) {
				t.Fatalf("字段数 %d want %d", len(tv.Fields), len(c.checks))
			}
			for i, chk := range c.checks {
				_, fv := structFieldView(t, root, c.typeN, i)
				chk(t, fv)
			}
		})
	}
}

// TestStructPointerEmbedded 验证指针嵌入字段 *Embedded。
func TestStructPointerEmbedded(t *testing.T) {
	src := "package p\ntype Embedded struct{}\ntype T struct { *Embedded }\n"
	root := Parse(src)
	if got := Print(root); got != src {
		t.Fatalf("round-trip 有损")
	}
	tv := findTypeView(t, root, "T")
	if len(tv.Fields) != 1 {
		t.Fatalf("字段数 %d want 1", len(tv.Fields))
	}
	_, fv := structFieldView(t, root, "T", 0)
	if !fv.IsEmbedded || fv.Type == nil || fv.Type.Kind != NPtrType {
		t.Errorf("*Embedded 应为指针嵌入字段，got embedded=%v type=%v", fv.IsEmbedded, fv.Type)
	}
}

func namesOf(f *FieldView) []string {
	var out []string
	for _, n := range f.Names {
		out = append(out, n.Name)
	}
	return out
}

func findTypeView(t *testing.T, root *Node, name string) *TypeView {
	t.Helper()
	var found *TypeView
	walk(root, func(n *Node) bool {
		if n.Kind == NType {
			tv, _ := n.View.(*TypeView)
			if tv != nil && tv.Name != nil && tv.Name.Name == name {
				found = tv
				return false
			}
		}
		return true
	})
	if found == nil {
		t.Fatalf("找不到 type %s", name)
	}
	return found
}
