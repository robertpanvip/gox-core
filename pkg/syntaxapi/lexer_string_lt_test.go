package syntaxapi_test

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// TestStringLiteralThenLessThan 回归：字符串/rune 字面量后跟 '<' 时，
// '<' 必须是比较运算符而非 JSX 起点。此前字符串/rune 分支漏设 l.prev，
// 导致 prevCanEndExpr 误判，`"a" < "b"`、`'Z' < s[0]` 被吞成 JSX。
func TestStringLiteralThenLessThan(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"rune-lt-rune", `'Z' < 'a'`},
		{"string-lt-string", `"a" < "b"`},
		{"rune-lt-ident", `'Z' < x`},
		{"string-lt-index", `"a" < s[0]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			toks := syntaxapi.New(tc.src).AllTokens()
			ltCount := 0
			for _, tok := range toks {
				if tok.Text == "<" {
					ltCount++
					if tok.Kind == syntaxapi.JSX {
						t.Fatalf("%q: '<' 被误判为 JSX，token=%+v", tc.src, tok)
					}
					if tok.Kind != syntaxapi.Operator {
						t.Fatalf("%q: '<' 应为 Operator，实际 %v", tc.src, tok.Kind)
					}
				}
			}
			if ltCount != 1 {
				t.Fatalf("%q: 期望 1 个 '<'，实际 %d", tc.src, ltCount)
			}
		})
	}
}

// TestStringLiteralJSXStillRecognized 确保修复未破坏合法 JSX：
// 在期待表达式的位置（如 return 后）'<' 仍应识别为 JSX。
func TestStringLiteralJSXStillRecognized(t *testing.T) {
	src := `return <div>hi</div>`
	toks := syntaxapi.New(src).AllTokens()
	jsx := 0
	for _, tok := range toks {
		if tok.Kind == syntaxapi.JSX {
			jsx++
		}
	}
	if jsx != 1 {
		t.Fatalf("%q: 期望 1 个 JSX token，实际 %d", src, jsx)
	}
}
