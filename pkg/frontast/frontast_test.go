package frontast

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// TestRoundTrip 验证 parser+printer 无损：未做降级时输出应逐字节等于源码。
// 这是 tree printer 正确性的基础——trivia（空白/换行/注释）都作为叶节点进了树。
func TestRoundTrip(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"package", "package main\n"},
		{"import", "package main\n\nimport \"fmt\"\n"},
		{"func", "package main\n\nfunc Add(a int, b int) int {\n    return a + b\n}\n"},
		{"sig", "package main\n\nsig count = 0\n\nfunc Inc() {\n    count = count + 1\n}\n"},
		{"union", "package main\n\nfunc F(x int|string) {\n}\n"},
		{"call", "package main\n\nfunc Show() {\n    println(\"hi\")\n}\n"},
		{"comment", "package main\n\n// leading\nfunc F() {\n    // body\n    return 1 // trailing\n}\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Print(Parse(c.src))
			if got != c.src {
				t.Errorf("round-trip 不一致\n--- got ---\n%q\n--- want ---\n%q", got, c.src)
			}
		})
	}
}

// tokenFingerprint 返回 token 序列的 Kind/Text 指纹，用于结构检查。
func tokenFingerprint(toks []syntaxapi.Token) string {
	var s string
	for _, t := range toks {
		if t.Kind == syntaxapi.EOF {
			continue
		}
		s += t.Kind.String() + ":" + t.Text + "|"
	}
	return s
}
