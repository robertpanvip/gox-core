package frontast

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// 函数参数默认值字节对拍（对应 compiler.collectDefaults + stripDefaults + expandDefaults）。
// 声明处 `= expr` 剥离（保留类型后空格），调用点按缺失的尾部参数位补默认值，
// 补值前按需加 ','。查表用标识符原始名（pub 只改 TextOverride）。
// 已知边界：方法 receiver（parser 既有边界）、实参位置的嵌套调用 `f(f())`
// （parser 把内层调用建成散叶子而非 NCall，walk 无法定位）、可变参数。
var defaultParamsCases = []struct {
	name string
	src  string
}{
	{"all-missing", "package main\nfunc f(a int = 1, b string = \"x\") int { return a }\nfunc main() { _ = f() }\n"},
	{"one-missing", "package main\nfunc f(a int = 1, b string = \"x\") int { return a }\nfunc main() { _ = f(5) }\n"},
	{"none-missing", "package main\nfunc f(a int = 1, b string = \"x\") int { return a }\nfunc main() { _ = f(5, \"y\") }\n"},
	{"pub", "package main\npub func G(a int = 3) int { return a }\nfunc main() { _ = G() }\n"},
	{"mixed-sig", "package main\ntype P struct { sig n int }\nfunc f(a int = 2) int { return a }\nfunc main() { x := 4; _ = f(x) }\n"},
	{"expr-default", "package main\nfunc f(a int = 1+2, b bool = true) int { return a }\nfunc main() { _ = f() }\n"},
	{"no-def-param", "package main\nfunc f(a int, b string = \"x\") int { return a }\nfunc main() { _ = f(5) }\n"},
	{"two-calls", "package main\nfunc f(a int = 1) int { return a }\nfunc main() { _ = f(); _ = f(9) }\n"},
	{"string-expr", "package main\nfunc f(a string = \"a\"+\"b\") string { return a }\nfunc main() { _ = f() }\n"},
	{"call-default", "package main\nfunc g() int { return 7 }\nfunc f(a int = g()) int { return a }\nfunc main() { _ = f() }\n"},
	{"three-partial", "package main\nfunc f(a int, b string = \"B\", c int = 3) int { return a }\nfunc main() { _ = f(1); _ = f(1, \"x\") }\n"},
	{"pub-call-pub", "package main\npub func G(a int = 5) int { return a }\npub func H() int { return G() }\nfunc main() { _ = H() }\n"},
	{"default-neg", "package main\nfunc f(a int = -1, b int = 0) int { return a }\nfunc main() { _ = f() }\n"},
	{"default-bool", "package main\nfunc f(v bool = false, s string = \"z\") bool { return v }\nfunc main() { _ = f() }\n"},
	{"two-defs-funcs", "package main\nfunc f(a int = 1) int { return a }\nfunc g(b string = \"x\") string { return b }\nfunc main() { _ = f(); _ = g() }\n"},
	{"expr-with-spaces", "package main\nfunc f(a int = 1 + 2) int { return a }\nfunc main() { _ = f() }\n"},
}

func TestDefaultParamsRoundTrip(t *testing.T) {
	for _, c := range defaultParamsCases {
		t.Run(c.name, func(t *testing.T) {
			if got := Print(Parse(c.src)); got != c.src {
				t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
		})
	}
}

func TestDefaultParamsLowerParity(t *testing.T) {
	for _, c := range defaultParamsCases {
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

// TestDefaultParamsDowngrades 断言声明默认值剥离、调用点补齐。
func TestDefaultParamsDowngrades(t *testing.T) {
	src := "package main\nfunc f(a int = 1, b string = \"x\") int { return a }\nfunc main() { _ = f() }\n"
	out := Print(Lower(Parse(src)))
	for _, want := range []string{"a int ", "b string ", "f(1,\"x\")"} {
		if !strings.Contains(out, want) {
			t.Errorf("期望含 %q，实际: %q", want, out)
		}
	}
	if strings.Contains(out, "= 1") || strings.Contains(out, "= \"x\"") {
		t.Errorf("声明默认值未剥离: %q", out)
	}
}
