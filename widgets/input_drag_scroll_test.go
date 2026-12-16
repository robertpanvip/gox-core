package widgets

import (
	"strings"
	"testing"
)

// 拖选边缘滚动回归测试：超长文本时窗口不能只钉在光标锚点，
// 必须能被 ScrollSelectionWindow 向前/向后平移，选区 head 随之扩展，
// 让用户能选中窗口外原本看不到的内容。

func resetDragScrollState(t *testing.T) {
	t.Helper()
	ClearInputWindowOverride()
	SetCaretColumn("", 0)
	t.Cleanup(func() {
		ClearInputWindowOverride()
		SetInputBudgetPx(0)
		SetInputRuneWidths(nil)
	})
}

// TestDragScrollForward：光标在末尾时窗口贴尾部；向左（dir<0）滚动后，
// 窗口起始列前移、显示更早的内容，选区 head 落到新窗口起点，anchor 保持。
func TestDragScrollForward(t *testing.T) {
	withBudget(t, 70, testWidths()) // 70px / '1'=7px → 每窗 10 字符
	resetDragScrollState(t)
	value := strings.Repeat("1", 100) // 100 字符

	SetCaretColumn(value, 100)
	startBefore, _ := inputWindowBounds(value)
	if startBefore != 90 {
		t.Fatalf("末尾光标窗口应从 90 开始, got %d", startBefore)
	}

	// 模拟拖选起点在末尾。
	SetSelection(value, 100, 100)
	// 向左滚动一格（-2 字符）：起始 90 → 88，head → 88。
	if !ScrollSelectionWindow(value, -1, 2) {
		t.Fatal("应能向前滚动")
	}
	s, e := inputWindowBounds(value)
	if s != 88 {
		t.Errorf("滚动后窗口起始应为 88, got %d", s)
	}
	if e-s != 10 {
		t.Errorf("窗口仍应显示 10 字符, got %d", e-s)
	}
	head := effectiveCaret(value)
	if head != s {
		t.Errorf("向前滚时选区 head 应落到窗口起点 %d, got %d", s, head)
	}
	if a := focusState().SelAnchor(); a != 100 {
		t.Errorf("anchor 应保持拖选起点 100, got %d", a)
	}
	// 选区应覆盖 [head, anchor] = [88,100]，含窗口外内容。
	gs, ge := SelectionRange(value)
	if gs != 88 || ge != 100 {
		t.Errorf("选区应为 [88,100], got [%d,%d]", gs, ge)
	}
}

// TestDragScrollBackward：向右（dir>0）滚动窗口起始后移，head 落到新窗口末端。
func TestDragScrollBackward(t *testing.T) {
	withBudget(t, 70, testWidths())
	resetDragScrollState(t)
	value := strings.Repeat("1", 100)

	SetCaretColumn(value, 20)
	SetSelection(value, 20, 20)
	if !ScrollSelectionWindow(value, 1, 2) {
		t.Fatal("应能向后滚动")
	}
	s, e := inputWindowBounds(value)
	head := effectiveCaret(value)
	if head != e-1 {
		t.Errorf("向后滚时 head 应落到窗口末端 %d, got %d", e-1, head)
	}
	if s <= 0 {
		t.Errorf("向后滚窗口起始应 > 0, got %d", s)
	}
	if gs, _ := SelectionRange(value); gs != 20 {
		t.Errorf("anchor 应保持 20, got %d", gs)
	}
}

// TestDragScrollStopsAtStart：一直向前滚，到文本开头后返回 false，不再移动。
func TestDragScrollStopsAtStart(t *testing.T) {
	withBudget(t, 70, testWidths())
	resetDragScrollState(t)
	value := strings.Repeat("1", 100)
	SetCaretColumn(value, 100)
	SetSelection(value, 100, 100)

	for i := 0; i < 100; i++ {
		if !ScrollSelectionWindow(value, -1, 2) {
			break
		}
	}
	s, _ := inputWindowBounds(value)
	if s != 0 {
		t.Errorf("一直向前滚应到窗口起始 0, got %d", s)
	}
	if ScrollSelectionWindow(value, -1, 2) {
		t.Error("已到文本开头，再向前滚应返回 false")
	}
}

// TestDragScrollBackwardStopsAtTail：一直向后滚，到贴尾窗口起点即停，
// 窗口始终保持满宽（10 字符），不会收缩成只剩 1 字符的窄条。
func TestDragScrollBackwardStopsAtTail(t *testing.T) {
	withBudget(t, 70, testWidths())
	resetDragScrollState(t)
	value := strings.Repeat("1", 100)
	SetCaretColumn(value, 0)
	SetSelection(value, 0, 0)

	for i := 0; i < 200; i++ {
		if !ScrollSelectionWindow(value, 1, 2) {
			break
		}
	}
	s, e := inputWindowBounds(value)
	if e-s != 10 {
		t.Errorf("向后滚到顶窗口仍应显示 10 字符, got %d (%d:%d)", e-s, s, e)
	}
	if e != 100 {
		t.Errorf("向后滚到顶窗口应贴文本末尾 100, got end=%d", e)
	}
	if ScrollSelectionWindow(value, 1, 2) {
		t.Error("已贴尾，再向后滚应返回 false")
	}
}

// TestClearOverrideRestoresCaretFollow：清除覆盖后，窗口恢复按光标锚定。
func TestClearOverrideRestoresCaretFollow(t *testing.T) {
	withBudget(t, 70, testWidths())
	resetDragScrollState(t)
	value := strings.Repeat("1", 100)

	SetCaretColumn(value, 100)
	SetSelection(value, 100, 100)
	ScrollSelectionWindow(value, -1, 2) // 覆盖锁定到 88
	SetCaretColumn(value, 5)
	// 覆盖仍在时窗口不从 0 开始（被锁在 88）。
	sLocked, _ := inputWindowBounds(value)
	if sLocked != 88 {
		t.Fatalf("覆盖生效时应仍锁在 88, got %d", sLocked)
	}
	ClearInputWindowOverride()
	sFreed, eFreed := inputWindowBounds(value)
	// windowBoundsByBudget 让光标在中部时窗口贴住光标（左侧保留少量上下文）。
	if sFreed > 5 || eFreed < 5 {
		t.Errorf("清除覆盖后窗口应包含光标列 5, got %d:%d", sFreed, eFreed)
	}
}
