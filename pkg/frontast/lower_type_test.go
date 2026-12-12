package frontast

import (
	"testing"
)

// TestTypeRoundTrip 验证 type struct 声明解析无损（trivia/pub 前缀全保留）。
func TestTypeRoundTrip(t *testing.T) {
	cases := []string{
		"package main\n\ntype T struct {\n    V string|int\n}\n",
		"package main\n\npub type T struct {\n    V int\n}\n",
		"package main\n\ntype T struct {\n    pub V int\n    w int\n}\n",
		"package main\n\npub type T struct {\n    pub V string|int\n}\n",
	}
	for _, src := range cases {
		if got := Print(Parse(src)); got != src {
			t.Errorf("type round-trip 不一致\n got: %q\nwant: %q", got, src)
		}
	}
}
