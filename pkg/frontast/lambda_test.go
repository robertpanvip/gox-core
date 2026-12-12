package frontast

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// 字节对拍用例：箭头 lambda 展开为 func 字面量与 compiler.Compile 一致。
// 已知边界：匿名对象体 `() => { x: 1 }` 的 struct 转换（objectlit 字段类型推断）。
var lambdaParityCases = []struct {
	name string
	src  string
}{
	{"simple", "package main\nfunc f() {\n    g := x => x + 1\n    _ = g\n}\n"},
	{"params", "package main\nfunc f() {\n    g := (x, y int) => x + y\n    _ = g\n}\n"},
	{"zero", "package main\nfunc f() {\n    g := () => 42\n    _ = g\n}\n"},
	{"string", "package main\nfunc f() {\n    g := s => s + \"!\"\n    _ = g\n}\n"},
	{"explicit", "package main\nfunc f() {\n    g := (x int|string) => x\n    _ = g\n}\n"},
	{"block", "package main\nfunc f() {\n    g := (x int) => { println(x) }\n    _ = g\n}\n"},
	{"compare", "package main\nfunc f() { g := x => x > 0; _ = g }\n"},
	{"len", "package main\nfunc f() { g := s => len(s); _ = g }\n"},
	{"voidcall", "package main\nfunc f() { g := () => println(1); _ = g }\n"},
	{"map", "package main\n\nfunc f() { xs := []int{1,2,3}; ys := xs.map(x => x + 1); _ = ys }\n"},
	{"filter", "package main\n\nfunc f() { xs := []int{1,2,3}; ys := xs.filter(x => x > 1); _ = ys }\n"},
	{"foreach", "package main\n\nfunc f() { xs := []int{1,2}; xs.forEach(x => println(x)) }\n"},
	{"nested", "package main\n\nfunc f() { g := x => y => x + y; _ = g }\n"},
	{"pub", "package main\n\npub func F() { g := x => x + 1; _ = g }\n"},
	{"sig", "package main\n\nsig n = 0\nfunc f() { g := x => x + n; _ = g }\n"},
	{"selector-body", "package main\ntype P struct { pub X int }\nfunc f(p P) { g := () => p.x; _ = g }\n"},
	{"multiline", "package main\n\nfunc f() { g := x => x +\n 1; _ = g }\n"},
}

func TestLambdaRoundTrip(t *testing.T) {
	for _, c := range lambdaParityCases {
		t.Run(c.name, func(t *testing.T) {
			if got := Print(Parse(c.src)); got != c.src {
				t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
		})
	}
}

// TestLambdaNodeStructure 确认 lambda 建成语义节点（参数/body/block 语义正确）。
func TestLambdaNodeStructure(t *testing.T) {
	cases := []struct {
		src    string
		params []LambdaParamInfo
		body   string
		block  bool
	}{
		{"package main\nfunc f() { g := x => x + 1 }\n", []LambdaParamInfo{{Name: "x"}}, "x+1", false},
		{"package main\nfunc f() { g := (x, y int) => x + y }\n", []LambdaParamInfo{{Name: "x"}, {Name: "y", TypeText: "int"}}, "x+y", false},
		{"package main\nfunc f() { g := (x int) => { println(x) } }\n", []LambdaParamInfo{{Name: "x", TypeText: "int"}}, "{println(x)}", true},
	}
	for _, c := range cases {
		root := Parse(c.src)
		found := false
		walk(root, func(n *Node) bool {
			if n.Kind != NLambda {
				return true
			}
			found = true
			if len(n.LambdaParams) != len(c.params) {
				t.Errorf("参数数=%d want %d", len(n.LambdaParams), len(c.params))
			} else {
				for i, p := range n.LambdaParams {
					if p.Name != c.params[i].Name || p.TypeText != c.params[i].TypeText {
						t.Errorf("params[%d]=%+v want %+v", i, p, c.params[i])
					}
				}
			}
			if n.LambdaBody != c.body {
				t.Errorf("body=%q want %q", n.LambdaBody, c.body)
			}
			if n.LambdaBlock != c.block {
				t.Errorf("block=%v want %v", n.LambdaBlock, c.block)
			}
			return true
		})
		if !found {
			t.Errorf("未建立 NLambda 节点: %q", c.src)
		}
	}
}

func TestLambdaLowerParity(t *testing.T) {
	for _, c := range lambdaParityCases {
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

// TestLambdaExpands 断言 lambda 确实展开为 func 字面量（不是透传）。
func TestLambdaExpands(t *testing.T) {
	src := "package main\nfunc f() { g := x => x + 1; _ = g }\n"
	out := Print(Lower(Parse(src)))
	if !strings.Contains(out, "func(x int) int {return x + 1}") {
		t.Errorf("lambda 未正确展开: %q", out)
	}
	if strings.Contains(out, "=>") {
		t.Errorf("箭头残留: %q", out)
	}
	// 嵌套 lambda 两层都展开。
	src2 := "package main\nfunc f() { g := x => y => x + y; _ = g }\n"
	out2 := Print(Lower(Parse(src2)))
	if strings.Count(out2, "func(") != 2 {
		t.Errorf("嵌套 lambda 展开层数错误: %q", out2)
	}
}
