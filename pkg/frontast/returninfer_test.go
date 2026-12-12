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
