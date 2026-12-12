package frontast

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// 字节对拍用例：objectlit 省略类型元素补全与 compiler.Compile 一致。
// 已知边界：字段默认值/genD mask（未迁移）、lambda 体内类型/字段引用改写（lambda 未迁移）、
// 嵌套 struct 字段路径校验（编译器报错）。
var objectlitParityCases = []struct {
	name string
	src  string
}{
	{"named-struct", "package main\ntype Style struct { Border int; Color string }\nfunc f() { s := Style{Border: 9, Color: \"r\"}; _ = s }\n"},
	{"bare-object", "package main\ntype Style struct { Border int; Color string }\nfunc f() { s := Style{Border: 9}; _ = s }\n"},
	{"nested-slice", "package main\ntype P struct { X int }\nfunc f() { ps := []P{{X:1},{X:2}}; _ = ps }\n"},
	{"nested-one", "package main\ntype P struct { X int }\nfunc f() { ps := []P{{X:1}}; _ = ps }\n"},
	{"empty", "package main\ntype Style struct { Border int }\nfunc f() { s := Style{}; _ = s }\n"},
	{"nested-values", "package main\ntype P struct { X int }\nfunc f() { ps := []P{{1},{2}}; _ = ps }\n"},
	{"three", "package main\ntype P struct { X int }\nfunc f() { ps := []P{{X:1},{X:2},{X:3}}; _ = ps }\n"},
	{"obj-coll", "package main\ntype P struct { X int }\nfunc f() { ps := []P{{X:1},{X:2}}; n := ps.len(); _ = n }\n"},
	{"mixed-elems", "package main\ntype P struct { X int }\nfunc f() { ps := []P{{X:1}, P{X:2}}; _ = ps }\n"},
}

func TestObjectLitRoundTrip(t *testing.T) {
	for _, c := range objectlitParityCases {
		t.Run(c.name, func(t *testing.T) {
			if got := Print(Parse(c.src)); got != c.src {
				t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
		})
	}
}

func TestObjectLitLowerParity(t *testing.T) {
	for _, c := range objectlitParityCases {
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

func TestObjectLitFillsOmittedType(t *testing.T) {
	src := "package main\ntype P struct { X int }\nfunc f() { ps := []P{{X:1}}; _ = ps }\n"
	out := Print(Lower(Parse(src)))
	if !strings.Contains(out, "[]p_P{p_P{p_X:1}}") {
		t.Errorf("省略类型未补全: %q", out)
	}
	// 无字段值元素不补。
	src2 := "package main\ntype P struct { X int }\nfunc f() { ps := []P{{1}}; _ = ps }\n"
	out2 := Print(Lower(Parse(src2)))
	if strings.Contains(out2, "p_P{1}") {
		t.Errorf("无字段值元素不应补类型: %q", out2)
	}
}
