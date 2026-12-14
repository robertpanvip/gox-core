package compiler

import "testing"

// composite_emit_golden_test.go —— AST 第四轮 4b（CompositeLit 元素结构化 + 6 入口统一）
// 的重构对拍基线。以下是重构【前】的 emit 输出字节级黄金快照；4b 改动后必须逐字节一致。
// 覆盖 6 个复合字面量入口：切片 / 匿名 struct / 具名 T{} / map / 匿名对象 / 嵌套字面量，
// 以及 key:value 中 value 为调用/二元表达式/嵌套字面量的场景。
//
// 注意：这些快照固化"当前行为"，不评判语义正确性；4b 只要求结构化后不产生任何输出漂移。
var compositeGolden = []struct {
	name string
	src  string
	want string
}{
	{"named-simple", "package p\ntype T struct{ Name string; Age int }\nfunc f(){ _ = T{Name: \"a\", Age: 1} }\n",
		"package p\ntype p_T struct{ p_Name string; p_Age int }\nfunc f(){ _ = p_T{p_Name: \"a\", p_Age: 1} }\n"},
	{"named-expr", "package p\ntype T struct{ Name string; Age int }\nfunc getName() string { return \"x\" }\nfunc getAge() int { return 1 }\nfunc f(){ _ = T{Name: getName(), Age: getAge()+1} }\n",
		"package p\ntype p_T struct{ p_Name string; p_Age int }\nfunc getName() string { return \"x\" }\nfunc getAge() int { return 1 }\nfunc f(){ _ = p_T{p_Name: getName(), p_Age: getAge()+1} }\n"},
	{"named-bare", "package p\ntype T struct{ A int }\nfunc f(){ _ = T{1} }\n",
		"package p\ntype p_T struct{ p_A int }\nfunc f(){ _ = p_T{1} }\n"},
	{"named-keyed-nested", "package p\ntype Inner struct{ X int }\ntype T struct{ In Inner }\nfunc f(){ _ = T{In: Inner{X: 1}} }\n",
		"package p\ntype p_Inner struct{ p_X int }\ntype p_T struct{ p_In p_Inner }\nfunc f(){ _ = p_T{p_In: p_Inner{p_X: 1}} }\n"},
	{"slice", "package p\ntype T struct{ A int }\nfunc f(){ _ = []T{{A: 1}, {A: 2}} }\n",
		"package p\ntype p_T struct{ p_A int }\nfunc f(){ _ = []p_T{{p_A: 1}, {p_A: 2}} }\n"},
	{"slice-expr", "package p\nfunc g() int { return 1 }\nfunc f(){ _ = []int{g(), g()+1} }\n",
		"package p\nfunc g() int { return 1 }\nfunc f(){ _ = []int{g(), g()+1} }\n"},
	{"map", "package p\nfunc f(){ _ = map[string]int{\"a\": 1, \"b\": 2} }\n",
		"package p\nfunc f(){ _ = map[string]int{\"a\": 1, \"b\": 2} }\n"},
	{"map-expr", "package p\nfunc g() int { return 1 }\nfunc f(){ _ = map[string]int{\"a\": g(), \"b\": g()+1} }\n",
		"package p\nfunc g() int { return 1 }\nfunc f(){ _ = map[string]int{\"a\": g(), \"b\": g()+1} }\n"},
	{"anon-object", "package p\ntype P struct{ x int }\nfunc f(p P){}\nfunc main2(){ f({x:1}) }\n",
		"package p\ntype p_P struct{ x int }\nfunc f(p p_P){}\nfunc main2(){ f(p_P{x:1}) }\n"},
	{"anon-object-expr", "package p\ntype P struct{ x int }\nfunc g() int { return 1 }\nfunc f(p P){}\nfunc main2(){ f({x:g()+1}) }\n",
		"package p\ntype p_P struct{ x int }\nfunc g() int { return 1 }\nfunc f(p p_P){}\nfunc main2(){ f(p_P{x:g()+1}) }\n"},
	{"struct-anon-composite", "package p\nfunc f(){ _ = struct{ A int }{A: 1} }\n",
		"package p\nfunc f(){ _ = struct{ A int }{A: 1} }\n"},
	{"sig-field-wrap", "package p\ntype T struct{ Count int }\nfunc f(){ _ = T{Count: 1} }\n",
		"package p\ntype p_T struct{ p_Count int }\nfunc f(){ _ = p_T{p_Count: 1} }\n"},
	{"nested-deep", "package p\ntype C struct{ v int }\ntype B struct{ c C }\ntype A struct{ b B }\nfunc f(){ _ = A{b: B{c: C{v: 1}}} }\n",
		"package p\ntype p_C struct{ v int }\ntype p_B struct{ c p_C }\ntype p_A struct{ b p_B }\nfunc f(){ _ = p_A{b: p_B{c: p_C{v: 1}}} }\n"},
	// sig 字段包装路径：emit_structdefaults 扫描散叶 Ident ':' 取值的三档逻辑。
	{"sig-field-lit", "package p\ntype T struct{ sig count int }\nfunc f(){ _ = T{count: 1} }\n",
		"package p\n\nimport Signal \"github.com/robertpanvip/gox-core/runtime/signal\"\ntype p_T struct{  count Signal.Signal[int] }\nfunc f(){ _ = p_T{count:Signal.New(1)} }\n"},
	{"sig-field-expr", "package p\ntype T struct{ sig count int }\nfunc g() int { return 1 }\nfunc f(){ _ = T{count: g()+1} }\n",
		"package p\n\nimport Signal \"github.com/robertpanvip/gox-core/runtime/signal\"\ntype p_T struct{  count Signal.Signal[int] }\nfunc g() int { return 1 }\nfunc f(){ _ = p_T{count:Signal.New(g()+1)} }\n"},
	{"sig-field-two", "package p\ntype T struct{ sig count int; sig name string }\nfunc f(){ _ = T{count: 1, name: \"x\"} }\n",
		"package p\n\nimport Signal \"github.com/robertpanvip/gox-core/runtime/signal\"\ntype p_T struct{  count Signal.Signal[int];  name Signal.Signal[string] }\nfunc f(){ _ = p_T{count:Signal.New(1), name:Signal.New(\"x\")} }\n"},
	{"sig-field-mixed", "package p\ntype T struct{ sig count int; label string }\nfunc f(){ _ = T{count: 1, label: \"y\"} }\n",
		"package p\n\nimport Signal \"github.com/robertpanvip/gox-core/runtime/signal\"\ntype p_T struct{  count Signal.Signal[int]; label string }\nfunc f(){ _ = p_T{count:Signal.New(1), label: \"y\"} }\n"},
	{"computed-sig", "package p\nsig n = 0\ntype T struct{ sig count int }\nfunc f(){ _ = T{count: n + 1} }\n",
		"package p\n\nimport Signal \"github.com/robertpanvip/gox-core/runtime/signal\"\nvar n = Signal.New(0)\ntype p_T struct{  count Signal.Signal[int] }\nfunc f(){ _ = p_T{count:Signal.Computed(func() any {return  n() + 1})} }\n"},
	{"default-field", "package p\ntype T struct{ A int; B int }\nfunc f(){ _ = T{A: 1} }\n",
		"package p\ntype p_T struct{ p_A int; p_B int }\nfunc f(){ _ = p_T{p_A: 1} }\n"},
	{"external-field", "package p\nimport \"x/y\"\nfunc f(){ _ = y.Box{value: 1, other: g()+1} }\nfunc g() int { return 2 }\n",
		"package p\nimport \"x/y\"\nfunc f(){ _ = y.Box{Value: 1, Other: g()+1} }\nfunc g() int { return 2 }\n"},
	// 【4b 确定性改善】重构前内层 y.Inner{x:1} 作为散叶藏在父字面量 token 流中，
	// emitExternalCompositeLit 的深度扫描只大写最外层字段，内层 x 漏改（与 compiler
	// 输出 y.Inner{X:1} 不符）。值子树化后内层成为独立 NCompositeLit，被正确识别并
	// 大写，输出与 compiler 一致（已用 assertGoParity 对拍，3 次编译稳定）。
	{"external-nested", "package p\nimport \"x/y\"\nfunc f(){ _ = y.Box{inner: y.Inner{x: 1}, width: 2} }\n",
		"package p\nimport \"x/y\"\nfunc f(){ _ = y.Box{Inner: y.Inner{X: 1}, Width: 2} }\n"},
	{"anon-external", "package p\nimport scene \"x/scene\"\ntype P struct{ title string }\nfunc f(p scene.Props){}\nfunc g(){ f({title: \"a\"}) }\n",
		"package p\nimport scene \"x/scene\"\ntype p_P struct{ title string }\nfunc f(p scene.Props){}\nfunc g(){ f(scene.Props{Title: \"a\"}) }\n"},
}

func TestCompositeEmitGolden(t *testing.T) {
	for _, tc := range compositeGolden {
		t.Run(tc.name, func(t *testing.T) {
			res, err := Compile("golden.gx", tc.src)
			if err != nil {
				t.Fatalf("Compile 失败: %v", err)
			}
			if res.GoSource != tc.want {
				t.Fatalf("emit 漂移 @%s:\n got:\n%s\nwant:\n%s", tc.name, res.GoSource, tc.want)
			}
		})
	}
}
