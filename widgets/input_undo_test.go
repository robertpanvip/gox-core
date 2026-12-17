package widgets

import (
	"testing"
)

// TestInputUndoRedoBasic 验证连续的插入/删除可逐步撤销、再逐步重做，
// 文本经 dispatchText 回写业务 signal，光标恢复到编辑前位置。
func TestInputUndoRedoBasic(t *testing.T) {
	Blur()
	defer Blur()
	inp, box, v := newSelInput(t, "undo-basic", "abc")
	Focus(box)
	inp.Update()

	// 编辑 1：尾部插入 'd' → "abcd"，光标 pin 在 4
	InputCharAt(box, 'd')
	inp.Update()
	if got := v(); got != "abcd" {
		t.Fatalf("插入后 signal = %q, want abcd", got)
	}
	// 编辑 2：退格 → "abc"，光标 3
	InputBackspaceAt(box)
	inp.Update()
	if got := v(); got != "abc" {
		t.Fatalf("退格后 signal = %q, want abc", got)
	}

	// 撤销 1：回到 "abcd"（编辑 2 之前）
	if !CanUndoInput(box) {
		t.Fatal("编辑后 CanUndo 应为 true")
	}
	if !UndoInput(box) {
		t.Fatal("撤销 1 失败")
	}
	inp.Update()
	if got := v(); got != "abcd" {
		t.Errorf("撤销 1 后 = %q, want abcd", got)
	}
	if got := CaretColumn(); got != 4 {
		t.Errorf("撤销 1 后光标应恢复到 4, got %d", got)
	}

	// 撤销 2：回到 "abc"（编辑 1 之前，初始文本）
	if !UndoInput(box) {
		t.Fatal("撤销 2 失败")
	}
	inp.Update()
	if got := v(); got != "abc" {
		t.Errorf("撤销 2 后 = %q, want abc", got)
	}
	if CanUndoInput(box) {
		t.Error("撤销到头后 CanUndo 应为 false")
	}
	// 无历史再撤销应 no-op
	if UndoInput(box) {
		t.Error("无历史撤销应返回 false")
	}

	// 重做 1：回到 "abcd"
	if !CanRedoInput(box) {
		t.Fatal("撤销后 CanRedo 应为 true")
	}
	if !RedoInput(box) {
		t.Fatal("重做 1 失败")
	}
	inp.Update()
	if got := v(); got != "abcd" {
		t.Errorf("重做 1 后 = %q, want abcd", got)
	}
	// 重做 2：回到 "abc"（退格后）
	if !RedoInput(box) {
		t.Fatal("重做 2 失败")
	}
	inp.Update()
	if got := v(); got != "abc" {
		t.Errorf("重做 2 后 = %q, want abc", got)
	}
	if CanRedoInput(box) {
		t.Error("重做到头后 CanRedo 应为 false")
	}
}

// TestInputUndoSelection 验证选区替换后撤销能恢复原文本与原选区（不只是文本）。
func TestInputUndoSelection(t *testing.T) {
	Blur()
	defer Blur()
	inp, box, v := newSelInput(t, "undo-sel", "abcdef")
	Focus(box)
	inp.Update()

	SetSelection(v(), 1, 4) // 选中 "bcd"
	inp.Update()
	InputChar(box, 'X') // 替换选区 → "aXef"，光标 2，选区清空
	inp.Update()
	if got := v(); got != "aXef" {
		t.Fatalf("替换后 = %q, want aXef", got)
	}

	UndoInput(box)
	inp.Update()
	if got := v(); got != "abcdef" {
		t.Errorf("撤销后 = %q, want abcdef", got)
	}
	if s, e := SelectionRange(v()); s != 1 || e != 4 {
		t.Errorf("撤销后选区应恢复为 1:4, got %d:%d", s, e)
	}
}

// TestInputUndoInvalidatesRedo 验证撤销后产生新编辑会清空重做栈（新分支历史）。
func TestInputUndoInvalidatesRedo(t *testing.T) {
	Blur()
	defer Blur()
	inp, box, v := newSelInput(t, "undo-redo-inv", "ab")
	Focus(box)
	inp.Update()

	InputCharAt(box, 'c') // "abc"
	inp.Update()
	UndoInput(box) // 回到 "ab"，redo 栈有 1 项
	inp.Update()
	if !CanRedoInput(box) {
		t.Fatal("撤销后 CanRedo 应为 true")
	}

	// 新编辑分支
	InputCharAt(box, 'Z') // "abZ"
	inp.Update()
	if got := v(); got != "abZ" {
		t.Fatalf("新编辑后 = %q, want abZ", got)
	}
	if CanRedoInput(box) {
		t.Error("新编辑后 redo 栈应被清空")
	}
	if RedoInput(box) {
		t.Error("redo 栈清空后重做应返回 false")
	}
}

// TestInputUndoViaTextCommand 验证统一的 ApplyTextCommand(CmdUndo/CmdRedo)
// 经 InputTarget 委托到真实历史栈，而非 no-op。
func TestInputUndoViaTextCommand(t *testing.T) {
	Blur()
	defer Blur()
	inp, box, v := newSelInput(t, "undo-cmd", "xy")
	Focus(box)
	inp.Update()

	target := &InputTarget{Node: box, Value: func() string { return v() }}
	InputPasteAt(box, "z") // "xyz"
	inp.Update()
	if got := v(); got != "xyz" {
		t.Fatalf("粘贴后 = %q, want xyz", got)
	}

	env := TextCommandEnv{}
	if !ApplyTextCommand(target, TextCommand{Kind: CmdKey, Command: CmdUndo}, env) {
		t.Fatal("CmdUndo 未被消费")
	}
	inp.Update()
	if got := v(); got != "xy" {
		t.Errorf("CmdUndo 后 = %q, want xy", got)
	}

	if !ApplyTextCommand(target, TextCommand{Kind: CmdKey, Command: CmdRedo}, env) {
		t.Fatal("CmdRedo 未被消费")
	}
	inp.Update()
	if got := v(); got != "xyz" {
		t.Errorf("CmdRedo 后 = %q, want xyz", got)
	}
}

// TestInputUndoNoFocusNoop 验证非输入框节点 / 无焦点状态下撤销安全 no-op。
func TestInputUndoNoFocusNoop(t *testing.T) {
	Blur()
	if UndoInput(nil) || RedoInput(nil) {
		t.Error("nil 节点撤销/重做应返回 false")
	}
	if CanUndoInput(nil) || CanRedoInput(nil) {
		t.Error("nil 节点 CanUndo/CanRedo 应为 false")
	}
}

// TestInputUndoPerInstance 验证撤销历史按 gx-input-id 隔离：
// 编辑 A 不会污染 B 的历史，聚焦切换后各自的撤销只作用于自己。
func TestInputUndoPerInstance(t *testing.T) {
	Blur()
	defer Blur()
	_, boxA, vA := newSelInput(t, "undo-inst-A", "aaa")
	_, boxB, vB := newSelInput(t, "undo-inst-B", "bbb")

	Focus(boxA)
	InputCharAt(boxA, '1')
	Focus(boxB)
	InputCharAt(boxB, '2')

	if got := vA(); got != "aaa1" {
		t.Fatalf("A 编辑后 = %q, want aaa1", got)
	}
	if got := vB(); got != "bbb2" {
		t.Fatalf("B 编辑后 = %q, want bbb2", got)
	}

	// B 的撤销只影响 B
	UndoInput(boxB)
	if got := vB(); got != "bbb" {
		t.Errorf("B 撤销后 = %q, want bbb", got)
	}
	if got := vA(); got != "aaa1" {
		t.Errorf("B 撤销不应影响 A, A = %q, want aaa1", got)
	}
}
