package frontast

import (
	"strings"
	"testing"
)

// TestEmitterSigField 验证 struct sig 字段降级：声明 sig f T → f Signal.Signal[T] +
// Signal import；读 t.f → t.f()、写 t.f=e → t.f(e)（读写由 Bind.Sig 横切完成）。
func TestEmitterSigField(t *testing.T) {
	cases := []struct {
		name, src string
		want      []string
	}{
		{
			name: "声明",
			src:  "package p\ntype T struct { sig count int }\n",
			want: []string{"type p_T struct { count Signal.Signal[int] }", signalImportLine},
		},
		{
			name: "读调用化",
			src:  "package p\ntype T struct { sig count int }\nfunc f(t T) int { return t.count }\n",
			want: []string{"return t.count()"},
		},
		{
			name: "写调用化",
			src:  "package p\ntype T struct { sig count int }\nfunc f(t T) { t.count = 5 }\n",
			want: []string{"t.count(5)"},
		},
		{
			name: "pub sig 提升",
			src:  "package p\npub type T struct { pub sig count int }\n",
			want: []string{"Count Signal.Signal[int]"},
		},
		{
			name: "复杂类型",
			src:  "package p\ntype T struct { sig values []int }\n",
			want: []string{"values Signal.Signal[[]int]"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := Parse(tc.src)
			before := Print(root)
			got := GenerateGoFromTree(root)
			for _, w := range tc.want {
				if !strings.Contains(normWS(got), normWS(w)) {
					t.Errorf("不含 %q:\n%s", w, got)
				}
			}
			if strings.Contains(got, "sig ") {
				t.Errorf("残留 sig 修饰符:\n%s", got)
			}
			if Print(root) != before || before != tc.src {
				t.Errorf("树被改写: %q", Print(root))
			}
		})
	}
}

// TestEmitterSigFieldParity token 级对拍 compiler（忽略空白/注释）。
func TestEmitterSigFieldParity(t *testing.T) {
	cases := []string{
		"package p\ntype T struct { sig count int }\n",
		"package p\ntype T struct { sig count int; name string }\n",
		"package p\ntype T struct { sig a int; sig b string }\n",
		"package p\ntype T struct { sig values []int }\n",
		"package p\ntype T struct { sig count int }\nfunc f(t T) int { return t.count }\n",
		"package p\ntype T struct { sig count int }\nfunc f(t T) { t.count = 5 }\n",
		"package p\npub type T struct { pub sig count int }\n",
	}
	for _, src := range cases {
		assertGoParity(t, src)
	}
}
