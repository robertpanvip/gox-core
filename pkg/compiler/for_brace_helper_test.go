package compiler

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// TestIsCompositeLitBraceAt 锁定 for header 复合字面量 '{' 判别的边界语义。
// true 表示 brace 是复合字面量的体（[]T{}/map[K]V{}/T{}/struct{}{}/pkg.T{}），
// false 表示它是循环体起始（for x { / for i<n { / for range ch { ...）。
func TestIsCompositeLitBraceAt(t *testing.T) {
	cases := []struct {
		name string
		src  string // 用 src 的 token 流，brace 取第一个 '{' 的下标
		want bool
	}{
		{"slice-lit", "range []int{1}", true},
		{"array-lit", "range [3]int{1,2,3}", true},
		{"map-lit", `range map[string]int{"a":1}`, true},
		{"named-lit-after-define", "i := T{1}", true},
		{"selector-lit", "pkg.T{X:1}", true},
		{"struct-lit", "struct{X int}{1}", true},
		// range 后的裸类型名需靠「配对 } 后紧跟 body {」判别，补全真实 for 形态。
		{"range-named-lit", "range MySlice{1,2} {", true},
		{"body-after-ident", "x", false}, // for x {  → 单 ident 无 '{'，构造见下
		{"body-cond", "i < n", false},
		{"body-range-var", "range ch", false},
		// 回归：range 遍历 selector 表达式 `range t.C {` 的首个 '{' 是循环体，
		// 不是 pkg.T{..} 复合字面量（selector 的 '.' 曾误触 strongMark 判定）。
		{"body-range-selector", "range t.C {", false},
		{"body-range-selector-chain", "range a.b.c {", false},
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
				// body 类用例没有 '{'：在末尾补一个 '{'，模拟 `for cond {`。
				toks = append(toks, syntaxapi.Token{Text: "{", Kind: syntaxapi.Operator})
				brace = len(toks) - 1
			}
			got := isCompositeLitBraceAt(toks, 0, brace)
			if got != tc.want {
				t.Fatalf("isCompositeLitBraceAt(%q) = %v, want %v", tc.src, got, tc.want)
			}
		})
	}
}
