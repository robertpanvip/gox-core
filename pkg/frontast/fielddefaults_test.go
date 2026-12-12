package frontast

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// field defaults 字节对拍：struct 字段默认值收集/剥离 + 具名字面量补全 +
// applyDefaults bitmask，与 compiler.Compile 产物一致。
// 已知边界：裸对象字面量（JSX 路径）、指针期望类型 &、泛型 struct、跨文件契约、
// Computed 派生档与 sig 变量透传档（见 signal fields 边界）。
var fieldDefaultsParityCases = []struct {
	name string
	src  string
}{
	{"inline-trailing-comma", "package main\ntype Style struct { a string = \"A\"; b string = \"B\" }\nfunc f(p Style) int { return 1 }\nfunc main() { _ = f(Style{a: \"1\",}) }\n"},
	{"empty-lit", "package main\ntype Style struct { a string = \"A\"; b string = \"B\" }\nfunc f(p Style) int { return 1 }\nfunc main() { _ = f(Style{}) }\n"},
	{"multi-missing", "package main\ntype Style struct { a string = \"A\"; b string = \"B\"; c int = 3 }\nfunc f(p Style) int { return 1 }\nfunc main() { _ = f(Style{b: \"X\",}) }\n"},
	{"sig-default", "package main\ntype P struct { sig name string = \"n\"; count int = 3 }\nfunc f(p P) int { return 1 }\nfunc main() { _ = f(P{}) }\n"},
	{"sig-zero", "package main\ntype P struct { sig name string; sig count int }\nfunc f(p P) int { return 1 }\nfunc main() { _ = f(P{}) }\n"},
	{"genD", "package main\ntype P struct { a string = \"A\"; b string = \"B\"; c string = \"C\"; d string = \"D\"; e string = \"E\"; f string = \"F\" }\nfunc f(p P) int { return 1 }\nfunc main() { _ = f(P{a: \"1\",}) }\n"},
	{"no-defaults", "package main\ntype P struct { a string; b int }\nfunc f(p P) int { return 1 }\nfunc main() { _ = f(P{a: \"1\",}) }\n"},
	{"required-missing", "package main\ntype P struct { title string; width string = \"200\" }\nfunc f(p P) int { return 1 }\nfunc main() { _ = f(P{}) }\n"},
	{"multiline", "package main\ntype Style struct {\n\ta string = \"A\"\n\tb int = 3\n}\nfunc f(p Style) int { return 1 }\nfunc main() {\n\t_ = f(Style{a: \"1\",})\n}\n"},
	{"pub-struct", "package main\npub type Style struct { a string = \"A\"; b string = \"B\" }\npub func F(p Style) int { return 1 }\nfunc main() { _ = F(Style{a: \"1\",}) }\n"},
	{"two-calls", "package main\ntype Style struct { a string = \"A\"; b string = \"B\" }\nfunc f(p Style) int { return 1 }\nfunc main() { _ = f(Style{}); _ = f(Style{b: \"X\",}) }\n"},
	{"no-trailing-comma", "package main\ntype Style struct { a string = \"A\"; b string = \"B\" }\nfunc f(p Style) int { return 1 }\nfunc main() { _ = f(Style{a: \"1\"}) }\n"},
	{"explicit-empty", "package main\ntype Style struct { a string = \"A\"; b string = \"B\" }\nfunc f(p Style) int { return 1 }\nfunc main() { _ = f(Style{a: \"\",}) }\n"},
	{"mask-bits", "package main\ntype P struct { a string = \"A\"; b string = \"B\"; c string = \"C\"; d string = \"D\"; e string = \"E\"; f string = \"F\" }\nfunc f(p P) int { return 1 }\nfunc main() { _ = f(P{b: \"X\", d: \"Y\",}) }\n"},
	{"genD-all-missing", "package main\ntype P struct { a string = \"A\"; b string = \"B\"; c string = \"C\"; d string = \"D\"; e string = \"E\"; f string = \"F\" }\nfunc f(p P) int { return 1 }\nfunc main() { _ = f(P{}) }\n"},
	{"mixed-sig-genD", "package main\ntype P struct { sig name string = \"n\"; a string = \"A\"; b string = \"B\"; c string = \"C\"; d string = \"D\"; e string = \"E\"; f string = \"F\" }\nfunc f(p P) int { return 1 }\nfunc main() { _ = f(P{name: \"x\", a: \"1\",}) }\n"},
	{"comment-field", "package main\ntype Style struct { a string = \"A\" // hi\n b string = \"B\" }\nfunc f(p Style) int { return 1 }\nfunc main() { _ = f(Style{}) }\n"},
	{"nested-type", "package main\ntype Inner struct { x int = 1; y int = 2 }\ntype Outer struct { in Inner; z int = 3 }\nfunc f(p Outer) int { return 1 }\nfunc main() { _ = f(Outer{}) }\n"},
	{"selector-arg", "package main\ntype Style struct { a string = \"A\"; b string = \"B\" }\nfunc f(p Style) int { return 1 }\nfunc main() { var s Style; _ = s; _ = f(Style{a: \"1\",}) }\n"},
	// bool 字面量默认值：`true`/`false` 词法上是 Ident，曾被 parseStructBody 误当新字段。
	{"bool-true", "package main\ntype P struct { flag bool = true }\nfunc f(p P) int { return 1 }\nfunc main() { _ = f(P{}) }\n"},
	{"bool-false", "package main\ntype P struct { flag bool = false }\nfunc f(p P) int { return 1 }\nfunc main() { _ = f(P{}) }\n"},
	{"bool-mixed", "package main\ntype P struct { a int = 1; flag bool = true }\nfunc f(p P) int { return 1 }\nfunc main() { _ = f(P{}) }\n"},
	// 指针期望类型 *T：具名字面量被 genD 包裹后，取址须放最外层 → &genDT(T{...}, mask)。
	{"gend-ptr", "package main\ntype Style struct { a string = \"A\"; b string = \"B\"; c string = \"C\"; d string = \"D\"; e string = \"E\"; f string = \"F\" }\nfunc C(props *Style) int { return 1 }\nfunc main() { _ = C(Style{a: \"1\"}) }\n"},
}

func TestFieldDefaultsRoundTrip(t *testing.T) {
	for _, c := range fieldDefaultsParityCases {
		t.Run(c.name, func(t *testing.T) {
			if got := Print(Parse(c.src)); got != c.src {
				t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
		})
	}
}

func TestFieldDefaultsLowerParity(t *testing.T) {
	for _, c := range fieldDefaultsParityCases {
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

// TestFieldDefaultsDowngrades 断言声明默认值已剥离、缺失字段已补全、genD 已注入。
func TestFieldDefaultsDowngrades(t *testing.T) {
	src := "package main\ntype Style struct { a string = \"A\"; b string = \"B\" }\nfunc f(p Style) int { return 1 }\nfunc main() { _ = f(Style{}) }\n"
	out := Print(Lower(Parse(src)))
	for _, want := range []string{"a string", "b string", "a:\"A\"", "b:\"B\""} {
		if !strings.Contains(out, want) {
			t.Errorf("期望含 %q，实际: %q", want, out)
		}
	}
	if strings.Contains(out, "= \"A\"") || strings.Contains(out, "= \"B\"") {
		t.Errorf("声明默认值未剥离: %q", out)
	}
}

func TestFieldDefaultsGenD(t *testing.T) {
	src := "package main\ntype P struct { a string = \"A\"; b string = \"B\"; c string = \"C\"; d string = \"D\"; e string = \"E\"; f string = \"F\" }\nfunc f(p P) int { return 1 }\nfunc main() { _ = f(P{b: \"X\",}) }\n"
	out := Print(Lower(Parse(src)))
	for _, want := range []string{"func genDP(a p_P, assigned uint64) p_P", "genDP(p_P{b: \"X\",},2)", "uint64(1)<<1"} {
		if !strings.Contains(out, want) {
			t.Errorf("期望含 %q，实际: %q", want, out)
		}
	}
	if strings.Contains(out, "b:\"B\"") {
		t.Errorf("genD 路径不应在调用点内联普通默认值: %q", out)
	}
}

// 显式 sig 字段值包装（signal fields 的构造点语义，与编译器的三档判定一致）。
var explicitSigValueCases = []struct {
	name string
	src  string
}{
	{"literal", "package main\ntype P struct { sig name string; a string = \"A\" }\nfunc f(p P) int { return 1 }\nfunc main() { _ = f(P{name: \"x\",}) }\n"},
	{"var", "package main\ntype P struct { sig name string; a string = \"A\" }\nfunc f(p P) int { return 1 }\nfunc main() { v := \"z\"; _ = f(P{name: v,}) }\n"},
	{"call", "package main\ntype P struct { sig name string; a string = \"A\" }\nfunc f(p P) int { return 1 }\nfunc g() string { return \"y\" }\nfunc main() { _ = f(P{name: g(),}) }\n"},
	{"plain-field-no-sig", "package main\ntype Q struct { sig s string }\ntype P struct { name string; a string = \"A\" }\nfunc f(p P) int { return 1 }\nfunc main() { _ = f(P{name: \"x\",}) }\n"},
	{"two-sig-fields", "package main\ntype P struct { sig name string; sig count int; a string = \"A\" }\nfunc f(p P) int { return 1 }\nfunc main() { _ = f(P{name: \"x\", count: 5,}) }\n"},
}

func TestExplicitSigValueParity(t *testing.T) {
	for _, c := range explicitSigValueCases {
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
