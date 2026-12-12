package frontast

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// 字节对拍用例：let 声明降级（对应 compiler.transformLetDecls）
// 与带类型 sig 声明的历史产物分支（对应 compiler.rewriteSignalsByTree）。
var letSigCases = []struct {
	name string
	src  string
}{
	// let：无类型 → name := expr；带类型 → var name T = expr。
	{"let-decl", "package main\n\nlet n = 1\nfunc f() int { return n }\n"},
	{"let-typed", "package main\n\nlet n int = 1\nfunc f() int { return n }\n"},
	{"let-str", "package main\n\nlet s string = \"hi\"\nfunc f() string { return s }\n"},
	{"let-in-body", "package main\n\nfunc f() int {\n    let x = 42\n    return x\n}\n"},
	{"let-body-typed", "package main\n\nfunc f() int {\n    let x int = 42\n    return x\n}\n"},
	{"let-multi", "package main\n\nfunc f() int {\n    let a = 1\n    let b = 2\n    return a + b\n}\n"},
	{"let-with-sig", "package main\n\nsig count = 1\nfunc f() int {\n    let x = 42\n    count = count + x\n    return count\n}\n"},
	{"let-expr", "package main\n\nlet n = 1 + 2 * 3\nfunc f() int { return n }\n"},
	// 带类型 sig：`var n any int = expr`（不注入 Signal import、不 Signal.New），读仍调用化。
	{"typed-sig-int", "package main\n\nsig n int = 1\nfunc f() int { return n }\n"},
	{"typed-sig-str", "package main\n\nsig name string = \"x\"\nfunc f() string { return name }\n"},
	{"typed-sig-noinit", "package main\n\nsig n int\nfunc f() int { return n }\n"},
	{"typed-sig-jsx", "package main\n\nsig count int = 1\nfunc View() string { return <div>{count}</div> }\n"},
}

func TestLetSigRoundTrip(t *testing.T) {
	for _, c := range letSigCases {
		t.Run(c.name, func(t *testing.T) {
			if got := Print(Parse(c.src)); got != c.src {
				t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
		})
	}
}

func TestLetSigLowerParity(t *testing.T) {
	for _, c := range letSigCases {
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

// TestLetDowngrades 断言 let 确实降级（无类型 → :=，带类型 → var）。
func TestLetDowngrades(t *testing.T) {
	if out := Print(Lower(Parse("package main\n\nlet n = 1\n"))); !strings.Contains(out, "n := 1") {
		t.Errorf("无类型 let 未降级为 :=: %q", out)
	}
	if out := Print(Lower(Parse("package main\n\nlet n int = 1\n"))); !strings.Contains(out, "var n int = 1") {
		t.Errorf("带类型 let 未降级为 var: %q", out)
	}
}

// TestTypedSigAnyBranch 断言带类型 sig 走 var any 分支：不注入 Signal import、类型是 any。
func TestTypedSigAnyBranch(t *testing.T) {
	out := Print(Lower(Parse("package main\n\nsig n int = 1\nfunc f() int { return n }\n")))
	if !strings.Contains(out, "var n any int = 1") {
		t.Errorf("带类型 sig 未走 var any 分支: %q", out)
	}
	if strings.Contains(out, "runtime/signal") {
		t.Errorf("带类型 sig 不应注入 Signal import: %q", out)
	}
}
