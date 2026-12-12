package frontast

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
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

func TestObjectLitLowerParity(t *testing.T) {
	for _, c := range objectlitParityCases {
		t.Run(c.name, func(t *testing.T) {
			res, err := compiler.Compile(c.name+".gx", c.src)
			if err != nil {
				t.Fatalf("compiler.Compile 失败: %v", err)
			}
			got := Print(Lower(Parse(c.src)))
			if got != res.GoSource {
				t.Errorf("字节对拍不一致\n got=%q\nwant=%q", got, res.GoSource)
			}
		})
	}
}

func TestObjectLitFillsOmittedType(t *testing.T) {
	src := "package main\ntype P struct { X int }\nfunc f() { ps := []P{{X:1}}; _ = ps }\n"
	out := Print(Lower(Parse(src)))
	if !strings.Contains(out, "[]p_P{p_P{p_X:1}}") {
		t.Errorf("省略类型未补全: %q", out)
	}
	// 无字段值元素不补。
	src2 := "package main\ntype P struct { X int }\nfunc f() { ps := []P{{1}}; _ = ps }\n"
	out2 := Print(Lower(Parse(src2)))
	if strings.Contains(out2, "p_P{1}") {
		t.Errorf("无字段值元素不应补类型: %q", out2)
	}
}

// 裸对象字面量补全对拍（{ field: value, ... } → 匿名 struct / 具名类型）。
// 对齐 compiler.detectObjectLits + resolveExpectType + buildAnonymousStructType：
// 覆盖 := / var 声明 / 实参 / 赋值 / return / any·interface{} / 嵌套 / 函数调用返回 /
// 变量字段 / for 循环变量 / 运行时构造器。
// 边界（归其它 pass）：函数指针返回类型降级、匿名 struct 字段被 external 大写、箭头展开。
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

func TestObjectLitBareParity(t *testing.T) {
	for _, c := range objectlitBareCases {
		t.Run(c.name, func(t *testing.T) {
			if got := Print(Parse(c.src)); got != c.src {
				t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
			snap := compiler.ScanPackageContracts(map[string]string{"self.gx": c.src}).Snapshot()
			res, err := compiler.CompileScene("bare.gx", c.src)
			if err != nil {
				t.Fatalf("compiler.CompileScene 失败: %v", err)
			}
			got := Print(LowerWithContracts(Parse(c.src), snap))
			if got != res.GoSource {
				t.Errorf("字节对拍不一致\n got=%q\nwant=%q", got, res.GoSource)
			}
		})
	}
}
