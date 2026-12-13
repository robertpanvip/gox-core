package frontast

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/syntax"
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// TestDiagnoseSignalDeepWrite 验证 AST 侧 signal-deep-write 诊断与 compiler
// 三档消息逐字对齐，且不误报 sig 直接写 / 非 sig 字段 / 只读 / 遮蔽场景。
func TestDiagnoseSignalDeepWrite(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want bool // 是否应报 signal-deep-write
	}{
		{"nested", "package main\ntype Inner struct{ n int }\ntype Outer struct{ h Inner }\nfunc main(){ sig o = Outer{}; o.h.n = 1; _ = o }\n", true},
		{"indexed", "package main\ntype Row struct{ name string }\nfunc main(){ sig rows = []Row{{name:\"a\"}}; rows[0].name = \"b\"; _ = rows }\n", true},
		{"single", "package main\ntype P struct{ n int }\nfunc main(){ sig p = P{}; p.n = 1; _ = p }\n", true},
		{"sig-field", "package main\ntype P struct{ sig n int }\nfunc main(){ sig p = P{}; p.n = 1; _ = p }\n", true},
		{"sig-direct", "package main\nfunc main(){ sig n = 0; n = 1; _ = n }\n", false},
		{"non-sig-field", "package main\ntype P struct{ n int }\nfunc main(){ p := P{}; p.n = 1; _ = p }\n", false},
		{"read-only", "package main\ntype Inner struct{ n int }\ntype Outer struct{ h Inner }\nfunc main(){ sig o = Outer{}; _ = o.h.n }\n", false},
		{"shadowed", "package main\ntype P struct{ n int }\nfunc main(){ sig p = P{}; { p := P{}; p.n = 1; _ = p }; _ = p }\n", false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// compiler 权威消息
			var cm string
			res, err := syntax.CompileWithProjectContracts(c.name, c.src, syntaxapi.DefaultModule, nil, nil)
			if err == nil && res != nil && res.Analysis != nil {
				for _, d := range res.Analysis.Diagnostics() {
					if d.Code == "signal-deep-write" {
						cm = d.Message
					}
				}
			}
			// AST 诊断
			var fm string
			for _, d := range Diagnose(Parse(c.src)) {
				if d.Code == "signal-deep-write" {
					fm = d.Message
				}
			}
			if (cm != "") != c.want {
				t.Fatalf("compiler 期望 want=%v 但 cm=%q", c.want, cm)
			}
			if fm == "" && c.want {
				t.Fatalf("AST 应报 signal-deep-write，compiler=%q", cm)
			}
			if fm != "" && !c.want {
				t.Fatalf("AST 不应报 signal-deep-write，got=%q", fm)
			}
			if cm != "" && fm != cm {
				t.Errorf("消息不对齐：AST=%q compiler=%q", fm, cm)
			}
		})
	}
}
