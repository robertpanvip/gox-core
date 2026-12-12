package frontast

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// 构造点显式 sig 字段值三档字节对拍（对齐 compiler.buildSignalFieldValue）：
//   - 透传：值本身是 sig 变量裸标识符 x → 直接传 getter（不包）；
//   - 派生：值含 sig 读的表达式 → Signal.Computed(func() T { return E })，E 里
//     sig 读补 ()；
//   - 独立值：字面量 / 裸变量 / 普通调用 → Signal.New(E)。
// 值本身已是 Signal.New/Computed → 幂等跳过。改写用叶子序列（parser 把 T{...}
// 拆成散叶子），首值叶 setText + 其余 Dropped，标记 CallConverted 防 lowerSig 二次补。
var sigComputedCases = []struct{ name, src string }{
	{"c-field-new", "package main\ntype P struct { sig a int; sig b int }\nfunc main() { p := P{a: 1, b: 2, }; _ = p }\n"},
	{"c-lit-new", "package main\ntype P struct { sig a int }\nfunc main() { p := P{a: 1, }; _ = p }\n"},
	{"c-var-new", "package main\ntype P struct { sig a int }\nfunc main() { x := 3; p := P{a: x, }; _, _ = p, x }\n"},
	{"c-pass", "package main\ntype P struct { sig a int }\nfunc main() { sig x = 1; p := P{a: x, }; _, _ = p, x }\n"},
	{"c-derived-mul", "package main\ntype P struct { sig total int }\nfunc main() { sig n = 5; p := P{total: n * 2, }; _, _ = p, n }\n"},
	{"c-derived-add", "package main\ntype P struct { sig total int }\nfunc main() { sig a = 1; sig b = 2; p := P{total: a + b, }; _, _, _ = p, a, b }\n"},
	{"c-derived-minus", "package main\ntype P struct { sig total int }\nfunc main() { sig n = 10; p := P{total: n - 1, }; _, _ = p, n }\n"},
	{"c-derived-concat", "package main\ntype P struct { sig label string }\nfunc main() { p := P{label: \"x\" + \"y\", }; _ = p }\n"},
	{"c-two-fields-derived", "package main\ntype P struct { sig a int; sig b int }\nfunc main() { sig x = 1; p := P{a: x + 1, b: x + 2, }; _, _ = p, x }\n"},
	{"c-nested-call", "package main\ntype P struct { sig total int }\nfunc f(x int) int { return x }\nfunc main() { sig n = 5; p := P{total: f(n), }; _, _ = p, n }\n"},
	// sig 字段 selector 读：透传档（p.a 裸 getter，不补 ()）。
	{"c-sigfield-passthrough", "package main\ntype P struct { sig a string }\ntype Q struct { sig v string }\nfunc main() { p := P{a: \"x\"}; q := Q{v: p.a}; _, _ = p, q }\n"},
	// sig 字段 selector 派生档：p.a + p.b → Signal.Computed，两字段读都补 ()。
	{"c-sigfield-derived", "package main\ntype P struct { sig a string; sig b string }\ntype Q struct { sig v string }\nfunc main() { p := P{a: \"x\", b: \"y\"}; q := Q{v: p.a + p.b}; _, _ = p, q }\n"},
}

func TestSigComputedRoundTrip(t *testing.T) {
	for _, c := range sigComputedCases {
		t.Run(c.name, func(t *testing.T) {
			if got := Print(Parse(c.src)); got != c.src {
				t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
		})
	}
}

func TestSigComputedLowerParity(t *testing.T) {
	for _, c := range sigComputedCases {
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
