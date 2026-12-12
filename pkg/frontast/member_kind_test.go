package frontast

import (
	"strings"
	"testing"
)

// memberSel 返回第一棵满足「选择器尾字段名 == name」的 NSelector 及其尾字段叶。
func memberSel(t *testing.T, root *Node, name string) (*Node, *Node) {
	t.Helper()
	var found *Node
	walk(root, func(n *Node) bool {
		if found != nil || n.Kind != NSelector {
			return true
		}
		if v, ok := n.View.(*SelectorView); ok && v.Field != nil && v.Field.Name == name {
			found = n
		}
		return found == nil
	})
	if found == nil {
		t.Fatalf("未找到尾字段为 %q 的 NSelector", name)
	}
	v := found.View.(*SelectorView)
	return found, v.Field
}

// selKind 返回选择器尾字段的绑定类别字符串（nil → "<nil>"）。
func selKind(field *Node) string {
	if field.Bind == nil {
		return "<nil>"
	}
	return field.Bind.Kind.String()
}

// TestSelectorFieldVsMethod 是最核心的判定测试：遍历到 a.b 时，
// b.Bind.Kind 直接告诉我们 b 是属性（BField）还是方法（BFunc）。
func TestSelectorFieldVsMethod(t *testing.T) {
	src := "package p\ntype T struct { count int; apply func(int) int }\n" +
		"func (t T) Inc() int { return t.count }\n" +
		"func (t *T) Ptr() {}\n" +
		"func f(t T, p *T) {\n _ = t.count\n _ = t.Inc()\n _ = t.Inc\n _ = t.apply\n _ = p.Ptr()\n}\n"
	root := Parse(src)
	if got := Print(root); got != src {
		t.Fatalf("round-trip 有损\n got=%q\nwant=%q", got, src)
	}

	cases := []struct {
		field string
		kind  string // BField → "field", BFunc → "func"
		typ   string // TypeOf(a.b) 的期望文本片段
	}{
		{"count", "field", "int"},
		{"Inc", "func", "func() int"},
		{"apply", "field", "func"}, // 函数类型字段仍是「属性」，只是其类型恰为函数
		{"Ptr", "func", "func()"},  // 指针 receiver 上的方法
	}
	for _, c := range cases {
		sel, leaf := memberSel(t, root, c.field)
		if got := selKind(leaf); got != c.kind {
			t.Errorf("%s: b.Bind.Kind 期望 %q, got %q", c.field, c.kind, got)
		}
		if got := TypeOf(sel).String(); !strings.Contains(got, c.typ) {
			t.Errorf("%s: TypeOf 期望含 %q, got %q", c.field, c.typ, got)
		}
	}
}

// TestInterfaceMethodIsFunc 验证 interface 方法（散叶签名）也判定为方法，
// 且能从 ')' 之后投影出返回类型。
func TestInterfaceMethodIsFunc(t *testing.T) {
	src := "package p\ntype I interface { Foo() int; Bar() }\nfunc f(i I) { _ = i.Foo(); i.Bar() }\n"
	root := Parse(src)
	if got := Print(root); got != src {
		t.Fatalf("round-trip 有损\n got=%q\nwant=%q", got, src)
	}
	fooSel, fooLeaf := memberSel(t, root, "Foo")
	if got := selKind(fooLeaf); got != "func" {
		t.Errorf("Foo: 期望 func, got %q", got)
	}
	if got := TypeOf(fooSel).String(); !strings.Contains(got, "int") {
		t.Errorf("Foo 返回类型期望含 int, got %q", got)
	}
	_, barLeaf := memberSel(t, root, "Bar")
	if got := selKind(barLeaf); got != "func" {
		t.Errorf("Bar: 期望 func, got %q", got)
	}
}

// TestMethodSameNameDisambiguation 验证两个类型上的同名成员：
// 一个是字段、一个是方法，按 receiver 静态类型分别判定，互不串味。
func TestMethodSameNameDisambiguation(t *testing.T) {
	src := "package p\ntype A struct { value int }\ntype B struct {}\n" +
		"func (b B) value() int { return 0 }\n" +
		"func f(a A, b B) { _ = a.value; _ = b.value() }\n"
	root := Parse(src)
	if got := Print(root); got != src {
		t.Fatalf("round-trip 有损\n got=%q\nwant=%q", got, src)
	}
	var aLeaf, bLeaf *Node
	walk(root, func(n *Node) bool {
		if n.Kind != NSelector {
			return true
		}
		v := n.View.(*SelectorView)
		if v.Base.Kind != NIdent || v.Field == nil || v.Field.Name != "value" {
			return true
		}
		switch v.Base.Name {
		case "a":
			aLeaf = v.Field
		case "b":
			bLeaf = v.Field
		}
		return true
	})
	if aLeaf == nil || bLeaf == nil {
		t.Fatal("未找到 a.value / b.value 选择器")
	}
	if got := selKind(aLeaf); got != "field" {
		t.Errorf("a.value 应为属性(field), got %q", got)
	}
	if got := selKind(bLeaf); got != "func" {
		t.Errorf("b.value 应为方法(func), got %q", got)
	}
}

// TestMemberBindingAPI 直接验证 Resolver 的查询 API：MemberBinding 先字段后方法。
func TestMemberBindingAPI(t *testing.T) {
	root := Parse("package p\ntype T struct { f int }\nfunc (t T) g() {}\n")
	r := ResolveOf(root)
	if b := r.FieldBinding("T", "f"); b == nil || b.Kind != BField {
		t.Errorf("FieldBinding(T,f) 应为 BField, got %v", b)
	}
	if b := r.MethodBinding("T", "g"); b == nil || b.Kind != BFunc {
		t.Errorf("MethodBinding(T,g) 应为 BFunc, got %v", b)
	}
	if b := r.MemberBinding("T", "f"); b == nil || b.Kind != BField {
		t.Errorf("MemberBinding(T,f) 应为 BField, got %v", b)
	}
	if b := r.MemberBinding("T", "g"); b == nil || b.Kind != BFunc {
		t.Errorf("MemberBinding(T,g) 应为 BFunc, got %v", b)
	}
	if b := r.MemberBinding("T", "missing"); b != nil {
		t.Errorf("MemberBinding(T,missing) 应为 nil, got %v", b)
	}
}
