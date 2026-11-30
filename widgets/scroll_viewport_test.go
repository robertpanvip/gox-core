package widgets

import "testing"

// TestScrollTopClampWhenViewportGrows 验证：视口变高（IDE 终端面板拉低、
// 编辑器区域增高）后，已有 scrollTop 必须重新夹紧到新的 maxScroll。
// 否则 scrollTop 超过内容底部 → 代码区滚出空白、行号消失、看着像"滚坏了"。
func TestScrollTopClampWhenViewportGrows(t *testing.T) {
	st := NewEditorState(longSource(100)) // 100 行 × 22 = 2200px
	// 初始视口 470 → maxScroll = 2200 - 470 = 1730
	st.SetScrollTop(1e6)
	before := st.scrollTopVal
	wantBefore := float64(st.lineCount()*editorRowHeight - st.ViewportHeight())
	if before != wantBefore {
		t.Fatalf("前置: 滚到底应 = %v, got %v", wantBefore, before)
	}

	// 终端面板拉低 → 编辑器视口增高到 900px → 新 maxScroll = 2200-900 = 1300
	st.SetViewportHeight(900)
	after := st.scrollTopVal
	wantAfter := float64(st.lineCount()*editorRowHeight - 900)
	if after > wantAfter {
		t.Errorf("视口变高后 scrollTop 应重新夹紧到 %v, 实得 %v（超出 %v，代码区会滚出空白）",
			wantAfter, after, after-wantAfter)
	}
}

// TestScrollTopClampWhenLinesDeleted 验证：滚到底后逐行删除大量行（增量编辑
// applyRopeDelta 路径，非 SetText），scrollTop 必须随 maxScroll 收缩而夹紧。
// 否则内容已被删短，scrollTop 还停在旧位置 → 代码区滚出大片空白。
func TestScrollTopClampWhenLinesDeleted(t *testing.T) {
	st := NewEditorState(longSource(100))
	st.SetScrollTop(1e6) // 滚到底
	if st.scrollTopVal <= 0 {
		t.Fatal("前置: 应能滚动")
	}

	// 逐行删除，从 100 行删到 10 行（走 DeleteSelection → applyRopeDelta）。
	// 选倒数第二行（其选区含行尾换行），删除后行数才真正减 1。
	for i := 0; st.lineCount() > 10 && i < 200; i++ {
		st.SelectLine(st.lineCount() - 2)
		st.DeleteSelection()
	}

	maxScroll := float64(st.lineCount()*editorRowHeight - st.ViewportHeight())
	if maxScroll < 0 {
		maxScroll = 0
	}
	if got := st.scrollTopVal; got > maxScroll {
		t.Errorf("删到 %d 行后 scrollTop 应夹紧到 %v, 实得 %v（空白 %v）",
			st.lineCount(), maxScroll, got, got-maxScroll)
	}
}
