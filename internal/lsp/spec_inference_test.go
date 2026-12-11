package lsp_test

// 类型推断验收：不只要求「生成 Go 语法合法」，还要逐项确认规范承诺的
// 推断/降级结果真的落在产物里（返回类型、Lambda 参数、对象字段、
// 联合擦除、sig 改写、默认值补全、错误传播零值、enum 导出符号…）。

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

type inferenceCase struct {
	name string
	src  string
	want []string // 转译产物必须包含的片段（顺序无关）
	not  []string // 不应残留的 GX 语法
}

var inferenceCases = []inferenceCase{
	{"§1 pub 声明处大写", specSrc(
		`package main`,
		`pub func greet() {}`,
		`func main() { greet() }`,
	), []string{"func Greet()", "Greet()"}, []string{"func greet()"}},

	{"§1 pub interface 方法", specSrc(
		`package main`,
		`type reader interface { pub open() string; close() }`,
		`type file struct{}`,
		`pub func (f file) open() string { return "x" }`,
		`func (f file) close() {}`,
		`var _ reader = file{}`,
		`func main() {}`,
	), []string{"Open() string", "close()"}, nil},

	{"§2 enum 整数导出 + String/Parse", specSrc(
		`package main`,
		`pub enum color { red, green, blue }`,
		`func main() { println(ColorGreen.String()); v, ok := ParseColor("red"); println(v, ok) }`,
	), []string{"type Color ", "ColorRed", "ColorGreen", "ColorBlue", "String()", "ParseColor"}, nil},

	{"§2 enum 私有全私有", specSrc(
		`package main`,
		`enum status { pending }`,
		`func main() { println(statusPending) }`,
	), []string{"type status ", "statusPending", "parseStatus"}, []string{"StatusPending", "ParseStatus"}},

	{"§2 enum 字符串底层值", specSrc(
		`package main`,
		`pub enum method string { get = "GET", post = "POST" }`,
		`func main() { println(MethodGet.String()) }`,
	), []string{"\"GET\"", "\"POST\"", "ParseMethod"}, nil},

	{"§4 外部符号真实拼写保留", specSrc(
		`package main`,
		`import "net/http"`,
		`func main() { r, _ := http.newRequest("GET", "http://x", nil); println(r.statusCode, http.StatusOK) }`,
	), []string{"http.NewRequest(", ".StatusCode", "http.StatusOK"}, nil},

	{"§4 全大写缩写不误伤", specSrc(
		`package main`,
		`import "net/http"`,
		`func main() { r, _ := http.NewRequest("GET", "http://x", nil); println(r.URL) }`,
	), []string{"r.URL"}, []string{"r.Url"}},

	{"§5 集合链式提升 list.List", specSrc(
		`package main`,
		`func main() { xs := []int{1, 2, 3}; ys := xs.map(x => x + 1); println(ys.len()) }`,
	), []string{"runtime/list", ".Map(", ".Len()"}, nil},

	{"§5 无链式调用不注入 list", specSrc(
		`package main`,
		`func main() { xs := []int{1, 2}; println(len(xs)) }`,
	), nil, []string{"runtime/list"}},

	{"§6 模板字符串拼接 + fmt.Sprint", specSrc(
		`package main`,
		`func main() { name := "gox"; s := ` + "`" + `hi ${name}!` + "`" + `; println(s) }`,
	), []string{"fmt.Sprint(name)", "\"hi \""}, []string{"${name}"}},

	{"§7 默认参数在调用点补全", specSrc(
		`package main`,
		`func f(x int, y int = 5) int { return x + y }`,
		`func main() { println(f(1), f(1, 0)) }`,
	), []string{"f(1, 5)", "f(1, 0)"}, []string{"= 5"}},

	{"§8 Lambda 自动补参数类型", specSrc(
		`package main`,
		`func main() { xs := []int{1, 2}; ys := xs.map(x => x > 0); println(ys) }`,
	), []string{"func(x int) bool"}, []string{"x =>"}},

	{"§8.1 返回类型推断 int/string/多返回", specSrc(
		`package main`,
		`func add(x int, y int) { return x + y }`,
		`func greet(name string) { return "hi " + name }`,
		`func pair() { return 1, "a" }`,
		`func main() { println(add(1,2), greet("x")); a, b := pair(); println(a, b) }`,
	), []string{"func add(x int, y int) int", "func greet(name string) string", "func pair() (int, string)"}, nil},

	{"§8.1 返回 lambda 推断函数类型", specSrc(
		`package main`,
		`func makeInc() { return (x int) => x + 1 }`,
		`func wrap() { return func(x int) int { return x + 1 } }`,
		`func main() { println(makeInc()(1), wrap()(1)) }`,
	), []string{"func makeInc() func(x int) int", "func wrap() func(x int) int"}, nil},

	{"§8.1 逆源码序链式推断", specSrc(
		`package main`,
		`func outer() { return inner() }`,
		`func inner() { return 1, "x" }`,
		`func main() { a, b := outer(); println(a, b) }`,
	), []string{"func outer() (int, string)"}, nil},

	{"§9 对象字面量字段类型反推", specSrc(
		`package main`,
		`func main() { p := { name: "x", age: 1, ok: true }; println(p.name, p.age) }`,
	), []string{"name string", "age int", "ok bool"}, nil},

	{"§9 期望类型补全省略类型名", specSrc(
		`package main`,
		`type Point struct { X int; Y int }`,
		`func take(p Point) { println(p.X) }`,
		`func main() { take({ X: 1, Y: 2 }) }`,
	), []string{"p_Point{p_X: 1, p_Y: 2}", "take("}, nil},

	{"§10 对象解构逐字段展开", specSrc(
		`package main`,
		`type P struct { name string; age int }`,
		`func main() { p := P{name: "x", age: 1}; { name, age } := p; println(name, age) }`,
	), []string{"name := p.name", "age := p.age"}, nil},

	{"§10.1 联合类型擦除为 any", specSrc(
		`package main`,
		`type Value = int | string`,
		`func show(v int | string) string { if v is string { return v }; return "x" }`,
		`func main() { println(show(1)) }`,
	), []string{"type p_Value = any", "v any", "v.(string)"}, []string{"v int | string", "type Value = int | string"}},

	{"§11 sig 读写改写", specSrc(
		`package main`,
		`sig count = 0`,
		`func main() { Signal.effect(() => println(count)); count = 5; count++; println(count) }`,
	), []string{"count()", "count(5)", "count(count() + 1)"}, nil},

	{"§11.1 struct sig 字段读写改写", specSrc(
		`package main`,
		`type CardProps struct { sig name string; age int }`,
		`func show(p CardProps) string { return p.name }`,
		`func main() { p := CardProps{name: "x", age: 1}; p.name = "y"; println(show(p)) }`,
	), []string{"p.name()", "p.name(\"y\")"}, nil},

	{"§11.1 sig 字段构造包 Signal.New", specSrc(
		`package main`,
		`type B struct { sig Width string = "240"; Padding string = "16" }`,
		`func main() { _ = B{} }`,
	), []string{"Signal.New(\"240\")", "\"16\""}, nil},

	{"§11.2 组件 props 箭头展开为 func 字面量", specSrc(
		`package main`,
		`import scene "github.com/robertpanvip/gox-core/runtime/scene"`,
		`type ButtonProps struct { sig Label string; OnClick scene.Handler }`,
		`func Button(p ButtonProps) any { return p }`,
		`func view() any { return <Button label="Go" onClick={() => {}}/> }`,
		`func main() { _ = view() }`,
	), []string{"func() {", "p_OnClick:"}, []string{"() =>"}},

	{"§14 错误传播展开 + 零值", specSrc(
		`package main`,
		`func fetch(s string) (string, error) { return s, nil }`,
		`func handle(s string) (string, error) { data := fetch(s)?; return data, nil }`,
		`func main() { s, _ := handle("x"); println(s) }`,
	), []string{"__gx_err", "!= nil", "return \"\", "}, []string{"?"}},
}

// compactGo 只去掉代码排版空格，保留字符串字面量内部内容，
// 避免把 emit 的空格差异误判成推断错误。
func compactGo(s string) string {
	var b strings.Builder
	var quote byte
	escaped := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			b.WriteByte(c)
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' && quote != '`' {
				escaped = true
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' || c == '`' {
			quote = c
			b.WriteByte(c)
			continue
		}
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func TestSpecInference(t *testing.T) {
	for _, tc := range inferenceCases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			res, err := compiler.Compile("spec.gx", tc.src)
			if err != nil {
				t.Fatalf("转译失败: %v", err)
			}
			if res == nil {
				t.Fatal("转译结果为空")
			}
			goSrc := res.GoSource
			compact := compactGo(goSrc)
			for _, want := range tc.want {
				if !strings.Contains(compact, compactGo(want)) {
					t.Errorf("产物缺少 %q\n--- Go ---\n%s", want, goSrc)
				}
			}
			for _, bad := range tc.not {
				if strings.Contains(compact, compactGo(bad)) {
					t.Errorf("产物残留 GX 语法 %q\n--- Go ---\n%s", bad, goSrc)
				}
			}
		})
	}
}
