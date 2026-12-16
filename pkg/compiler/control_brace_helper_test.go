package compiler

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// TestIsCompositeLitBraceInControlHeader 锁定 for/switch 头部严格判据：
// selector/index 值表达式后的 '{' 必须是 body，不能被当成复合字面量体吞进 header。
func TestIsCompositeLitBraceInControlHeader(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want bool
	}{
		{"range-selector-body", "range t.M {", false},
		{"switch-selector-body", "switch runtime.GOOS {", false},
		{"switch-index-body", "switch s[0] {", false},
		{"range-ident-body", "range ch {", false},
		{"range-slice-literal", "range []int{1, 2} {", true},
		{"range-map-literal", `range map[string]int{"a": 1} {`, true},
		{"range-named-literal", "range MySlice{1, 2} {", true},
		{"switch-qualified-literal", "pkg.T{X: 1} {", true},
		{"switch-qualified-literal-selector", "pkg.T{X: 1}.Field {", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			toks := syntaxapi.New(tc.src).AllTokens()
			brace := -1
			for i, tk := range toks {
				if tk.Text == "{" {
					brace = i
					break
				}
			}
			if brace < 0 {
				t.Fatalf("用例缺少 '{': %q", tc.src)
			}
			got := isCompositeLitBraceInControlHeader(toks, 0, brace)
			if got != tc.want {
				t.Fatalf("isCompositeLitBraceInControlHeader(%q) = %v, want %v", tc.src, got, tc.want)
			}
		})
	}
}
