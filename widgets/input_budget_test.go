package widgets

import (
	"strings"
	"testing"
)

// 逐 rune 实测 advance（Segoe UI 13px，GDI/glyphon 同源）：
// '1'/'0' = 7px，普通小写字母约 6-7px，URL 平均 6.76px。
func testWidths() map[rune]float64 {
	m := map[rune]float64{}
	for _, r := range "abcdefghijklmnopqrstuvwxyz0123456789{}()<>=+-*/.?:&_ " {
		m[r] = 6.5
	}
	m['1'] = 7
	m['0'] = 7
	m['i'] = 3
	m['l'] = 3
	m['W'] = 12
	m['m'] = 11
	return m
}

func withBudget(t *testing.T, budget float64, widths map[rune]float64) {
	t.Helper()
	SetInputBudgetPx(budget)
	SetInputRuneWidths(widths)
	t.Cleanup(func() {
		SetInputBudgetPx(0)
		SetInputRuneWidths(nil)
		SetInputWindowCap(0)
	})
}

func windowTextOf(text string) string {
	s, e := inputWindowBounds(text)
	return string([]rune(text)[s:e])
}

func textWidth(text string) float64 {
	w := 0.0
	for _, r := range text {
		w += caretRunePxState(r)
	}
	return w
}

// TestInputBudgetNoOverflow：全是 '1'（每个 7px，比旧估算 6.17px 宽），
// 预算 70px 时窗口必须恰好显示 10 个 '1'（70px），不多不少——既不溢出，
// 也不提前截断留白。这是用户反馈「文字超出输入框」的直接回归。
func TestInputBudgetNoOverflow(t *testing.T) {
	withBudget(t, 70, testWidths())
	value := strings.Repeat("1", 100)
	got := windowTextOf(value)
	if len([]rune(got)) != 10 {
		t.Fatalf("预算 70px / '1'=7px 应显示 10 字符, got %d (%q)", len([]rune(got)), got)
	}
	if w := textWidth(got); w > 70+0.01 {
		t.Errorf("窗口显示宽度 %.2f 超出预算 70", w)
	}
}

// TestInputBudgetWideVsNarrow：等宽预算下，窄字符 'i' 能显示更多、宽字符 'W'
// 显示更少——验证截断按真实宽度而非固定字符数。
func TestInputBudgetWideVsNarrow(t *testing.T) {
	withBudget(t, 60, testWidths())
	narrow := windowTextOf(strings.Repeat("i", 100)) // 3px each → 20 个
	wide := windowTextOf(strings.Repeat("W", 100))   // 12px each → 5 个
	if n := len([]rune(narrow)); n != 20 {
		t.Errorf("窄字符应显示 20 个, got %d", n)
	}
	if n := len([]rune(wide)); n != 5 {
		t.Errorf("宽字符应显示 5 个, got %d", n)
	}
}

// TestInputBudgetCaretVisible：光标位于文本中部时窗口右移，光标始终可见；
// 光标在末尾时窗口贴住尾部（用户看到最后输入的内容）。
func TestInputBudgetCaretVisible(t *testing.T) {
	withBudget(t, 70, testWidths())
	value := strings.Repeat("1", 100)

	SetCaretColumn(value, 0)
	if s, e := inputWindowBounds(value); s != 0 || e <= s {
		t.Fatalf("光标在开头时窗口应从 0 开始, got %d:%d", s, e)
	}

	SetCaretColumn(value, 50)
	s, e := inputWindowBounds(value)
	if s > 50 || e < 50 {
		t.Fatalf("光标在中部时窗口应包含列 50, got %d:%d", s, e)
	}
	if got := textWidth(string([]rune(value)[s:e])); got > 70+0.01 {
		t.Errorf("窗口宽度 %.2f 超出预算 70", got)
	}

	SetCaretColumn(value, 100)
	_, e = inputWindowBounds(value)
	if e != 100 {
		t.Fatalf("光标在末尾时窗口应贴住文本末尾, got end=%d", e)
	}
}

// TestInputBudgetFallbackToCap：未注入像素预算时回退到 rune 数截断（兼容旧测试契约）。
func TestInputBudgetFallbackToCap(t *testing.T) {
	SetInputBudgetPx(0)
	SetInputRuneWidths(nil)
	defer SetInputWindowCap(0)
	SetInputWindowCap(8)
	value := "abcdefghijklmnopqrst"
	if got := windowTextOf(value); got != "mnopqrst" {
		t.Errorf("回退 capN=8 应显示 mnopqrst, got %q", got)
	}
}
