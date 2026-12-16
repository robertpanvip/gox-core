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
	ce.OnEvent(EditorCommand{Kind: EditorCmdPointer, X: 60, Y: 50, Detail: 1, CharIndex: -1})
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

// TestHitTestLineBox_StrictRect 验证严格矩形命中：行盒右边界外空白不再误命中。
func TestHitTestLineBox_StrictRect(t *testing.T) {
	st := NewEditorState("abcdef\nghijkl")
	boxes := []LineBox{
		{Line: 0, X: 100, Y: 0, W: 200, H: 22, GutterWidth: 0},
		{Line: 1, X: 100, Y: 22, W: 200, H: 22, GutterWidth: 0},
	}
	// x 恰在右边界外（X+W=300）→ 不命中
	if _, _, ok := HitTestLineBox(boxes, 300, 10, st); ok {
		t.Fatal("行盒右边界外不应命中")
	}
	// x 在右边界内一像素 → 命中
	if _, _, ok := HitTestLineBox(boxes, 299, 10, st); !ok {
		t.Fatal("行盒右边界内应命中")
	}
}

// TestHitTestLineBox_GutterInjected 验证行号槽宽度由 LineBox 注入而非 core 硬编码。
func TestHitTestLineBox_GutterInjected(t *testing.T) {
	st := NewEditorState("abcdefghij")
	// GutterWidth=20：x=X+25 落在槽外 5px → 列 >0
	boxes := []LineBox{{Line: 0, X: 100, Y: 0, W: 200, H: 22, GutterWidth: 20}}
	_, col1, _ := HitTestLineBox(boxes, 125, 10, st) // relX=5
	// GutterWidth=100：同样 x=X+25 落在槽内 → 列 0
	boxes[0].GutterWidth = 100
	_, col2, _ := HitTestLineBox(boxes, 125, 10, st) // relX<0 → 0
	if col1 <= 0 {
		t.Fatalf("小 gutter 下 relX=5 应得到列>0，实际 %d", col1)
	}
	if col2 != 0 {
		t.Fatalf("大 gutter 下应等价列 0，实际 %d", col2)
	}
}

// TestConnectedEditor_PointerDragStateMachine 验证拖拽状态机：
// down 起锚 → move 扩展选区 → up 复位；up 后的 move 不再扩展选区。
func TestConnectedEditor_PointerDragStateMachine(t *testing.T) {
	boxes := func() []LineBox {
		return []LineBox{
			{Line: 0, X: 0, Y: 0, W: 300, H: 22, GutterWidth: 0},
			{Line: 1, X: 0, Y: 22, W: 300, H: 22, GutterWidth: 0},
		}
	}
	// 两行各 3 字符：PickColumn 按字符宽度换算，用行首行尾做确定性断言
	ce := NewConnectedEditor("aaa\nbbb", boxes, TextCommandEnv{})
	ce.State().SetText("aaa\nbbb")
	// down 在第一行行首（x=0,y=10）→ 光标 col 0，锚点 0
	ce.OnEvent(EditorCommand{Kind: EditorCmdPointer, X: 0, Y: 10, Detail: 1, CharIndex: -1})
	// move 到第二行行尾（x=299,y=30）→ 扩展选区跨两行
	ce.OnEvent(EditorCommand{Kind: EditorCmdPointerSel, X: 299, Y: 30, CharIndex: -1})
	sel := ce.State().SelectedText()
	if sel == "" {
		t.Fatal("drag move 应扩展出非空选区")
	}
	// up 复位
	ce.OnEvent(EditorCommand{Kind: EditorCmdPointerUp})
	// 再次 move 时已非拖拽态：不应改变选区
	before := ce.State().SelectedText()
	ce.OnEvent(EditorCommand{Kind: EditorCmdPointerSel, X: 10, Y: 10, CharIndex: -1})
	after := ce.State().SelectedText()
	if before != after {
		t.Fatalf("pointer_up 后 move 不应再扩展选区，before=%q after=%q", before, after)
	}
}

// TestConnectedEditor_ShiftClick 验证 Shift+点击扩展选区（保留锚点）。
func TestConnectedEditor_ShiftClick(t *testing.T) {
	boxes := func() []LineBox {
		return []LineBox{
			{Line: 0, X: 0, Y: 0, W: 300, H: 22, GutterWidth: 0},
			{Line: 1, X: 0, Y: 22, W: 300, H: 22, GutterWidth: 0},
		}
	}
	ce := NewConnectedEditor("aaa\nbbb", boxes, TextCommandEnv{})
	ce.State().SetText("aaa\nbbb")
	ce.OnEvent(EditorCommand{Kind: EditorCmdPointer, X: 0, Y: 10, Detail: 1, CharIndex: -1}) // 锚点在首位
	ce.OnEvent(EditorCommand{Kind: EditorCmdPointer, X: 299, Y: 30, Detail: 1, Shift: true, CharIndex: -1})
	if ce.State().SelectedText() == "" {
		t.Fatal("Shift+点击应扩展出非空选区")
	}
}

// TestConnectedEditor_CharIndexOverridesGeometry 验证字级命中优先于几何命中：
// 渲染层 cluster 表算出的 CharIndex（rune 列）应覆盖 PickColumn 的两档估算结果。
// 这是混排/emoji 光标精准的核心保证。
func TestConnectedEditor_CharIndexOverridesGeometry(t *testing.T) {
	boxes := func() []LineBox {
		return []LineBox{{Line: 0, X: 0, Y: 0, W: 300, H: 22, GutterWidth: 0}}
	}
	ce := NewConnectedEditor("Hi你好", boxes, TextCommandEnv{})
	ce.State().SetText("Hi你好")
	// x=0 几何会算到列 0；但渲染层实测 CharIndex=3（点在「好」前）应胜出。
	ce.OnEvent(EditorCommand{Kind: EditorCmdPointer, X: 0, Y: 10, Detail: 1, CharIndex: 3})
	if col := ce.State().Col(); col != 3 {
		t.Fatalf("CharIndex=3 应覆盖几何命中，实际 col=%d", col)
	}
	// CharIndex=-1 时回退几何命中：x 很大 → 列落在行尾。
	ce.OnEvent(EditorCommand{Kind: EditorCmdPointer, X: 299, Y: 10, Detail: 1, CharIndex: -1})
	if col := ce.State().Col(); col <= 0 {
		t.Fatalf("CharIndex=-1 应回退几何命中，几何列应 >0，实际 col=%d", col)
	}
}

// TestNewEmptyEditorState 验证空编辑器构造函数不填默认示例。
func TestNewEmptyEditorState(t *testing.T) {
	st := NewEmptyEditorState()
	if got := st.Text(); got != "" {
		t.Fatalf("NewEmptyEditorState 应为空文本，实际 %q", got)
	}
	// 对照：NewEditorState("") 仍是默认示例
	if got := NewEditorState("").Text(); got == "" {
		t.Fatal("NewEditorState(\"\") 应保持默认示例语义")
	}
}

// TestEditorState_TextRevision 验证文本版本号只在内容真变化时递增。
func TestEditorState_TextRevision(t *testing.T) {
	st := NewEmptyEditorState()
	r0 := st.TextRevision()
	st.MoveEx(0, 1, false) // 纯光标移动
	if st.TextRevision() != r0 {
		t.Fatal("纯光标移动不应递增 textRevision")
	}
	st.SetCursor(0, 0)
	st.Insert("x") // 内容变化
	if st.TextRevision() != r0+1 {
		t.Fatalf("插入应递增 textRevision 一次，r0=%d now=%d", r0, st.TextRevision())
	}
	st.Undo() // 撤销也是内容变化
	if st.TextRevision() != r0+2 {
		t.Fatalf("Undo 应再递增一次，now=%d", st.TextRevision())
	}
}

// TestConnectedEditor_OnChangeNoTextScanOnNav 验证纯导航时不调用 Text()（用 revision 门控）。
func TestConnectedEditor_OnChangeNoTextScanOnNav(t *testing.T) {
	ed := NewConnectedEditorWithState(NewEmptyEditorState(), nil, TextCommandEnv{})
	calls := 0
	ed.SetOnChange(func(string) { calls++ })
	// 纯导航：revision 不变 → onChange 不触发
	ed.OnEvent(EditorCommand{Kind: EditorCmdMove, DCol: 1})
	if calls != 0 {
		t.Fatalf("纯导航不应触发 onChange，实际 %d 次", calls)
	}
	// 内容变化：触发一次
	ed.OnEvent(EditorCommand{Kind: EditorCmdText, TextCommand: TextCommand{Kind: CmdCommit, Text: "a"}})
	if calls != 1 {
		t.Fatalf("内容变化应触发一次 onChange，实际 %d 次", calls)
	}
}

// TestConnectedEditor_HitOwnerBinding 验证 Editor 的 NodeID+CharIndex 归属校验：
// 新后端（HitProbed=true）下，字级列只有在命中文本所属行节点（HitOwnerID）与
// 几何命中行盒 NodeID 一致时才被采信；命中旁边普通 Text / 别的编辑器 / 无 nid 时
// 一律回退几何 PickColumn，绝不让不属于本行的字级命中移动本行光标。
func TestConnectedEditor_HitOwnerBinding(t *testing.T) {
	boxes := func() []LineBox {
		// 行盒 nid=11，几何：点 x=0 落在列 0。
		return []LineBox{{Line: 0, X: 0, Y: 0, W: 300, H: 22, NodeID: "11"}}
	}
	const src = "Hi你好"
	newEd := func() *ConnectedEditor {
		ed := NewConnectedEditor(src, boxes, TextCommandEnv{})
		ed.State().SetText(src)
		return ed
	}
	click := func(ed *ConnectedEditor, owner string, probed bool, charIndex int) {
		ed.OnEvent(EditorCommand{
			Kind: EditorCmdPointer, X: 0, Y: 10, Detail: 1,
			CharIndex: charIndex, HitOwnerID: owner, HitProbed: probed,
		})
	}

	t.Run("归属一致采信字级列", func(t *testing.T) {
		ed := newEd()
		click(ed, "11", true, 3) // 命中文本属于行盒 11 → 用 CharIndex=3
		if col := ed.State().Col(); col != 3 {
			t.Fatalf("owner 匹配应采信字级列 3，实际 col=%d", col)
		}
	})

	t.Run("命中普通文本回退几何", func(t *testing.T) {
		ed := newEd()
		click(ed, "", true, 3) // 命中普通 Text（无 editor 行祖先）
		if col := ed.State().Col(); col != 0 {
			t.Fatalf("owner 为空应回退几何列 0，实际 col=%d", col)
		}
	})

	t.Run("命中别行/别的编辑器回退几何", func(t *testing.T) {
		ed := newEd()
		click(ed, "999", true, 3) // 命中别的行节点
		if col := ed.State().Col(); col != 0 {
			t.Fatalf("owner 不匹配应回退几何列 0，实际 col=%d", col)
		}
	})

	t.Run("未提供行盒nid回退几何", func(t *testing.T) {
		ed := NewConnectedEditor(src, func() []LineBox {
			return []LineBox{{Line: 0, X: 0, Y: 0, W: 300, H: 22}} // NodeID 空
		}, TextCommandEnv{})
		ed.State().SetText(src)
		click(ed, "11", true, 3) // 无法比对 nid → 回退几何
		if col := ed.State().Col(); col != 0 {
			t.Fatalf("行盒无 nid 应回退几何列 0，实际 col=%d", col)
		}
	})

	t.Run("老wire维持字级列", func(t *testing.T) {
		ed := newEd()
		// HitProbed=false（老后端/未升级装配层）：维持原行为，CharIndex>=0 直接用。
		ed.OnEvent(EditorCommand{
			Kind: EditorCmdPointer, X: 0, Y: 10, Detail: 1, CharIndex: 3,
		})
		if col := ed.State().Col(); col != 3 {
			t.Fatalf("老 wire 应维持字级列 3，实际 col=%d", col)
		}
	})
}
