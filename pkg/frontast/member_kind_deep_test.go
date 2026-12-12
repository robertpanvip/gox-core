package frontast

import (
	"strings"
	"testing"
)

// TestSelectorDeepMemberResolution 是对「a.b 成员判定」清单外的深度实证回归：
// 只要 base 表达式的静态类型能被推断，尾字段就能判出属性(field)/方法(func)。
// 覆盖链式/调用返回/索引/map/指针链/嵌入提升/类型断言/遮蔽/range/匿名 struct。
func TestSelectorDeepMemberResolution(t *testing.T) {
	cases := []struct {
		name  string
		src   string
		field string
		kind  string // field / func
		typ   string // TypeOf 期望片段
	}{
		{"链式字段", "package p\ntype Inner struct{ v int }\ntype Outer struct{ in Inner }\nfunc f(o Outer) { _ = o.in.v }\n", "v", "field", "int"},
		{"方法返回链", "package p\ntype Inner struct{ v int }\ntype Outer struct{}\nfunc (o Outer) in() Inner { return Inner{} }\nfunc f(o Outer) { _ = o.in().v }\n", "v", "field", "int"},
		{"三级链", "package p\ntype C struct{ v int }\ntype B struct{ c C }\ntype A struct{ b B }\nfunc f(a A) { _ = a.b.c.v }\n", "v", "field", "int"},
		{"索引元素", "package p\ntype Row struct{ v int }\nfunc f(rs []Row) { _ = rs[0].v }\n", "v", "field", "int"},
		{"map值", "package p\ntype Row struct{ v int }\nfunc f(m map[string]Row) { _ = m[\"k\"].v }\n", "v", "field", "int"},
		{"指针链", "package p\ntype Inner struct{ v int }\ntype Outer struct{ in *Inner }\nfunc f(o Outer) { _ = o.in.v }\n", "v", "field", "int"},
		{"嵌入字段提升", "package p\ntype Inner struct{ v int }\ntype Outer struct{ Inner }\nfunc f(o Outer) { _ = o.v }\n", "v", "field", "int"},
		{"嵌入方法提升", "package p\ntype Inner struct{}\nfunc (i Inner) V() int { return 0 }\ntype Outer struct{ Inner }\nfunc f(o Outer) { _ = o.V() }\n", "V", "func", "func() int"},
		{"类型断言", "package p\ntype T struct{ v int }\nfunc f(x any) { _ = x.(T).v }\n", "v", "field", "int"},
		{"调用返回", "package p\ntype T struct{ v int }\nfunc get() T { return T{} }\nfunc f() { _ = get().v }\n", "v", "field", "int"},
		{"嵌套遮蔽短声明", "package p\ntype T struct{ v int }\nfunc f(t T) { { t := T{}; _ = t.v } }\n", "v", "field", "int"},
		{"range变量", "package p\ntype Row struct{ v int }\nfunc f(rs []Row) { for _, r := range rs { _ = r.v } }\n", "v", "field", "int"},
		{"匿名struct链", "package p\nfunc f() { x := struct{ inner struct{ v int } }{}; _ = x.inner.v }\n", "v", "field", "int"},
		{"方法值赋值调用", "package p\ntype T struct{}\nfunc (t T) V() int { return 0 }\nfunc f(t T) { g := t.V; _ = g() }\n", "V", "func", "func() int"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := Parse(c.src)
			if got := Print(root); got != c.src {
				t.Fatalf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
			sel, leaf := memberSel(t, root, c.field)
			if got := selKind(leaf); got != c.kind {
				t.Errorf("%s: b.Bind.Kind 期望 %q, got %q", c.field, c.kind, got)
			}
			if got := TypeOf(sel).String(); !strings.Contains(got, c.typ) {
				t.Errorf("%s: TypeOf 期望含 %q, got %q", c.field, c.typ, got)
			}
		})
	}
}

// TestNamedCompositeLitRoundTrip 验证新增的具名/匿名复合字面量解析在所有
// 上下文（短声明/参数/切片/map 元素/switch case/if 条件/独立语句）都字节无损。
func TestNamedCompositeLitRoundTrip(t *testing.T) {
	cases := []string{
		"package p\nfunc f() { x := T{}; _ = x }\n",
		"package p\nfunc f() { x := pkg.T{}; _ = x }\n",
		"package p\nfunc f() { x := []T{T{}, T{}}; _ = x }\n",
		"package p\nfunc f() { x := map[string]T{\"k\": T{}}; _ = x }\n",
		"package p\nfunc f() { if x { return }; _ = x }\n",
		"package p\nfunc f() { x := T{a: 1}; _ = x }\n",
		"package p\nfunc f() { T{} }\n",
		"package p\nfunc f() { switch x { case T{}: } }\n",
		"package p\nfunc f() { x := struct{ inner struct{ v int } }{}; _ = x }\n",
	}
	for _, src := range cases {
		root := Parse(src)
		if got := Print(root); got != src {
			t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, src)
		}
	}
}

// TestRangeVarTypes 验证 range 变量 key/value 类型推断（map/slice/单变量）。
func TestRangeVarTypes(t *testing.T) {
	cases := []struct {
		name, src string
		want      map[string]string
	}{
		{"slice-value", "package p\ntype Row struct{ v int }\nfunc f(rs []Row) { for _, r := range rs { _ = r.v } }\n", map[string]string{"r": "Row"}},
		{"map-kv", "package p\nfunc f(m map[string]int) { for k, v := range m { _, _ = k, v } }\n", map[string]string{"k": "string", "v": "int"}},
		{"single", "package p\ntype Row struct{ v int }\nfunc f(rs []Row) { for r := range rs { _ = r.v } }\n", map[string]string{"r": "Row"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := Parse(c.src)
			got := map[string]string{}
			walk(root, func(n *Node) bool {
				if n.Kind == NIdent && n.Bind != nil && n.Name != "" && n.Bind.Type.Name != "" {
					if _, ok := c.want[n.Name]; ok {
						got[n.Name] = n.Bind.Type.Name
					}
				}
				return true
			})
			for name, wt := range c.want {
				if got[name] != wt {
					t.Errorf("%s: 期望 %s=%q, got %q", c.name, name, wt, got[name])
				}
			}
		})
	}
}
