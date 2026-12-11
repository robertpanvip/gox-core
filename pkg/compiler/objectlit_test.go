package compiler

import (
	"strings"
	"testing"
)

func TestObjectLitAnonymous(t *testing.T) {
	src := `package main
func main() {
	p := { name: "x", age: 1, score: 3.5, ok: true }
	_ = p
}
`
	got := compileOK(t, "obj.gx", src)
	containsAll(t, got, `struct{ name string; age int; score float64; ok bool }{ name: "x", age: 1, score: 3.5, ok: true }`)
}

func TestObjectLitVarExpected(t *testing.T) {
	src := `package main
type Point struct {
	name string
	age int
}
func main() {
	var p Point = { name: "x", age: 1 }
	_ = p
}
`
	got := compileOK(t, "obj2.gx", src)
	containsAll(t, got, `var p p_Point = p_Point{ name: "x", age: 1 }`)
	if strings.Contains(got, `var p Point = struct`) {
		t.Errorf("有期望类型时不应生成匿名 struct 类型名:\n%s", got)
	}
}

func TestObjectLitArgExpected(t *testing.T) {
	src := `package main
type Point struct {
	name string
	age int
}
func f(p Point) {}
func main() {
	f({ name: "x", age: 1 })
}
`
	got := compileOK(t, "obj3.gx", src)
	containsAll(t, got, `f(p_Point{ name: "x", age: 1 })`)
}

func TestObjectLitAssignExpected(t *testing.T) {
	src := `package main
type Point struct {
	name string
	age int
}
func main() {
	var p Point
	p = { name: "x", age: 1 }
	_ = p
}
`
	got := compileOK(t, "obj4.gx", src)
	containsAll(t, got, `p = p_Point{ name: "x", age: 1 }`)
}

func TestObjectLitReturnExpected(t *testing.T) {
	src := `package main
type Point struct {
	name string
	age int
}
func make() Point {
	return { name: "x", age: 1 }
}
func main() { _ = make() }
`
	got := compileOK(t, "obj5.gx", src)
	containsAll(t, got, `return p_Point{ name: "x", age: 1 }`)
}

func TestObjectLitNested(t *testing.T) {
	src := `package main
func main() {
	p := { name: "x", inner: { a: 1, ok: true } }
	_ = p
}
`
	got := compileOK(t, "obj6.gx", src)
	containsAll(t, got, `struct{ name string; inner struct{ a int; ok bool } }{ name: "x", inner: struct{ a int; ok bool }{ a: 1, ok: true } }`)
}

func TestObjectLitUnknownFieldError(t *testing.T) {
	src := `package main
type Point struct {
	name string
	age int
}
func main() {
	var p Point = { name: "x", bad: 1 }
	_ = p
}
`
	_, err := Compile("obj7.gx", src)
	if err == nil {
		t.Fatal("未知字段应报错")
	}
	if !strings.Contains(err.Error(), "未知字段") || !strings.Contains(err.Error(), "bad") {
		t.Errorf("错误信息应含未知字段 bad, got: %v", err)
	}
	if !strings.Contains(err.Error(), "7:") {
		t.Errorf("错误应带 GX 行坐标, got: %v", err)
	}
}

func TestObjectLitMissingFieldError(t *testing.T) {
	src := `package main
type Point struct {
	name string
	age int
}
func main() {
	var p Point = { name: "x" }
	_ = p
}
`
	_, err := Compile("obj8.gx", src)
	if err == nil {
		t.Fatal("缺少字段应报错")
	}
	if !strings.Contains(err.Error(), "缺少字段") || !strings.Contains(err.Error(), "age") {
		t.Errorf("错误信息应含缺少字段 age, got: %v", err)
	}
}

func TestObjectLitTypeMismatchError(t *testing.T) {
	src := `package main
type Point struct {
	name string
	age int
}
func main() {
	var p Point = { name: "x", age: "old" }
	_ = p
}
`
	_, err := Compile("obj9.gx", src)
	if err == nil {
		t.Fatal("类型不匹配应报错")
	}
	if !strings.Contains(err.Error(), "类型不匹配") {
		t.Errorf("错误信息应含类型不匹配, got: %v", err)
	}
}

func TestObjectLitNoFalsePositiveOnBlocks(t *testing.T) {
	// if/for/struct 声明里的 '{' 不应被误判为对象字面量。
	src := `package main
type Point struct {
	name string
}
func main() {
	if true {
		println("x")
	}
	p := Point{ name: "x" }
	_ = p
}
`
	got := compileOK(t, "obj10.gx", src)
	containsAll(t, got, `if true {`, `p_Point{ name: "x" }`)
	if strings.Contains(got, "struct{ name string; }") && strings.Count(got, "struct{") > 1 {
		t.Errorf("不应误改写 struct 声明:\n%s", got)
	}
}

func TestObjectLitExpectAnyUsesAnonStruct(t *testing.T) {
	// 期望类型为 any / interface{} 时不携带字段结构，对象字面量按匿名结构体编译，
	// 而不是把 any 当类型名补全（any{...} 是非法 Go）。
	cases := []struct {
		name string
		src  string
	}{
		{"returnAny", `package main
func make() any {
	return { name: "x", age: 1 }
}
func main() { _ = make() }
`},
		{"returnIface", `package main
func make() interface{} {
	return { name: "x", age: 1 }
}
func main() { _ = make() }
`},
		{"argAny", `package main
func f(v any) {}
func main() { f({ name: "x", age: 1 }) }
`},
		{"varAny", `package main
func main() {
	var v any = { name: "x", age: 1 }
	_ = v
}
`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := compileOK(t, "objany_"+c.name+".gx", c.src)
			containsAll(t, got, `struct{ name string; age int }{ name: "x", age: 1 }`)
			if strings.Contains(got, "any{") || strings.Contains(got, "interface{}{") {
				t.Errorf("any/interface{} 不应被当作结构体类型名补全:\n%s", got)
			}
		})
	}
}

// TestObjectLitFuncCallFieldTypes 验证对象字面量字段值是函数调用时，字段类型从
// 被调函数的声明返回类型推断（跨函数调用），而非降级为 any。
// 签名索引在管线早期收集，因此函数定义出现在调用点之后（前向引用）同样可解析。
func TestObjectLitFuncCallFieldTypes(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{"named", `package main
type Inner struct { v int }
func makeInner() Inner { return Inner{v: 1} }
func main() {
	p := { inner: makeInner(), n: 1 }
	_ = p
}
`, `struct{ inner p_Inner; n int }{ inner: makeInner(), n: 1 }`},
		{"forward", `package main
func main() {
	p := { inner: makeInner() }
	_ = p
}
type Inner struct { v int }
func makeInner() Inner { return Inner{v: 1} }
`, `struct{ inner p_Inner }{ inner: makeInner() }`},
		{"pointer", `package main
type Inner struct { v int }
func mk() *Inner { return &Inner{v: 1} }
func main() { p := { inner: mk() }; _ = p }
`, `struct{ inner *p_Inner }{ inner: mk() }`},
		{"primitive", `package main
func getAge() int { return 20 }
func main() { p := { age: getAge() }; _ = p }
`, `struct{ age int }{ age: getAge() }`},
		{"nested", `package main
func mk() Inner { return Inner{} }
type Inner struct { v int }
func main() { p := { wrap: { inner: mk() } }; _ = p }
`, `struct{ wrap struct{ inner p_Inner } }{ wrap: struct{ inner p_Inner }{ inner: mk() } }`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := compileOK(t, "objcall_"+c.name+".gx", c.src)
			containsAll(t, got, c.want)
			if strings.Contains(got, " inner any") || strings.Contains(got, " age any") || strings.Contains(got, " wrap any") {
				t.Errorf("函数调用字段不应推断为 any:\n%s", got)
			}
		})
	}
}

// TestObjectLitFuncCallFieldComparedWithExpected 验证函数调用字段返回类型参与期望
// struct 的类型校验：兼容时正常补全为具名类型，不兼容时报类型不匹配（不再被 any 掩盖）。
func TestObjectLitFuncCallFieldComparedWithExpected(t *testing.T) {
	src := `package main
type Inner struct { v int }
type Outer struct {
	inner Inner
	age int
}
func makeInner() Inner { return Inner{v: 1} }
func getAge() int { return 20 }
func main() {
	var o Outer = { inner: makeInner(), age: getAge() }
	_ = o
}
`
	got := compileOK(t, "objcall_expected.gx", src)
	containsAll(t, got, `var o p_Outer = p_Outer{ inner: makeInner(), age: getAge() }`)

	bad := `package main
type Inner struct { v int }
type Outer struct { inner Inner }
func makeStr() string { return "x" }
func main() {
	var o Outer = { inner: makeStr() }
	_ = o
}
`
	_, err := Compile("objcall_mismatch.gx", bad)
	if err == nil || !strings.Contains(err.Error(), "类型不匹配") {
		t.Errorf("返回类型与字段不兼容应报类型不匹配, got: %v", err)
	}
}

func TestIsAnyLikeType(t *testing.T) {
	for _, s := range []string{"any", " any ", "interface{}", "interface {}", "interface { }"} {
		if !isAnyLikeType(s) {
			t.Errorf("%q 应判为 any-like", s)
		}
	}
	for _, s := range []string{"Point", "struct{}", "int", ""} {
		if isAnyLikeType(s) {
			t.Errorf("%q 不应判为 any-like", s)
		}
	}
}

func TestObjectLitIdentFieldTypes(t *testing.T) {
	// 标识符字段值应从声明推断类型，而非降级为 any。
	cases := []struct {
		name string
		src  string
		want string
	}{
		{"loopvar", `package main
func main() {
	s := 0
	for i := 0; i < 3; i++ { p := { a: i, b: i * 2 }; s += p.a + p.b }
	_ = s
}
`, `struct{ a int; b int }{ a: i, b: i * 2 }`},
		{"param", `package main
func mk(n int) any { return { val: n, name: "x" } }
`, `struct{ val int; name string }{ val: n, name: "x" }`},
		{"var", `package main
func main() {
	var age int = 20
	p := { a: age }
	_ = p
}
`, `struct{ a int }{ a: age }`},
		{"shortstr", `package main
func main() {
	s := "hi"
	p := { v: s }
	_ = p
}
`, `struct{ v string }{ v: s }`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := compileOK(t, "objident_"+c.name+".gx", c.src)
			containsAll(t, got, c.want)
			if strings.Contains(got, " a: any") || strings.Contains(got, " v: any") || strings.Contains(got, " val: any") {
				t.Errorf("标识符字段不应推断为 any:\n%s", got)
			}
		})
	}
}

// TestObjectLitRuntimeCtorExpect 验证：对象字面量作为外部 runtime 函数实参时，
// 从该包真实 Go 源码 AST 推断期望类型并补全为具名配置类型（而非降级匿名 struct）。
// open / openWith 现在只收配置一个参数，期望类型取自第 0 个形参。
func TestObjectLitRuntimeCtorExpect(t *testing.T) {
	src := `package main
import (
	app "github.com/robertpanvip/gox-core/runtime/app"
)
func main() {
	_, _ = app.open({ Title: "Gox", Width: 800, Height: 600 })
	_, _ = app.openWith({ Title: "Gox", Width: 800 }, nil)
}
`
	res, err := CompileScene("obj_runtime_ctor.gx", src)
	if err != nil {
		t.Fatal(err)
	}
	containsAll(t, res.GoSource,
		"app.Open(app.WindowConfig{",
		"app.OpenWith(app.WindowConfig{",
	)
	if strings.Contains(res.GoSource, "struct{ Title") {
		t.Errorf("不应降级为匿名 struct:\n%s", res.GoSource)
	}
}

// TestObjectLitMethodArgExpect 验证：对象字面量作为「局部变量的方法调用」实参时，
// 从构造函数的返回类型（Use → *Handle）推得 receiver，再读该 receiver 方法
// （Handle.Render）的参数类型，补全为具名配置类型。字段名小写自动转大写。
func TestObjectLitMethodArgExpect(t *testing.T) {
	src := `package main
import app "github.com/robertpanvip/gox-core/runtime/app"
func main() {
	h := app.use(app.HeadlessBackend())
	_, _ = h.render(() => <div/>, {title: "Gox", width: 800, height: 600})
}
`
	res, err := CompileScene("obj_method_arg.gx", src)
	if err != nil {
		t.Fatal(err)
	}
	containsAll(t, res.GoSource,
		"app.Use(app.HeadlessBackend())",
		"app.WindowConfig{Title: \"Gox\", Width: 800, Height: 600}",
	)
	if strings.Contains(res.GoSource, "struct{ title") || strings.Contains(res.GoSource, "struct{ Title") {
		t.Errorf("方法实参不应降级为匿名 struct:\n%s", res.GoSource)
	}
}
