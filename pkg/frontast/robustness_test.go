package frontast

import "testing"

// TestRoundTripGoGXFullSyntax 覆盖 Go/GX 全语法 + 假想未来语法的 round-trip 无损性。
// 这是"未来加新东西能否原样输出"的核心证据。
func TestRoundTripGoGXFullSyntax(t *testing.T) {
	cases := []struct{ name, src string }{
		{"包导入块-别名点空导入", "package p\nimport (\n\t\"fmt\"\n\talias \"x/y\"\n\t. \"dot/pkg\"\n\t_ \"blank/pkg\"\n)\n"},
		{"命名返回值+裸return", "package p\nfunc f() (x int, err error) { return }\n"},
		{"可变参数", "package p\nfunc f(a ...int) {}\n"},
		{"const iota块", "package p\nconst (\n\tA = iota\n\tB\n\tC\n)\n"},
		{"struct嵌入+tag", "package p\ntype T struct {\n\tio.Reader\n\tX int `json:\"x\"`\n}\n"},
		{"interface类型集", "package p\ntype C interface { ~int | ~string }\n"},
		{"泛型类型+函数", "package p\ntype List[T any] struct { V T }\nfunc Map[T, U any](s []T, f func(T) U) []U { return nil }\n"},
		{"泛型实例化", "package p\nfunc f() { x := List[int]{}; _ = x }\n"},
		{"for三段空", "package p\nfunc f() { for ;; { break } }\n"},
		{"range over int", "package p\nfunc f() { for i := range 10 { _ = i } }\n"},
		{"range无变量", "package p\nfunc f() { for range xs { } }\n"},
		{"type switch", "package p\nfunc f(x any) { switch v := x.(type) { case int: _ = v; default: } }\n"},
		{"select", "package p\nfunc f(ch chan int) { select { case v := <-ch: _ = v; case ch <- 1: default: } }\n"},
		{"label+goto", "package p\nfunc f() { L: for { break L }; goto L }\n"},
		{"defer+go", "package p\nfunc f() { defer g(); go h() }\n"},
		{"复数+十六进制浮点", "package p\nvar x = 1i + 0x1p-2\n"},
		{"位运算&^与移位", "package p\nfunc f(a, b int) int { return a&^b << 2 }\n"},
		{"全切片a[1:2:3]", "package p\nfunc f(a []int) []int { return a[1:2:3] }\n"},
		{"方法表达式T.M", "package p\ntype T struct{}\nfunc (T) M() {}\nvar f = T.M\n"},
		{"通道方向+收发", "package p\nfunc f(ch chan<- int, rc <-chan int) { ch <- 1; _ = <-rc }\n"},
		{"内置minmaxclear", "package p\nfunc f() { _ = min(1,2); _ = max(1,2); clear(m) }\n"},
		{"空语句与分号", "package p\nfunc f(){ ; a(); ; }\n"},
		{"raw字符串跨行", "package p\nvar s = `line1\nline2`\n"},
		{"注释混排", "// doc\npackage p // inline\n/* block */\nfunc f(){ /* x */ }\n"},
		{"嵌套复合字面量", "package p\nvar x = []struct{A int}{{1},{2}}\n"},
		{"fallthrough", "package p\nfunc f(x int){ switch x { case 1: fallthrough; case 2: } }\n"},
		{"GX-sig", "package p\nsig count = 0\nfunc f(){ count = 1 }\n"},
		{"GX-箭头lambda", "package p\nvar f = (x int) => x + 1\n"},
		{"GX-is守卫", "package p\nfunc f(x any){ if v is int { _ = v } }\n"},
		{"GX-错误传播", "package p\nfunc f(){ x := g()?; _ = x }\n"},
		{"GX-enum", "package p\nenum Color { Red; Green = 2; Blue }\n"},
		{"GX-对象解构", "package p\nfunc f(){ { a, b } := o; _, _ = a, b }\n"},
		{"假想新语法-未知符号", "package p\nfunc f(){ #![feature(x)]\n x := @magic(y) ?? z\n for await (item of stream) { use item }\n}\n"},
		{"假想新语法-新运算符", "package p\nvar x = a <~> b |> c\n"},
		{"假想新语法-新关键字", "package p\nspawn worker { yield 1 }\n"},
	}
	for _, c := range cases {
		root := Parse(c.src)
		if got := Print(root); got != c.src {
			t.Errorf("[%s] 有损\n want=%q\n  got=%q", c.name, c.src, got)
		}
	}
}
