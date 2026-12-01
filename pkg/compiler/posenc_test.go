package compiler

import "testing"

func TestUtf16ByteColRoundTrip(t *testing.T) {
	cases := []struct {
		name   string
		line   string
		utf16  int
		byteC  int
	}{
		{"ascii", "abc xyz", 5, 5},
		{"中文前", "你好abc", 0, 0},
		{"中文后", "你好abc", 3, 7}, // 你好 = 6 字节/2 UTF-16 单元；UTF-16=3 → 字节=7
		{"行尾", "abc", 99, 3},
		{"中文行尾", "你好", 99, 6},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Utf16ColToByteCol(c.line, c.utf16)
			if got != c.byteC {
				t.Errorf("Utf16ColToByteCol(%q,%d)=%d, want %d", c.line, c.utf16, got, c.byteC)
			}
			if c.utf16 <= utf16Len(c.line) {
				if back := ByteColToUtf16Col(c.line, got); back != c.utf16 {
					t.Errorf("往返失败: byte=%d → utf16=%d, want %d", got, back, c.utf16)
				}
			}
		})
	}
}

func TestByteColToUtf16Col(t *testing.T) {
	line := `x := "中文"; y`
	// 字节: x(0) :(1) =(2) (3) "(4) 中(5-7) 文(8-10) "(11) ;(12) (13) y(14)
	// UTF-16: 中=1单元 文=1单元 → y 在 UTF-16 列 10
	cases := []struct{ byteC, utf16 int }{
		{0, 0}, {4, 4}, {5, 5}, {8, 6}, {11, 7}, {14, 10}, {99, 12},
	}
	// 行尾 UTF-16 长度 = 12（"x := \"" 6 + 中文 2 + "\"; y" 4）
	for _, c := range cases {
		got := ByteColToUtf16Col(line, c.byteC)
		if got != c.utf16 {
			t.Errorf("ByteColToUtf16Col(%q,%d)=%d, want %d", line, c.byteC, got, c.utf16)
		}
	}
}

func TestUtf16ColToByteColEmoji(t *testing.T) {
	// 😀 = UTF-8 4 字节 / UTF-16 2 单元
	line := "a😀b"
	cases := []struct{ utf16, byteC int }{
		{0, 0}, {1, 1}, {2, 1}, // col=2 落在代理对中间 → 夹到 😀 起点字节 1
		{3, 5}, {99, 6}, // 行尾字节 = a(1)+😀(4)+b(1)=6
	}
	for _, c := range cases {
		got := Utf16ColToByteCol(line, c.utf16)
		if got != c.byteC {
			t.Errorf("Utf16ColToByteCol(%q,%d)=%d, want %d", line, c.utf16, got, c.byteC)
		}
	}
}

func TestRuneByteColRoundTrip(t *testing.T) {
	// 编辑器按 rune 计列，goxlsp 按字节计列；中文/emoji 必须能无损互转。
	line := "\tprintln(\"中\", greet())"
	// rune: tab(1) println(7) ("(1) 中(1) "(1) ,(1) space(1) greet(5)...
	// byte: 中文=3字节，greet 的 'g' 在 rune 列 14 → 字节列 16
	cases := []struct{ runeC, byteC int }{
		{0, 0}, {10, 10},   // "中" 起点（前面都是 ASCII）
		{11, 13},           // "中" 之后：rune +1，字节 +3
		{14, 16}, {15, 17}, // greet
		{99, 24},           // 行尾夹取
	}
	for _, c := range cases {
		got := RuneColToByteCol(line, c.runeC)
		if got != c.byteC {
			t.Errorf("RuneColToByteCol(%q,%d)=%d, want %d", line, c.runeC, got, c.byteC)
		}
		back := ByteColToRuneCol(line, c.byteC)
		if back != c.runeC && c.runeC <= 22 {
			t.Errorf("往返失败: rune=%d → byte=%d → rune=%d", c.runeC, got, back)
		}
	}
}

func TestRuneByteColEmoji(t *testing.T) {
	// 😀 = 1 rune / 4 字节；RuneCol 把它算 1，ByteCol 把它算 4。
	line := "a😀b"
	cases := []struct{ runeC, byteC int }{
		{0, 0}, {1, 1}, {2, 5}, {99, 6},
	}
	for _, c := range cases {
		if got := RuneColToByteCol(line, c.runeC); got != c.byteC {
			t.Errorf("RuneColToByteCol(%q,%d)=%d, want %d", line, c.runeC, got, c.byteC)
		}
	}
	// ByteCol 落在 emoji 中间夹到起点
	for _, c := range []struct{ byteC, runeC int }{{0, 0}, {1, 1}, {2, 1}, {5, 2}, {6, 3}} {
		if got := ByteColToRuneCol(line, c.byteC); got != c.runeC {
			t.Errorf("ByteColToRuneCol(%q,%d)=%d, want %d", line, c.byteC, got, c.runeC)
		}
	}
}

// utf16Len 单行的 UTF-16 code unit 长度。
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}
