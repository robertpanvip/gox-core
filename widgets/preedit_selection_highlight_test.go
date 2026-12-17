package widgets

import (
	"testing"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
	"github.com/robertpanvip/gox-core/runtime/signal"
)

// 本文件验证 §18：preedit 内部候选选中区间贯通到渲染层——Input 的 preedit span
// 与 Editor 的 gx-preedit overlay 都带上 selection-range + &::selection，
// 使三端把 preedit 里正被选中的候选字高亮。无区间时外观与接线前一致。

// findInputPreeditSpan 找 Input 里带下划线的组字 span（唯一带 text-decoration-line 的子节点）。
func findInputPreeditSpan(box *scene.Node) *scene.Node {
	if box == nil {
		return nil
	}
	for _, c := range box.Children {
		if v, ok := c.Props["text-decoration-line"]; ok && v == "underline" {
			return c
		}
	}
	return nil
}

// TestInputPreeditCandidateHighlight 验证 Input 组字串的候选选中区间写入 preedit span
// 的 selection-range 协议（相对组字串的 rune 半开区间），并携带 &::selection 配色。
func TestInputPreeditCandidateHighlight(t *testing.T) {
	Blur()
	defer Blur()
	_, inp, box := newPreeditInput(t, "")
	Focus(box)
	inp.Update()

	pe := findInputPreeditSpan(box)
	if pe == nil {
		t.Fatal("未找到 Input 组字 span")
	}

	// 无候选区间：selection-range 为空，后端不高亮。
	if got, _ := pe.Props["selection-range"].(string); got != "" {
		t.Errorf("无候选区间时 selection-range 应为空, got %q", got)
	}
	// 配色子表始终存在（只是没有区间时无字可高亮）。
	if _, ok := pe.Props["&::selection"]; !ok {
		t.Errorf("组字 span 应携带 &::selection 配色子表")
	}

	// 候选选中 [2,5)：相对组字串 "zhongwen" 的 rune 区间。
	InputPreeditRange(box, "zhongwen", 2, 5)
	inp.Update()
	pe = findInputPreeditSpan(box)
	if got, _ := pe.Props["selection-range"].(string); got != "2:5" {
		t.Errorf("候选区间 selection-range = %q, want 2:5", got)
	}
	if got := scene.SelectionFromProps(pe.Props); got.Bg == "" {
		t.Errorf("候选区间应有高亮背景色, got %+v", got)
	}

	// 同一次组字里改区间：高亮随之刷新。
	InputPreeditRange(box, "zhongwen", 0, 2)
	inp.Update()
	pe = findInputPreeditSpan(box)
	if got, _ := pe.Props["selection-range"].(string); got != "0:2" {
		t.Errorf("更新后 selection-range = %q, want 0:2", got)
	}
}

// TestInputPreeditHighlightClampAndInvalid 验证越界夹紧与非法区间回退空串。
func TestInputPreeditHighlightClampAndInvalid(t *testing.T) {
	Blur()
	defer Blur()
	_, inp, box := newPreeditInput(t, "")
	Focus(box)
	inp.Update()

	// 越界 [2,99) 夹到组字串长度（"ni" = 2 rune）→ e<=s → 空串。
	InputPreeditRange(box, "ni", 2, 99)
	inp.Update()
	if got, _ := findInputPreeditSpan(box).Props["selection-range"].(string); got != "" {
		t.Errorf("越界区间应回退空串, got %q", got)
	}

	// 反向 / 相等区间视为无效。
	InputPreeditRange(box, "nihao", 4, 2)
	inp.Update()
	if got, _ := findInputPreeditSpan(box).Props["selection-range"].(string); got != "" {
		t.Errorf("反向区间应回退空串, got %q", got)
	}

	// 合法子区间在含多字节 rune 的组字串上按 rune 计（"拼yin" 5 rune，选 [0,1)）。
	InputPreeditRange(box, "拼yin", 0, 1)
	inp.Update()
	if got, _ := findInputPreeditSpan(box).Props["selection-range"].(string); got != "0:1" {
		t.Errorf("多字节组字区间 = %q, want 0:1", got)
	}
}

// TestInputPreeditHighlightUnfocused 验证无焦点时即便 state 残留区间也不画高亮
// （组字串本身也不显示）。
func TestInputPreeditHighlightUnfocused(t *testing.T) {
	Blur()
	defer Blur()
	_, inp, box := newPreeditInput(t, "")
	InputPreeditRange(box, "nihao", 1, 3) // 不依赖焦点写入 state。
	inp.Update()
	if got, _ := findInputPreeditSpan(box).Props["selection-range"].(string); got != "" {
		t.Errorf("无焦点不应高亮, got %q", got)
	}
}

// TestEditorPreeditCandidateHighlight 验证 Editor 的 gx-preedit overlay 携带候选
// 选中区间与 &::selection 配色，且无区间/非法区间时为空。
func TestEditorPreeditCandidateHighlight(t *testing.T) {
	st := NewEditorState("hello")
	st.SetCursor(0, 5)
	view := Editor(st)
	view.BindReactive(signal.Effect)

	pe := findClass(view.Root(), "gx-preedit")
	if pe == nil {
		t.Fatal("缺少 gx-preedit overlay")
	}
	if _, ok := pe.Props["selection-range"]; !ok {
		t.Fatal("gx-preedit 缺少 selection-range 属性声明")
	}

	// 无候选区间：空串、不高亮。
	st.SetPreedit("zhong")
	view.Update()
	pe = findClass(view.Root(), "gx-preedit")
	if got, _ := pe.Props["selection-range"].(string); got != "" {
		t.Errorf("无区间应为空串, got %q", got)
	}

	// 候选选中 [1,3)（rune）→ "1:3"，且配色子表存在。
	st.SetPreeditRange("zhong", 1, 3)
	view.Update()
	pe = findClass(view.Root(), "gx-preedit")
	if got, _ := pe.Props["selection-range"].(string); got != "1:3" {
		t.Errorf("候选区间 = %q, want 1:3", got)
	}
	sel := scene.SelectionFromProps(pe.Props)
	if sel.Bg == "" {
		t.Errorf("候选高亮缺少 &::selection 背景色: %v", pe.Props)
	}

	// 取消组字：区间复位为空。
	st.ClearPreedit()
	view.Update()
	pe = findClass(view.Root(), "gx-preedit")
	if got, _ := pe.Props["selection-range"].(string); got != "" {
		t.Errorf("ClearPreedit 后区间应清空, got %q", got)
	}
}

// TestPreeditSelectionProtocolRoundtrip 端到端确认协议串能被三端统一的解析器读出，
// 且配色子表能被解码——保证高亮不是只写在 Props 里而是协议可用。
func TestPreeditSelectionProtocolRoundtrip(t *testing.T) {
	props := map[string]any{
		scene.PropSelectionRange: "2:4",
		scene.PropSelection:       `{"bg":"#264f78","color":"#ffffff"}`,
	}
	r := scene.SelectionRangeFromProps(props)
	if !r.Valid() || r.Start != 2 || r.End != 4 {
		t.Errorf("协议区间解析 = %+v, want [2,4)", r)
	}
	sel := scene.SelectionFromProps(props)
	if sel.Bg != "#264f78" || sel.Color != "#ffffff" {
		t.Errorf("选区配色解析 = %+v", sel)
	}
}
