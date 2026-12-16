package widgets

import (
	"reflect"
	"testing"
)

// TestHitTestLineBox_DataLine 验证事件委托命中的核心：行号取 data-line（不是可见序号），
// 面积最小规则选中最内层行，列用 PickColumn 换算，行号槽点击等价列 0。
func TestHitTestLineBox_DataLine(t *testing.T) {
	st := NewEditorState("hello world\nabcdef\nthird line")
	st.SetText("hello world\nabcdef\nthird line")
	// 三行盒：虚拟滚动下文档行号是 5/6/7，不是 0/1/2
	boxes := []LineBox{
		{Line: 5, X: 100, Y: 200, W: 400, H: 22},
		{Line: 6, X: 100, Y: 222, W: 400, H: 22},
		{Line: 7, X: 100, Y: 244, W: 400, H: 22},
	}
	// 点第 6 行中部（y=230 落在 [222,244)），x 在行号槽之后
	line, _, ok := HitTestLineBox(boxes, 160, 230, st)
	if !ok || line != 6 {
		t.Fatalf("期望命中 data-line=6，实际 line=%d ok=%v", line, ok)
	}
	// 点行号槽（x=120，即盒左 100 + 20 < 50）→ 列 0
	_, col, ok := HitTestLineBox(boxes, 120, 210, st)
	if !ok || col != 0 {
		t.Fatalf("行号槽点击应等价列 0，实际 col=%d ok=%v", col, ok)
	}
	// 点盒外 → 未命中
	if _, _, ok := HitTestLineBox(boxes, 50, 500, st); ok {
		t.Fatal("盒外点击不应命中")
	}
}

// TestHitTestLineBox_MinArea 验证嵌套行盒时选面积最小者（Web 事件委托里"最内层 target"语义）。
func TestHitTestLineBox_MinArea(t *testing.T) {
	st := NewEditorState("x\ny")
	st.SetText("x\ny")
	boxes := []LineBox{
		{Line: 0, X: 0, Y: 0, W: 800, H: 200},   // 大容器（父）
		{Line: 1, X: 100, Y: 50, W: 300, H: 22}, // 内行（子，面积更小）
	}
	line, _, ok := HitTestLineBox(boxes, 150, 60, st)
	if !ok || line != 1 {
		t.Fatalf("应命中面积最小的内层行 line=1，实际 line=%d ok=%v", line, ok)
	}
}

// TestConnectedEditor_OnChange 验证 onChange 语义：文本变化触发，纯光标移动/组字不触发。
func TestConnectedEditor_OnChange(t *testing.T) {
	ed := NewConnectedEditor("", nil, TextCommandEnv{})
	ed.State().SetText("")
	var changes []string
	ed.SetOnChange(func(s string) { changes = append(changes, s) })

	// 中文整串 commit → 一次变化
	ed.OnEvent(EditorCommand{Kind: EditorCmdText, TextCommand: TextCommand{Kind: CmdCommit, Text: "你好"}})
	if !reflect.DeepEqual(changes, []string{"你好"}) {
		t.Fatalf("整串 commit 应触发一次 onChange{\"你好\"}，实际 %v", changes)
	}

	// 纯光标移动 → 不触发
	ed.OnEvent(EditorCommand{Kind: EditorCmdMove, DCol: -1})
	if len(changes) != 1 {
		t.Fatalf("光标移动不应触发 onChange，实际 %d 次", len(changes))
	}

	// preedit 组字 → 不进文档，不触发
	ed.OnEvent(EditorCommand{Kind: EditorCmdText, TextCommand: TextCommand{Kind: CmdPreedit, Text: "ni"}})
	if len(changes) != 1 {
		t.Fatalf("组字 preedit 不应触发 onChange，实际 %d 次", len(changes))
	}

	// 前面 Move(-1) 把光标移到 col=1（"你"和"好"之间），backspace 删掉"你"剩"好"
	ed.OnEvent(EditorCommand{Kind: EditorCmdText, TextCommand: TextCommand{Kind: CmdBackspace}})
	if !reflect.DeepEqual(changes, []string{"你好", "好"}) {
		t.Fatalf("backspace 应再触发一次 onChange{\"好\"}，实际 %v", changes)
	}
}

// TestConnectedEditor_PointerDelegation 验证点击委托：父容器收到点击后用行盒定位到真实行并设光标。
func TestConnectedEditor_PointerDelegation(t *testing.T) {
	ed := NewEditorState("aaaa\nbbbb\ncccc")
	_ = ed
	boxes := func() []LineBox {
		return []LineBox{
			{Line: 0, X: 0, Y: 0, W: 300, H: 22},
			{Line: 1, X: 0, Y: 22, W: 300, H: 22},
			{Line: 2, X: 0, Y: 44, W: 300, H: 22},
		}
	}
	ce := NewConnectedEditor("aaaa\nbbbb\ncccc", boxes, TextCommandEnv{})
	ce.State().SetText("aaaa\nbbbb\ncccc")
	// 单击第 2 行（y=50 落在 [44,66)），行首之后一点 → 列 0
	ce.OnEvent(EditorCommand{Kind: EditorCmdPointer, X: 60, Y: 50, Detail: 1})
	if ln := ce.State().Line(); ln != 2 {
		t.Fatalf("点击应把光标放到 line=2，实际 line=%d", ln)
	}
}

// TestConnectedEditor_Run 验证 onRun 回调（Ctrl+Enter 应用命令）。
func TestConnectedEditor_Run(t *testing.T) {
	ce := NewConnectedEditor("", nil, TextCommandEnv{})
	fired := false
	ce.SetOnRun(func() { fired = true })
	ce.OnEvent(EditorCommand{Kind: EditorCmdRun})
	if !fired {
		t.Fatal("onRun 应被触发")
	}
}
