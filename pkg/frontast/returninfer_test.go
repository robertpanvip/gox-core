package frontast

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// 字节对拍用例：函数返回类型推断（省略返回类型 → 从 return 补全）与 compiler.Compile 一致。
// 已知边界：多分支返回类型不一致、推断不出（编译器报 infer-return-mismatch/failed）、
// 复杂 Bindings 辅助推断（跨包/多级字段链）。
var returnInferParityCases = []struct {
	name string
	src  string
}{
	{"arith", "package main\nfunc add(x int, y int) { return x + y }\nfunc main() { _ = add(1,2) }\n"},
	{"string", "package main\nfunc greet(name string) { return \"hi \" + name }\n"},
	{"bool", "package main\nfunc gt(x, y int) { return x > y }\n"},
	{"literal", "package main\nfunc f() { return 42 }\n"},
	{"float", "package main\nfunc f() { return 1.5 }\n"},
	{"explicit", "package main\nfunc f() int { return 42 }\n"},
	{"multi", "package main\nfunc f() (int, error) { return 1, nil }\n"},
	{"void", "package main\nfunc f() { println(1) }\n"},
	{"two-return", "package main\nfunc f(x int) { if x > 0 { return 1 }; return 2 }\n"},
	{"pub", "package main\npub func Add(x int, y int) { return x + y }\n"},
	{"param-string", "package main\nfunc f(s string) { return s }\n"},
	{"param-int", "package main\nfunc f(n int) { return n }\n"},
	{"compare-eq", "package main\nfunc f(a, b string) { return a == b }\n"},
	{"bool-lit", "package main\nfunc f() { return true }\n"},
	{"nested-call", "package main\nfunc g() int { return 1 }\nfunc f() { return g() }\n"},
	{"with-sig", "package main\n\nsig n = 1\nfunc f() { return n }\n"},
}

func TestReturnInferRoundTrip(t *testing.T) {
	for _, c := range returnInferParityCases {
		t.Run(c.name, func(t *testing.T) {
			if got := Print(Parse(c.src)); got != c.src {
				t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
		})
	}
}

// TestReturnInferNodeStructure 确认省略返回类型的函数被标记，显式的不标记。
func TestReturnInferNodeStructure(t *testing.T) {
	cases := []struct {
		src  string
		want bool
	}{
		{"package main\nfunc f() { return 42 }\n", true},
		{"package main\nfunc f() int { return 42 }\n", false},
		{"package main\nfunc f() (int, error) { return 1, nil }\n", false},
	}
	for _, c := range cases {
		root := Parse(c.src)
		found := false
		walk(root, func(n *Node) bool {
			if n.Kind == NFunc && n.Name == "f" {
				found = true
				if n.FuncNeedsReturnInfer != c.want {
					t.Errorf("FuncNeedsReturnInfer=%v want %v (%q)", n.FuncNeedsReturnInfer, c.want, c.src)
				}
			}
			return true
		})
		if !found {
			t.Errorf("未找到函数 f: %q", c.src)
		}
	}
}

func TestReturnInferLowerParity(t *testing.T) {
	for _, c := range returnInferParityCases {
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

// TestReturnInferFillsType 断言返回类型确实被补全（不是透传）。
func TestReturnInferFillsType(t *testing.T) {
	src := "package main\nfunc add(x int, y int) { return x + y }\n"
	out := Print(Lower(Parse(src)))
	if !strings.Contains(out, "func add(x int, y int) int {") {
		t.Errorf("返回类型未补全: %q", out)
	}
	// 显式返回类型不应被改动（无重复插入）。
	src2 := "package main\nfunc f() int { return 42 }\n"
	out2 := Print(Lower(Parse(src2)))
	if strings.Contains(out2, "int int") {
		t.Errorf("显式返回类型被重复插入: %q", out2)
	}
}

// returnInferAuditCases 来自旧管线 funcreturninfer_test.go 全量压测中 unaligned 的用例，
// 覆盖多返回值、跨函数拓扑传播、递归排除、混合裸 return、嵌套 func、lambda 函数类型、
// 方法字段返回、带数字函数名等 compiler.transformFuncReturnInfer 的完整行为。
// oracle 统一为 compiler.Compile，要求 Print(Lower(Parse(src))) 字节一致。
var returnInferAuditCases = []struct {
	name string
	src  string
}{
	{"multi-values", "package main\nfunc pair() { return 1, \"a\" }\nfunc main() { _, _ = pair() }\n"},
	{"multi-branch-multi-values", "package main\nfunc pair(x bool) { if x { return 1, \"a\" }; return 2, \"b\" }\nfunc main() { _, _ = pair(true) }\n"},
	{"method-field", "package main\ntype P struct{ v int }\nfunc (p P) get() { return p.v }\nfunc main() { _ = P{1}.get() }\n"},
	{"method-samename-not-recursive", "package main\ntype EditorState struct{}\nfunc (s *EditorState) SetCharWidth(w float64) {}\nfunc SetCharWidth(w float64) { es.SetCharWidth(w) }\nvar es *EditorState\nfunc main() { SetCharWidth(7.2) }\n"},
	{"chained", "package main\nfunc a(x int) { return x + 1 }\nfunc b(x int) { return a(x) }\nfunc main() { _ = b(1) }\n"},
	{"recursive", "package main\nfunc fib(n int) { if n < 2 { return n }; return fib(n-1) + fib(n-2) }\nfunc main() { _ = fib(3) }\n"},
	{"mixed-bare-value", "package main\nfunc bad(x bool) { if x { return 1 }; return }\nfunc main() { bad(true) }\n"},
	{"nested-func-excluded", "package main\nfunc outer() { f := func() int { return 1 }; _ = f }\nfunc main() { outer() }\n"},
	{"return-lambda-getter", "package main\nfunc makeGetter() {\n\tsig n = 5\n\treturn () => n\n}\nfunc main() { _ = makeGetter() }\n"},
	{"return-lambda-param", "package main\nfunc makeInc() { return (x int) => x + 1 }\nfunc main() { _ = makeInc() }\n"},
	{"return-func-literal", "package main\nfunc makeInc() { return func(x int) int { return x + 1 } }\nfunc main() { _ = makeInc() }\n"},
	{"return-lambda-bool", "package main\nfunc mk() { return () => 1 > 2 }\nfunc main() { _ = mk() }\n"},
	{"multi-branch-lambda", "package main\nfunc mk(b bool) { if b { return () => 1 }; return () => 2 }\nfunc main() { _ = mk(true) }\n"},
	{"chain-b", "package main\nfunc b() { return a() }\nfunc a() { return 42 }\nfunc main() { _ = b() }\n"},
	{"chain-c", "package main\nfunc c() { return b() }\nfunc b() { return a() }\nfunc a() { return \"hi\" }\nfunc main() { _ = c() }\n"},
	{"chain-multi", "package main\nfunc inner() { return 1, \"x\" }\nfunc outer() { return inner() }\nfunc main() { _, _ = outer() }\n"},
	{"chain-inner-branch", "package main\nfunc inner(flag bool) { if flag { return 1 }; return 2 }\nfunc outer() { return inner(true) }\nfunc main() { _ = outer() }\n"},
	{"chain-diamond", "package main\nfunc d() { return b() + c() }\nfunc b() { return a() }\nfunc c() { return a() }\nfunc a() { return 2 }\nfunc main() { _ = d() }\n"},
	{"chain-recursive-callee", "package main\nfunc a(n int) { if n <= 1 { return 1 }; return n * a(n-1) }\nfunc b() { return a(3) }\nfunc main() { _ = b() }\n"},
	{"names-with-digits", "package main\nfunc f0() { return f1() }\nfunc f1() { return f2() }\nfunc f2() { return 42 }\nfunc main() { _ = f0() }\n"},
	{"recursive-digits", "package main\nfunc fib2(n int) { if n < 2 { return n }; return fib2(n-1) + fib2(n-2) }\nfunc main() { _ = fib2(3) }\n"},
}

func TestReturnInferAuditParity(t *testing.T) {
	for _, c := range returnInferAuditCases {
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
