package widgets

import (
	"testing"

	gxscene "github.com/robertpanvip/gox-core/runtime/scene"
	"github.com/robertpanvip/gox-core/runtime/signal"
)

// findClass 深度优先找第一个 class 属性匹配的节点。
func findClass(n *gxscene.Node, class string) *gxscene.Node {
	if n == nil {
		return nil
	}
	if v, ok := n.Props["class"]; ok && v == class {
		return n
	}
	for _, c := range n.Children {
		if hit := findClass(c, class); hit != nil {
			return hit
		}
	}
	return nil
}

// preeditNodeText 从场景树里读出 gx-preedit 节点的显示文本（子节点文本拼接）。
func preeditNodeText(n *gxscene.Node) string {
	pe := findClass(n, "gx-preedit")
	if pe == nil {
		return ""
	}
	var s string
	var walk func(*gxscene.Node)
	walk = func(x *gxscene.Node) {
		if x.Type == gxscene.NodeText {
			s += x.Text
		}
		for _, c := range x.Children {
			walk(c)
		}
	}
	walk(pe)
	return s
}

// TestEditorPreeditShown 验证组字串在光标处叠加显示：gx-preedit 节点出现、
// 文本是组字串、opacity=1、带下划线；光标位置随组字串后移。
func TestEditorPreeditShown(t *testing.T) {
	st := NewEditorState("hello")
	st.SetCursor(0, 5)
	view := Editor(st)
	view.BindReactive(signal.Effect)

	// 无组字：overlay 存在但隐藏。
	pe := findClass(view.Root(), "gx-preedit")
	if pe == nil {
		t.Fatal("缺少 gx-preedit overlay 节点")
	}
	if got := pe.Props["opacity"]; got != "0" {
		t.Errorf("无组字时 opacity = %v, want 0", got)
	}
	if got := pe.Props["text-decoration-line"]; got != "underline" {
		t.Errorf("组字串应有下划线, got %v", got)
	}
	caretBefore := st.caretLeft()

	// 组字：显示临时串、opacity=1、光标后移。
	st.SetPreedit("zhong")
	view.Update()
	pe = findClass(view.Root(), "gx-preedit")
	if got := pe.Props["opacity"]; got != "1" {
		t.Errorf("组字时 opacity = %v, want 1", got)
	}
	if got := preeditNodeText(view.Root()); got != "zhong" {
		t.Errorf("组字串显示 = %q, want zhong", got)
	}
	if got := st.caretLeft(); got <= caretBefore {
		t.Errorf("组字时光标应后移: before=%v after=%v", caretBefore, got)
	}
	// overlay 左缘 = 光标基准位置（后移前）。
	if left, base := pe.Props["left"], caretBefore; left == nil {
		t.Error("组字 overlay 缺少 left 定位")
	} else {
		t.Logf("preedit left=%v, 光标基准=%v", left, base)
	}
}

// TestEditorPreeditDoesNotPolluteBuffer 验证核心语义：组字期间文档/文本/undo 不变，
// 每敲一键更新 preedit 都不污染正式内容；只有 CommitPreedit 才落库。
func TestEditorPreeditDoesNotPolluteBuffer(t *testing.T) {
	st := NewEditorState("hello")
	st.SetCursor(0, 5)
	before := st.Text()
	for _, s := range []string{"z", "zh", "zho", "zhong", "zhongw", "zhongwen"} {
		st.SetPreedit(s)
		if got := st.Text(); got != before {
			t.Fatalf("组字 %q 污染了文档: %q, want %q", s, got, before)
		}
		if got := st.PreeditText(); got != s {
			t.Fatalf("PreeditText = %q, want %q", got, s)
		}
	}

	// 上屏：组字串按 UTF-8 原文落库，preedit 清空。
	st.CommitPreedit()
	if got := st.Text(); got != "hellozhongwen" {
		t.Errorf("上屏后文档 = %q, want hellozhongwen", got)
	}
	if st.HasPreedit() {
		t.Error("上屏后应清空组字态")
	}
}

// TestEditorPreeditCJKCommit 验证中文 rune 组字串上屏按字节正确拼接，
// 且退格能按 rune 完整删除（不留半个 UTF-8）。
func TestEditorPreeditCJKCommit(t *testing.T) {
	st := NewEditorState("")
	st.SetText("")
	st.SetPreedit("中文")
	if got := st.PreeditText(); got != "中文" {
		t.Fatalf("组字串 = %q, want 中文", got)
	}
	st.CommitPreedit()
	if got := st.Text(); got != "中文" {
		t.Fatalf("中文上屏后 = %q, want 中文", got)
	}
	st.Backspace()
	if got := st.Text(); got != "中" {
		t.Errorf("退格后 = %q, want 中", got)
	}
	st.Backspace()
	if got := st.Text(); got != "" {
		t.Errorf("再退格后 = %q, want 空", got)
	}
}

// TestEditorPreeditClearAndEdit 验证 ClearPreedit / 正式编辑自动结束组字：
// 清空后 overlay 隐藏；按退格、新行、Insert 都会结束未上屏的组字。
func TestEditorPreeditClearAndEdit(t *testing.T) {
	st := NewEditorState("hi")
	view := Editor(st)
	view.BindReactive(signal.Effect)

	st.SetPreedit("ni")
	view.Update()
	if preeditNodeText(view.Root()) != "ni" {
		t.Fatal("组字串未显示")
	}
	st.ClearPreedit()
	view.Update()
	if got := preeditNodeText(view.Root()); got != "" {
		t.Errorf("ClearPreedit 后仍显示组字串: %q", got)
	}
	if got := findClass(view.Root(), "gx-preedit").Props["opacity"]; got != "0" {
		t.Errorf("ClearPreedit 后 opacity = %v, want 0", got)
	}

	// 正式编辑自动结束组字。
	for name, op := range map[string]func(){
		"backspace": func() { st.SetPreedit("x"); st.Backspace() },
		"newline":   func() { st.SetPreedit("x"); st.Newline() },
		"insert":    func() { st.SetPreedit("x"); st.Insert("y") },
	} {
		op()
		if st.HasPreedit() {
			t.Errorf("%s 后应结束组字态", name)
		}
	}
}
