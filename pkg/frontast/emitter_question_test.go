package frontast

import (
	"strings"
	"testing"
)

// TestEmitterQuestion 验证错误传播 f()? 降级为 comma-ok + 提前 return，
// 错误变量名后缀取 ? 的原始 token 下标（与 compiler 一致）。
func TestEmitterQuestion(t *testing.T) {
	cases := []struct {
		name, src string
		want      []string
	}{
		{
			name: "短声明",
			src:  "package p\nfunc g() (int, error) { return 1, nil }\nfunc f() error { n := g()?; _ = n; return nil }\n",
			want: []string{"n , __gx_err_45 := g()", "if __gx_err_45 != nil {", "return __gx_err_45"},
		},
		{
			name: "语句形式",
			src:  "package p\nfunc g() error { return nil }\nfunc f() error { g()?; return nil }\n",
			want: []string{"__gx_err_33 := g()", "if __gx_err_33 != nil {"},
		},
		{
			name: "零值string",
			src:  "package p\nfunc g() (string, error) { return \"\", nil }\nfunc f() error { s := g()?; _ = s; return nil }\n",
			want: []string{"s , __gx_err_45 := g()"},
		},
		{
			name: "多问号",
			src:  "package p\nfunc g() (int, error) { return 1, nil }\nfunc f() error { a := g()?; b := g()?; _, _ = a, b; return nil }\n",
			want: []string{"a , __gx_err_45 := g()", "b , __gx_err_55 := g()"},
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
			if strings.Contains(got, "?") {
				t.Errorf("残留 ? 后缀:\n%s", got)
			}
			if Print(root) != before || before != tc.src {
				t.Errorf("树被改写: %q", Print(root))
			}
		})
	}
}

// TestEmitterQuestionParity token 级对拍 compiler（忽略空白/注释）。
func TestEmitterQuestionParity(t *testing.T) {
	cases := []string{
		"package p\nfunc g() (int, error) { return 1, nil }\nfunc f() error { n := g()?; _ = n; return nil }\n",
		"package p\nfunc g() error { return nil }\nfunc f() error { g()?; return nil }\n",
		"package p\nfunc g() (string, error) { return \"\", nil }\nfunc f() error { s := g()?; _ = s; return nil }\n",
		"package p\nfunc g() (int, error) { return 1, nil }\nfunc f() error { a := g()?; b := g()?; _, _ = a, b; return nil }\n",
	}
	for _, src := range cases {
		assertGoParity(t, src)
	}
}
