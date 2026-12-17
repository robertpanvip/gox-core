package widgets

// grapheme_editing_test.go — 验证退格/前删按 UAX#29 grapheme cluster 整簇删除，
// 中文/emoji 输入体验对齐浏览器的核心保证。uniseg.StepString 完整实现 UAX#29，
// cluster 不跨换行符，故 Input 用全文、Editor 按行取局部文本算边界。

import (
	"testing"

	Rope "github.com/robertpanvip/gox-core/runtime/rope"
)

// 常用多码点单字形簇样本（每个都是「多个 rune 但最终显示为一个字」）。
const (
	clusterZWJ      = "👨‍👩‍👧"       // man + ZWJ + woman + ZWJ + girl = 5 runes / 1 cluster
	clusterCombining = "e\u0301"      // e + combining acute = 2 runes / 1 cluster
	clusterFlag     = "🇨🇳"        // regional indicator pair = 2 runes / 1 cluster
	clusterVariant  = "❤️"         // heart + VS16 = 2 runes / 1 cluster
)

// TestGraphemeBoundaries 直接验证边界函数：每个多码点簇被当作一个整体，
// start 落在簇起点、end 落在簇末尾，绝不切在中间。
func TestGraphemeBoundaries(t *testing.T) {
	cases := []struct {
		name    string
		text    string
		cluster string
	}{
		{"ZWJ family", clusterZWJ, clusterZWJ},
		{"combining mark", clusterCombining, clusterCombining},
		{"regional flag", clusterFlag, clusterFlag},
		{"variant selector", clusterVariant, clusterVariant},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			crunes := len([]rune(tc.cluster))
			if crunes < 2 {
				t.Fatalf("样本应至少 2 runes，实际 %d", crunes)
			}
			text := "A" + tc.cluster + "B"
			// 簇起点（绝对 rune offset）= 1，簇终点 = 1 + crunes。
			if got := graphemeStartBefore(text, 1+crunes); got != 1 {
				t.Errorf("graphemeStartBefore(pos=簇末尾)=%d, want 1", got)
			}
			if got := graphemeStartBefore(text, 1+crunes-1); got != 1 {
				t.Errorf("graphemeStartBefore(pos=簇中间)=%d, want 1", got)
			}
			if got := graphemeEndAfter(text, 1); got != 1+crunes {
				t.Errorf("graphemeEndAfter(pos=簇起点)=%d, want %d", got, 1+crunes)
			}
			if got := graphemeEndAfter(text, 1+1); got != 1+crunes {
				t.Errorf("graphemeEndAfter(pos=簇中间)=%d, want %d", got, 1+crunes)
			}
		})
	}
}

// TestInputGraphemeBackspace 验证单行 Input 退格删整簇：
// 光标在簇末尾时一次退格应删掉整个 emoji，而不是留下半截代理项/组合符。
func TestInputGraphemeBackspace(t *testing.T) {
	clusters := []string{clusterZWJ, clusterCombining, clusterFlag, clusterVariant}
	for _, c := range clusters {
		text := "先" + c
		caret := len([]rune(text)) // 光标在末尾（簇之后）
		next, gotCaret, changed := editBackspaceString(text, caret, caret, caret)
		if !changed {
			t.Fatalf("退格 %q 应发生变更", text)
		}
		if next != "先" {
			t.Errorf("退格 %q 得到 %q, want 先（整簇删除）", text, next)
		}
		if gotCaret != 1 {
			t.Errorf("退格后光标=%d, want 1", gotCaret)
		}
	}
}

// TestInputGraphemeDeleteForward 验证单行 Input 前删整簇：
// 光标在簇起点时一次 Delete 应删掉整个簇。
func TestInputGraphemeDeleteForward(t *testing.T) {
	clusters := []string{clusterZWJ, clusterCombining, clusterFlag, clusterVariant}
	for _, c := range clusters {
		text := c + "后"
		caret := 0 // 光标在簇起点
		next, gotCaret, changed := editDeleteForwardString(text, caret, caret, caret)
		if !changed {
			t.Fatalf("前删 %q 应发生变更", text)
		}
		if next != "后" {
			t.Errorf("前删 %q 得到 %q, want 后（整簇删除）", text, next)
		}
		if gotCaret != 0 {
			t.Errorf("前删后光标=%d, want 0", gotCaret)
		}
	}
}

// TestEditorGraphemeBackspace 验证多行 Editor 退格按行算簇整删，
// 且不展平整篇 Rope（只看当前行）。
func TestEditorGraphemeBackspace(t *testing.T) {
	text := "第一行\n" + clusterZWJ
	r := Rope.Of(text)
	off := r.RuneLen() // 末尾
	nr, caretOff := editBackspaceRope(r, r.RuneLen(), off, off, off)
	want := "第一行\n"
	if nr.String() != want {
		t.Errorf("Editor 退格整簇得到 %q, want %q", nr.String(), want)
	}
	if caretOff != len([]rune(want)) {
		t.Errorf("Editor 退格后光标=%d, want %d", caretOff, len([]rune(want)))
	}
}

// TestEditorGraphemeDeleteForward 验证多行 Editor 前删按行算簇整删。
func TestEditorGraphemeDeleteForward(t *testing.T) {
	text := clusterZWJ + "\n末行"
	r := Rope.Of(text)
	off := 0 // 簇起点
	nr, caretOff := editDeleteForwardRope(r, r.RuneLen(), off, off, off)
	want := "\n末行"
	if nr.String() != want {
		t.Errorf("Editor 前删整簇得到 %q, want %q", nr.String(), want)
	}
	if caretOff != 0 {
		t.Errorf("Editor 前删后光标=%d, want 0", caretOff)
	}
}

// TestGraphemeDeleteKeepsLineMerge 验证跨行合并语义保留：
// 行首退格删换行并入上一行、行尾前删删换行并入下一行——grapheme 改动不得破坏它。
func TestGraphemeDeleteKeepsLineMerge(t *testing.T) {
	// 行首退格：光标在第 1 行行首（"ab\ncd" 的 off=3）。
	r := Rope.Of("ab\ncd")
	off := 3
	nr, caretOff := editBackspaceRope(r, r.RuneLen(), off, off, off)
	if nr.String() != "abcd" || caretOff != 2 {
		t.Errorf("行首退格应合并上一行得到 (abcd,2)，实际 (%q,%d)", nr.String(), caretOff)
	}

	// 行尾前删：光标在第 0 行行尾（off=2）。
	r2 := Rope.Of("ab\ncd")
	off2 := 2
	nr2, caretOff2 := editDeleteForwardRope(r2, r2.RuneLen(), off2, off2, off2)
	if nr2.String() != "abcd" || caretOff2 != 2 {
		t.Errorf("行尾前删应合并下一行得到 (abcd,2)，实际 (%q,%d)", nr2.String(), caretOff2)
	}
}

// TestGraphemeDeleteWithSelection 验证有选区时仍整段删选区（选区优先于簇边界）。
func TestGraphemeDeleteWithSelection(t *testing.T) {
	text := "A" + clusterZWJ + "B"
	// 选区覆盖 [0, 1+5)，退格应删选区而非再删一个簇。
	selEnd := 1 + len([]rune(clusterZWJ))
	next, caret, changed := editBackspaceString(text, 0, selEnd, selEnd)
	if !changed || next != "B" || caret != 0 {
		t.Errorf("有选区退格得到 (%q,%d,%v), want (B,0,true)", next, caret, changed)
	}
}
