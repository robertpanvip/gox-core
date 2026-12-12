package frontast

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// sigfieldTypeCases 是旧管线审计中 sig 字段读接收者类型判别的用例。
// 核心规则（对齐 compiler.signalFieldTable）：只按 receiver 真实类型 + 字段表判定，
// 不做字段名全局猜测——同名普通字段不加 ()。
var sigfieldTypeCases = []struct {
	name string
	src  string
}{
	{"recv-type", "package main\ntype Box struct { sig value int }\ntype Other struct { value int }\nfunc main() {\n    b := Box{value: 1}\n    o := Other{value: 2}\n    println(b.value, o.value)\n}\n"},
	{"composite-snapshot", "package main\ntype Inner struct { sig v string }\ntype Outer struct { sig inner Inner; sig other string }\nfunc main() {\n\tsig n = \"x\"\n\tp := Outer{inner: Inner{v: n}, other: n}\n\t_ = p\n}\n"},
	{"struct-field-key", "package main\ntype P struct { x int }\nsig x = 9\nfunc f() P { return P{x: 1} }\n"},
	{"map-key-is-expr", "package main\nsig n = 1\nfunc f() { m := map[int]int{n: 2}; _ = m }\n"},
	{"param-shadow", "package main\nsig count = 0\nfunc f(count int) int { return count }\n"},
	{"param-shadow-expr", "package main\nsig count = 0\nfunc getCount(count int) int { return count + 1 }\n"},
	{"slice-elem-field", "package main\ntype Item struct { sig title string }\ntype Row struct { title string }\nfunc main() {\n\trows := []Row{{title: \"t\"}}\n\t_ = rows[0].title\n}\n"},
}

// TestSigfieldTypeRoundTrip 验证解析无损。
func TestSigfieldTypeRoundTrip(t *testing.T) {
	for _, c := range sigfieldTypeCases {
		if got := Print(Parse(c.src)); got != c.src {
			t.Errorf("%s round-trip 不一致\n got: %q\nwant: %q", c.name, got, c.src)
		}
	}
}

// TestSigfieldTypeParity 对拍：sig 字段读按接收者类型判别 + 复合字面量值快照档。
func TestSigfieldTypeParity(t *testing.T) {
	for _, c := range sigfieldTypeCases {
		t.Run(c.name, func(t *testing.T) {
			got := Print(Lower(Parse(c.src)))
			wantRes, err := compiler.Compile(c.name+".gx", c.src)
			if err != nil {
				t.Fatalf("compiler.Compile 失败: %v", err)
			}
			if got != wantRes.GoSource {
				t.Errorf("sig 字段类型判别对拍不一致\n--- frontast got ---\n%q\n--- compiler want ---\n%q", got, wantRes.GoSource)
			}
		})
	}
}
