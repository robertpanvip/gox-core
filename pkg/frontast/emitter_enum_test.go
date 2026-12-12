package frontast

import (
	"strings"
	"testing"
)

// TestEmitterEnumParity 对拍 compiler（token 级忽略空白）：enum 降级产物一致。
func TestEmitterEnumParity(t *testing.T) {
	cases := []string{
		// int 枚举（默认）
		"package p\nenum Color { red, green, blue }\n",
		"package p\npub enum Color { Red, Green, Blue }\n",
		"package p\nenum E { X = 5, Y = 10 }\n",
		// string 枚举
		"package p\nenum Color string { Red = \"r\", Green = \"g\" }\n",
		"package p\npub enum Status string { Ok = \"ok\", Err = \"err\" }\n",
		// 位标志（iota + 成员引用）
		"package p\nenum Flag { Read = 1<<iota, Write, RW = Read|Write }\n",
		"package p\npub enum Mask { A = 1<<iota, B, AB = A|B }\n",
	}
	for _, src := range cases {
		assertGoParity(t, src)
	}
}

// TestEmitterEnumRefs 对拍：enum 类型引用与成员引用改写。
func TestEmitterEnumRefs(t *testing.T) {
	cases := []string{
		"package p\nenum Color { Red, Green }\nfunc f() Color { return Color.Red }\n",
		"package p\nenum Color { Red, Green }\nvar c Color = Color.Green\nfunc f(c Color) Color { return c }\n",
		"package p\npub enum Color { Red, Green }\nfunc f() Color { return Color.Red }\n",
	}
	for _, src := range cases {
		assertGoParity(t, src)
	}
}

// TestEmitterEnumFragments 验证关键片段。
func TestEmitterEnumFragments(t *testing.T) {
	cases := []struct {
		src  string
		want []string
	}{
		{
			"package p\nenum Color { red, green }\n",
			[]string{"type p_Color int", "p_ColorRed p_Color = iota", "func (x p_Color) String() string", "func parseColor("},
		},
		{
			"package p\npub enum Color { Red }\n",
			[]string{"type Color int", "ColorRed Color = iota", "func ParseColor("},
		},
		{
			"package p\nenum Color string { Red = \"r\" }\n",
			[]string{"type p_Color string", `p_ColorRed p_Color = "r"`, "return string(x)"},
		},
	}
	for _, tc := range cases {
		got := GenerateGoFromTree(Parse(tc.src))
		for _, w := range tc.want {
			if !strings.Contains(got, w) {
				t.Errorf("缺少片段 %q\n src=%q\n got=%q", w, tc.src, got)
			}
		}
	}
}

// TestEmitterEnumReadOnly 验证 enum 降级不改树。
func TestEmitterEnumReadOnly(t *testing.T) {
	for _, src := range []string{
		"package p\nenum Color { red, green, blue }\n",
		"package p\npub enum Color { Red, Green }\n",
		"package p\nenum Color string { Red = \"r\", Green = \"g\" }\n",
	} {
		root := Parse(src)
		_ = GenerateGoFromTree(root)
		if got := Print(root); got != src {
			t.Errorf("树被改动: src=%q print=%q", src, got)
		}
	}
}
