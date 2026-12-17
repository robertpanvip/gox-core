package widgets

// text_offset_test.go — 验证集中 offset 转换层（架构评审 §3.3 决策点 1）。
// 三口径：UTF-8 byte（wire）、rune（Core 内部）、UTF-16 code unit（Web/TSF）。

import "testing"

func TestTextOffsetConversions(t *testing.T) {
	// "A你😀B"：A=1B/1r/1u，你=3B/1r/1u，😀=4B/1r/2u，B=1B/1r/1u
	// UTF-8 bytes:  0 | 1   4 | 4     8 | 8
	// rune idx:     0 | 1     | 2       | 3
	// UTF-16 units: 0 | 1     | 2   4   | 5   (总 5)
	// byte 边界: A[0,1) 你[1,4) 😀[4,8) B[8,9)
	s := "A你😀B"

	t.Run("UTF8ByteToRune", func(t *testing.T) {
		cases := []struct{ b, want int }{
			{-1, -1}, {0, 0}, {1, 1}, {3, 1}, {4, 2}, {7, 2}, {8, 3}, {999, 4},
		}
		for _, c := range cases {
			if got := UTF8ByteToRune(s, c.b); got != c.want {
				t.Errorf("UTF8ByteToRune(b=%d)=%d, want %d", c.b, got, c.want)
			}
		}
	})

	t.Run("RuneToUTF8Byte", func(t *testing.T) {
		cases := []struct{ r, want int }{
			{-1, -1}, {0, 0}, {1, 1}, {2, 4}, {3, 8}, {999, len(s)},
		}
		for _, c := range cases {
			if got := RuneToUTF8Byte(s, c.r); got != c.want {
				t.Errorf("RuneToUTF8Byte(r=%d)=%d, want %d", c.r, got, c.want)
			}
		}
	})

	t.Run("RuneToUTF16", func(t *testing.T) {
		cases := []struct{ r, want int }{
			{-1, -1}, {0, 0}, {1, 1}, {2, 2}, {3, 4}, {999, 5},
		}
		for _, c := range cases {
			if got := RuneToUTF16(s, c.r); got != c.want {
				t.Errorf("RuneToUTF16(r=%d)=%d, want %d", c.r, got, c.want)
			}
		}
	})

	t.Run("UTF16ToRune", func(t *testing.T) {
		cases := []struct{ u, want int }{
			{-1, -1}, {0, 0}, {1, 1}, {2, 2}, {4, 3}, {5, 4}, {999, 4},
		}
		for _, c := range cases {
			if got := UTF16ToRune(s, c.u); got != c.want {
				t.Errorf("UTF16ToRune(u=%d)=%d, want %d", c.u, got, c.want)
			}
		}
	})

	t.Run("代理对中间夹紧", func(t *testing.T) {
		// 😀 的 UTF-16 是代理对 [2,4)；u=3 落在中间，应回退到 2 → rune 2。
		if got := UTF16ToRune(s, 3); got != 2 {
			t.Errorf("代理对中间 u=3 应夹紧到 rune 2, got %d", got)
		}
	})

	t.Run("UTF8ByteToUTF16", func(t *testing.T) {
		// byte 4（😀 起点 utf8）→ rune 2 → utf16 2
		if got := UTF8ByteToUTF16(s, 4); got != 2 {
			t.Errorf("UTF8ByteToUTF16(b=4)=%d, want 2", got)
		}
	})

	t.Run("roundtrip byte↔rune", func(t *testing.T) {
		for _, r := range []int{0, 1, 2, 3, 4} {
			b := RuneToUTF8Byte(s, r)
			if back := UTF8ByteToRune(s, b); back != r {
				t.Errorf("roundtrip rune %d -> byte %d -> rune %d", r, b, back)
			}
		}
	})

	t.Run("roundtrip utf16↔rune", func(t *testing.T) {
		for _, r := range []int{0, 1, 2, 3, 4} {
			u := RuneToUTF16(s, r)
			if back := UTF16ToRune(s, u); back != r {
				t.Errorf("roundtrip rune %d -> utf16 %d -> rune %d", r, u, back)
			}
		}
	})
}
