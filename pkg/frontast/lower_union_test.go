package frontast

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// TestLowerUnionParity 对拍：新管线（Parse→Lower→Print）产物必须与现有 compiler.Compile
// 逐字节一致。覆盖 union 的擦除（参数/返回值/var）与函数参数守卫注入（单参/多参/共享类型）。
// unionAuditCases 来自旧管线 union 相关测试全量压测中 unaligned 的用例，
// oracle 统一为 compiler.Compile，要求字节一致。
var unionAuditCases = []struct {
	name string
	src  string
}{
	{"alias-simple", "package main\ntype Num = int | float64\n"},
	{"alias-composite", "package main\ntype Num = int | float64 | pkg.Type | []byte | *T\nfunc main() {}\n"},
	{"var-block", "package main\nvar (\n    a int | string\n    b bool | int\n)\nfunc main() {}\n"},
	{"alias-generic", "package main\ntype Box[T any] = T | int\nfunc g[T any](v T | string) {}\nfunc main() {}\n"},
	{"method-param", "package main\ntype S struct{}\nfunc (s S) m(v int | string) {}\nfunc main() {}\n"},
	{"anon-func", "package main\nfunc main() {\n    f := func(v int | string) {}\n    _ = f\n}\n"},
	{"alias-e2e", "package main\n\ntype Num = int | float64\n\ntype Box struct {\n    value int | string\n}\n\nfunc main() {\n    var n Num = 3.5\n    _ = n\n}\n"},
	{"guard-not-locals", "package main\ntype Num = int | string\nfunc f() { var x int | string; _ = x }\n"},
	{"qualified-composite", "package main\nimport \"fmt\"\nfunc a(v fmt.Stringer | int) {}\nfunc b(v []int | string) {}\nfunc c(v *int | *string) {}\nfunc d(v map[string]int | int) {}\nfunc e(v Box[int] | Box[string]) {}\n"},
	{"grouped-decl", "package main\nvar (\n a int | string\n b bool\n c float64 | int\n)\n"},
	{"guard-gen-valid", "package main\nfunc f(a int | string, b bool | int) {}\nfunc g(v []int | map[string]int) {}\n"},
	{"generic-alias", "package main\ntype Result[T any] = T | error\nfunc main() {}\n"},
	{"generic-func-param", "package main\ntype Box[T any] struct { v T }\nfunc unwrap[T any](b Box[T] | string) {}\nfunc main() {}\n"},
	{"anon-union-guard", "package main\nfunc main() { f := func(v int|string) { println(v) }; f(1) }\n"},
}

func TestUnionAuditParity(t *testing.T) {
	for _, c := range unionAuditCases {
		t.Run(c.name, func(t *testing.T) {
			res, err := compiler.Compile(c.name+".gx", c.src)
			if err != nil {
				t.Fatalf("compiler.Compile 失败: %v", err)
			}
			got := Print(Lower(Parse(c.src)))
			if got != res.GoSource {
				t.Errorf("union 审计对拍不一致\n--- got ---\n%q\n--- want ---\n%q", got, res.GoSource)
			}
		})
	}
}

func TestLowerUnionParity(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			"param",
			"package main\n\nfunc Show(x string|int) {\n    println(x)\n}\n",
		},
		{
			"param2",
			"package main\n\nfunc Show(x string|int, y bool|float64) {\n    println(x)\n}\n",
		},
		{
			"multi",
			"package main\n\nfunc Show(a, b string|int) {\n    println(a)\n}\n",
		},
		{
			"ret",
			"package main\n\nfunc Show() string|int {\n    return 1\n}\n",
		},
		{
			"var",
			"package main\n\nvar x string|int\n",
		},
		{
			"nounion",
			"package main\n\nfunc Show(x int) {\n    println(x)\n}\n",
		},
		{
			// pub + union：pub 消除（留前导空格）、函数名不降级，panic 用原始名 Show。
			"pubunion",
			"package main\n\npub func Show(x string|int) {\n    println(x)\n}\n",
		},
		{
			// sig + union：函数降为 p_Show，但 panic 用原始名 Show；sig 读调用化 n() 生效。
			"sigunion",
			"package main\n\nsig n = 1\n\nfunc Show(x string|int) {\n    println(n)\n}\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := Parse(c.src)
			got := Print(Lower(root))
			wantRes, err := compiler.Compile(c.name+".gx", c.src)
			if err != nil {
				t.Fatalf("compiler.Compile 失败: %v", err)
			}
			if got != wantRes.GoSource {
				t.Errorf("union 对拍不一致\n--- frontast got ---\n%q\n--- compiler want ---\n%q", got, wantRes.GoSource)
			}
		})
	}
}
