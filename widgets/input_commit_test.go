package widgets

import (
	"testing"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
	"github.com/robertpanvip/gox-core/runtime/signal"
)

// 本文件覆盖统一文本输入协议在 GoX widgets 侧的「整串落地」语义（阶段 5/6）：
// Rust 的 ime_commit 一次带来完整 UTF-8 文本，装配层经 InputPasteAt 整串替换选区/插入光标，
// 不再逐 rune 调用（旧 demo 的 for...break 只落首字符导致中文丢字）。

// newCommitInput 构造一个受控输入框，返回场景节点与值 signal。
// 复用 newSelInput 的基建；Value 与 BindInput 回写同源，故 signal 即编辑权威。
func newCommitInput(t *testing.T, id, value string) (*scene.Instance, *scene.Node, signal.Signal[string]) {
	t.Helper()
	inp, box, v := newSelInput(t, id, value)
	return inp, box, v
}

// TestInputCommitWholeChineseString 中文输入法一次提交多字符必须整串落地，不能只落首字符。
// 这是旧 demo `for _, ch := range ev.Text { InputChar(...); break }` 丢字的直接回归守卫。
func TestInputCommitWholeChineseString(t *testing.T) {
	Blur()
	defer Blur()
	inp, box, v := newCommitInput(t, "commit-zh", "")
	Focus(box)
	inp.Update()

	// 组字期：preedit 只影响显示层，不碰 value/onInput。
	InputPreedit(box, "zhong")
	inp.Update()
	if got := v(); got != "" {
		t.Fatalf("preedit 不应污染正式文本, got %q", got)
	}

	// 上屏：先清组字，再整串提交。
	ClearPreedit()
	InputPasteAt(box, "中文输入法")
	inp.Update()
	if got := v(); got != "中文输入法" {
		t.Errorf("整串提交应完整落地 5 个汉字, got %q (len=%d)", got, len([]rune(got)))
	}
}

// TestInputCommitAtCaret 光标在中间时，整串提交插入到光标处（尊重光标，非尾部追加）。
func TestInputCommitAtCaret(t *testing.T) {
	Blur()
	defer Blur()
	inp, box, v := newCommitInput(t, "commit-caret", "ab")
	Focus(box)
	inp.Update()

	SetCaretColumn(v(), 1) // 光标在 a|b 之间
	inp.Update()
	InputPasteAt(box, "XYZ")
	inp.Update()
	if got := v(); got != "aXYZb" {
		t.Errorf("应在光标处整串插入, got %q", got)
	}
}

// TestInputCommitReplacesSelection commit 前有选区时整串替换选区（对齐 GPUI replace_text_in_range）。
func TestInputCommitReplacesSelection(t *testing.T) {
	Blur()
	defer Blur()
	inp, box, v := newCommitInput(t, "commit-sel", "hello world")
	Focus(box)
	inp.Update()

	SetSelection(v(), 6, 11) // 选中 "world"
	inp.Update()
	InputPasteAt(box, "中文")
	inp.Update()
	if got := v(); got != "hello 中文" {
		t.Errorf("应整串替换选区, got %q", got)
	}
}

// TestInputCommitEmptyIsNoop 空串提交不应改变文本（输入法取消组字的兜底）。
func TestInputCommitEmptyIsNoop(t *testing.T) {
	Blur()
	defer Blur()
	inp, box, v := newCommitInput(t, "commit-empty", "keep")
	Focus(box)
	inp.Update()
	InputPasteAt(box, "")
	inp.Update()
	if got := v(); got != "keep" {
		t.Errorf("空串提交应无副作用, got %q", got)
	}
}
