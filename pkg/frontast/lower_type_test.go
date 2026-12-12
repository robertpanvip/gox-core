package frontast

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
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

// TestLowerTypeParity 对拍：type struct 的类型名/字段名 pubonly 降级 + 字段 union 擦除。
func TestLowerTypeParity(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"field_union", "package main\n\ntype T struct {\n    V string|int\n}\n"},
		{"type_pub", "package main\n\npub type T struct {\n    V int\n}\n"},
		{"field_pub", "package main\n\ntype T struct {\n    pub V int\n    w int\n}\n"},
		{"type_lower", "package main\n\ntype point struct {\n    X int\n}\n"},
		{"type_field_union", "package main\n\npub type T struct {\n    pub V string|int\n}\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Print(Lower(Parse(c.src)))
			wantRes, err := compiler.Compile(c.name+".gx", c.src)
			if err != nil {
				t.Fatalf("compiler.Compile 失败: %v", err)
			}
			if got != wantRes.GoSource {
				t.Errorf("type 对拍不一致\n--- frontast got ---\n%q\n--- compiler want ---\n%q", got, wantRes.GoSource)
			}
		})
	}
}
