package compiler

import (
	"testing"
)

// 字节对拍用例：objectlit 省略类型元素补全与 compiler.Compile 一致。
// 已知边界：字段默认值/genD mask（未迁移）、lambda 体内类型/字段引用改写（lambda 未迁移）、
// 嵌套 struct 字段路径校验（编译器报错）。
var objectlitParityCases = []struct {
	name string
	src  string
}{
	{"named-struct", "package main\ntype Style struct { Border int; Color string }\nfunc f() { s := Style{Border: 9, Color: \"r\"}; _ = s }\n"},
	{"bare-object", "package main\ntype Style struct { Border int; Color string }\nfunc f() { s := Style{Border: 9}; _ = s }\n"},
	{"nested-slice", "package main\ntype P struct { X int }\nfunc f() { ps := []P{{X:1},{X:2}}; _ = ps }\n"},
	{"nested-one", "package main\ntype P struct { X int }\nfunc f() { ps := []P{{X:1}}; _ = ps }\n"},
	{"empty", "package main\ntype Style struct { Border int }\nfunc f() { s := Style{}; _ = s }\n"},
	{"nested-values", "package main\ntype P struct { X int }\nfunc f() { ps := []P{{1},{2}}; _ = ps }\n"},
	{"three", "package main\ntype P struct { X int }\nfunc f() { ps := []P{{X:1},{X:2},{X:3}}; _ = ps }\n"},
	{"obj-coll", "package main\ntype P struct { X int }\nfunc f() { ps := []P{{X:1},{X:2}}; n := ps.len(); _ = n }\n"},
	{"mixed-elems", "package main\ntype P struct { X int }\nfunc f() { ps := []P{{X:1}, P{X:2}}; _ = ps }\n"},
}

func TestObjectLitRoundTrip(t *testing.T) {
	for _, c := range objectlitParityCases {
		t.Run(c.name, func(t *testing.T) {
			if got := Print(Parse(c.src)); got != c.src {
				t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
		})
	}
}

// 裸对象字面量「已知边界清单」（{ field: value, ... }，无类型前缀）。
//
// 历史：此表原为旧 syntax token 管线的对拍用例（注释里的 detectObjectLits /
// resolveExpectType / buildAnonymousStructType 均为已删除函数）。当前 compiler AST
// 是唯一生产路径，其中多数形态（裸 {...} 作 any/interface{} 值、嵌套无期望类型等）
// 的产物仍保留未补全的 {...}——是非 Go 语法，属「裸字面量补全未迁移」的有界欠账，
// 不能当对拍用例（会失败或误导为已支持）。
//
// 当前守护口径：只断言 Print(Parse(src)) == src（建树/打印层字节不退化）。
// 真正已迁移的形态（具名/嵌套期望类型补全、字段类型降级）由 emitter_lit_expect_test.go
// 的活跃对拍覆盖。裸 {...} 补全本身若日后迁移，应把这些用例迁到活跃对拍表。
var objectlitBareCases = []struct {
	name string
	src  string
}{
	{"bare-anonymous", "package main\nfunc main() {\n\tp := { name: \"x\", age: 1, score: 3.5, ok: true }\n\t_ = p\n}\n"},
	{"bare-var-expected", "package main\ntype Point struct {\n\tname string\n\tage int\n}\nfunc main() {\n\tvar p Point = { name: \"x\", age: 1 }\n\t_ = p\n}\n"},
	{"bare-arg-expected", "package main\ntype Point struct {\n\tname string\n\tage int\n}\nfunc f(p Point) {}\nfunc main() {\n\tf({ name: \"x\", age: 1 })\n}\n"},
	{"bare-assign-expected", "package main\ntype Point struct {\n\tname string\n\tage int\n}\nfunc main() {\n\tvar p Point\n\tp = { name: \"x\", age: 1 }\n\t_ = p\n}\n"},
	{"bare-return-expected", "package main\ntype Point struct {\n\tname string\n\tage int\n}\nfunc make() Point {\n\treturn { name: \"x\", age: 1 }\n}\nfunc main() { _ = make() }\n"},
	{"bare-nested", "package main\nfunc main() {\n\tp := { name: \"x\", inner: { a: 1, ok: true } }\n\t_ = p\n}\n"},
	{"bare-return-any", "package main\nfunc make() any {\n\treturn { name: \"x\", age: 1 }\n}\nfunc main() { _ = make() }\n"},
	{"bare-return-interface", "package main\nfunc make() interface{} {\n\treturn { name: \"x\", age: 1 }\n}\nfunc main() { _ = make() }\n"},
	{"bare-arg-any", "package main\nfunc f(v any) {}\nfunc main() { f({ name: \"x\", age: 1 }) }\n"},
	{"bare-var-any", "package main\nfunc main() {\n\tvar v any = { name: \"x\", age: 1 }\n\t_ = v\n}\n"},
	{"bare-field-call", "package main\ntype Inner struct { v int }\nfunc makeInner() Inner { return Inner{v: 1} }\nfunc main() {\n\tp := { inner: makeInner(), n: 1 }\n\t_ = p\n}\n"},
	{"bare-field-call-later", "package main\nfunc main() {\n\tp := { inner: makeInner() }\n\t_ = p\n}\ntype Inner struct { v int }\nfunc makeInner() Inner { return Inner{v: 1} }\n"},
	{"bare-field-int-call", "package main\nfunc getAge() int { return 20 }\nfunc main() { p := { age: getAge() }; _ = p }\n"},
	{"bare-nested-call", "package main\nfunc mk() Inner { return Inner{} }\ntype Inner struct { v int }\nfunc main() { p := { wrap: { inner: mk() } }; _ = p }\n"},
	{"bare-expected-fields", "package main\ntype Inner struct { v int }\ntype Outer struct {\n\tinner Inner\n\tage int\n}\nfunc makeInner() Inner { return Inner{v: 1} }\nfunc getAge() int { return 20 }\nfunc main() {\n\tvar o Outer = { inner: makeInner(), age: getAge() }\n\t_ = o\n}\n"},
	{"bare-param-field", "package main\nfunc mk(n int) any { return { val: n, name: \"x\" } }\n"},
	{"bare-var-field", "package main\nfunc main() {\n\tvar age int = 20\n\tp := { a: age }\n\t_ = p\n}\n"},
	{"bare-short-field", "package main\nfunc main() {\n\ts := \"hi\"\n\tp := { v: s }\n\t_ = p\n}\n"},
	{"bare-runtime-ctor", "package main\nimport (\n\tapp \"github.com/robertpanvip/gox-core/runtime/app\"\n)\nfunc main() {\n\t_, _ = app.open({ Title: \"Gox\", Width: 800, Height: 600 })\n\t_, _ = app.openWith({ Title: \"Gox\", Width: 800 }, nil)\n}\n"},
}

// TestObjectLitBareBoundaryRoundTrip 消费 objectlitBareCases（已知未迁移边界清单）：
// 只守护建树/打印层字节无损，不断言降级正确（多数形态产物保留裸 {...}，属有意
// 未迁移）。防止死用例重新退化，同时不把它伪装成已支持的对拍。
func TestObjectLitBareBoundaryRoundTrip(t *testing.T) {
	for _, c := range objectlitBareCases {
		t.Run(c.name, func(t *testing.T) {
			if got := Print(Parse(c.src)); got != c.src {
				t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
		})
	}
}
