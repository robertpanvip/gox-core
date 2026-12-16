package widgets

import (
	"testing"

	"github.com/robertpanvip/gox-core/runtime/signal"
)

// TestDisposeInputState_ResetsOnRemount 验证注销后同 id 重新挂载得到全新初始状态，
// 不继承已销毁实例的光标/选区（修复 id 复用继承旧状态与注册表泄漏）。
func TestDisposeInputState_ResetsOnRemount(t *testing.T) {
	const id = "lifecycle-remount"
	Blur()
	defer Blur()

	s1 := stateForID(id)
	s1.SetCaretColumn("hello world", 8) // 显式定位：caretPinned=true、caretCol=8
	if !s1.CaretPinned() || s1.CaretCol() != 8 {
		t.Fatalf("前置：旧 state 应 pinned 且列=8，实际 pinned=%v col=%d", s1.CaretPinned(), s1.CaretCol())
	}

	DisposeInputState(id)

	s2 := stateForID(id)
	if s1 == s2 {
		t.Fatal("注销后同 id 应得到全新 state 实例")
	}
	// 全新 state：caretPinned=false（光标跟随末尾）、caretCol=0、无选区——
	// 而不是继承旧 state 的 pinned=true/col=8。
	if s2.CaretPinned() {
		t.Fatal("新实例不应继承旧的光标锁定态")
	}
	if s2.CaretCol() != 0 {
		t.Fatalf("新实例 caretCol 应为初始 0，实际 %d（继承了旧状态）", s2.CaretCol())
	}
	if s2.HasSelection() {
		t.Fatal("新实例不应继承旧选区")
	}
}

// TestDisposeInputState_ClearsFocus 验证注销当前焦点实例会清空焦点，
// 避免 focusToken 指向已注销的 state。
func TestDisposeInputState_ClearsFocus(t *testing.T) {
	const id = "lifecycle-focus"
	Blur()
	defer Blur()

	inp := Input(InputProps{
		Id: signal.New(id), Value: signal.New("abc"),
		Placeholder: signal.New(""), Width: signal.New("240"),
		Tone: signal.New(""), Icon: signal.New(""),
	})
	box := findKind(inp.Root(), "input")
	if box == nil {
		t.Fatal("Input 应渲染出容器节点")
	}
	Focus(box)
	if got := focusToken(); got != id {
		t.Fatalf("前置：焦点应为 %q，实际 %q", id, got)
	}

	DisposeInputState(id)
	if got := focusToken(); got != "" {
		t.Fatalf("注销焦点实例后焦点应清空，实际 %q", got)
	}
}

// TestRetireInputStateIf_CAS 验证 CAS 注销只删匹配指针：
// 指针不符（id 被新实例接管）或 id 不存在时不误删。
func TestRetireInputStateIf_CAS(t *testing.T) {
	const id = "lifecycle-cas"
	Blur()
	defer Blur()

	old := stateForID(id)
	if !RetireInputStateIf(id, old) {
		t.Fatal("指针匹配应删除成功")
	}

	// 再建一个"当前实例"，用旧指针去 retire 应失败且不删新实例。
	cur := stateForID(id)
	cur.SetCaretColumn("abc", 2)
	if RetireInputStateIf(id, old) {
		t.Fatal("旧指针不应匹配已被新实例接管的 id")
	}
	if got := stateForID(id); got != cur {
		t.Fatal("CAS 失败不应误删新实例")
	}
	if !RetireInputStateIf(id, cur) {
		t.Fatal("新指针匹配应删除成功")
	}

	// id 不存在时返回 false。
	if RetireInputStateIf(id, cur) {
		t.Fatal("id 已不存在时应返回 false")
	}
}

// TestInputStateSurvivesRebuild 验证"同 id 重建不清理"仍保留 state——
// 生命周期 API 不得破坏实例化设计的跨重建保留目标。
func TestInputStateSurvivesRebuild(t *testing.T) {
	const id = "lifecycle-rebuild"
	Blur()
	defer Blur()

	s1 := stateForID(id)
	s1.SetCaretColumn("abcdef", 5)
	// 模拟组件重建：同 id 再次挂载只取 stateForID，不调用 Dispose。
	s2 := stateForID(id)
	if s1 != s2 {
		t.Fatal("同 id 跨重建应复用同一 state 实例")
	}
	if got := s2.EffectiveCaret("abcdef"); got != 5 {
		t.Fatalf("跨重建应保留光标 5，实际 %d", got)
	}
}
