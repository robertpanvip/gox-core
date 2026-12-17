package widgets

import (
	"testing"
)

// 本文件覆盖通用文本命令适配器 ApplyTextCommand：验证「一份语义、多端共用」。
// 重点守卫三类老问题根治：IME 整串落地（不逐字符）、组字不进文档、key_command 归一不双重触发。

func TestAdapterCommitWholeChineseString(t *testing.T) {
	st := NewEditorState("")
	st.SetText("")
	st.SetCursor(0, 0)
	env := TextCommandEnv{}

	// 组字期：preedit 只显示，不进文档。
	if !ApplyTextCommand(st, TextCommand{Kind: CmdPreedit, Text: "zhong"}, env) {
		t.Fatal("preedit 应被消费")
	}
	if got := st.Text(); got != "" {
		t.Fatalf("preedit 不应进文档, got %q", got)
	}
	if !st.HasPreedit() || st.PreeditText() != "zhong" {
		t.Fatalf("组字串应可见, has=%v text=%q", st.HasPreedit(), st.PreeditText())
	}

	// 上屏：整串一次落地（先清组字），5 个汉字一个不少。
	if !ApplyTextCommand(st, TextCommand{Kind: CmdCommit, Text: "中文输入法"}, env) {
		t.Fatal("commit 应被消费")
	}
	if got := st.Text(); got != "中文输入法" {
		t.Errorf("整串提交应完整落地, got %q (runes=%d)", got, len([]rune(got)))
	}
	if st.HasPreedit() {
		t.Error("commit 后组字串应清空")
	}
}

func TestAdapterCommitReplacesSelection(t *testing.T) {
	st := NewEditorState("hello world")
	st.SelectAll()
	ApplyTextCommand(st, TextCommand{Kind: CmdCommit, Text: "替换文本"}, TextCommandEnv{})
	if got := st.Text(); got != "替换文本" {
		t.Errorf("commit 应替换选区, got %q", got)
	}
}

func TestAdapterBackspace(t *testing.T) {
	st := NewEditorState("abc")
	st.SetCursor(0, 3)
	ApplyTextCommand(st, TextCommand{Kind: CmdBackspace}, TextCommandEnv{})
	if got := st.Text(); got != "ab" {
		t.Errorf("backspace 应删光标前一个字符, got %q", got)
	}

	// 有选区时退格删整段选区。
	st2 := NewEditorState("abcde")
	st2.SetCursor(0, 1)
	st2.ExtendTo(0, 4)
	ApplyTextCommand(st2, TextCommand{Kind: CmdBackspace}, TextCommandEnv{})
	if got := st2.Text(); got != "ae" {
		t.Errorf("backspace 应删选区, got %q", got)
	}
}

func TestAdapterKeyCommands(t *testing.T) {
	// copy：把选区文本写入注入的剪贴板。
	st := NewEditorState("copy me")
	st.SelectAll()
	var clipboard string
	env := TextCommandEnv{
		ClipboardSet: func(s string) { clipboard = s },
		ClipboardGet: func() string { return "pasted" },
	}
	if !ApplyTextCommand(st, TextCommand{Kind: CmdKey, Command: CmdCopy}, env) {
		t.Fatal("copy 应被消费")
	}
	if clipboard != "copy me" {
		t.Errorf("copy 应写剪贴板, got %q", clipboard)
	}

	// cut：写剪贴板 + 删选区。
	st2 := NewEditorState("cut me")
	st2.SelectAll()
	ApplyTextCommand(st2, TextCommand{Kind: CmdKey, Command: CmdCut}, env)
	if clipboard != "cut me" || st2.Text() != "" {
		t.Errorf("cut: clipboard=%q text=%q", clipboard, st2.Text())
	}

	// paste：优先用载荷，载荷空则从 env 读。
	st3 := NewEditorState("")
	st3.SetText("")
	ApplyTextCommand(st3, TextCommand{Kind: CmdKey, Command: CmdPaste, ClipboardData: "载荷文本"}, env)
	if got := st3.Text(); got != "载荷文本" {
		t.Errorf("paste 应用载荷, got %q", got)
	}
	st4 := NewEditorState("")
	st4.SetText("")
	ApplyTextCommand(st4, TextCommand{Kind: CmdKey, Command: CmdPaste}, env)
	if got := st4.Text(); got != "pasted" {
		t.Errorf("paste 载荷空应回退 env.ClipboardGet, got %q", got)
	}
}

func TestAdapterUndoRedo(t *testing.T) {
	st := NewEditorState("")
	st.SetText("")
	ApplyTextCommand(st, TextCommand{Kind: CmdCommit, Text: "一次"}, TextCommandEnv{})
	ApplyTextCommand(st, TextCommand{Kind: CmdCommit, Text: "两次"}, TextCommandEnv{})
	if got := st.Text(); got != "一次两次" {
		t.Fatalf("初始文本应拼接, got %q", got)
	}
	ApplyTextCommand(st, TextCommand{Kind: CmdKey, Command: CmdUndo}, TextCommandEnv{})
	if got := st.Text(); got != "一次" {
		t.Errorf("undo 应回退一步, got %q", got)
	}
	ApplyTextCommand(st, TextCommand{Kind: CmdKey, Command: CmdRedo}, TextCommandEnv{})
	if got := st.Text(); got != "一次两次" {
		t.Errorf("redo 应前进一步, got %q", got)
	}
}

func TestAdapterEscapeClearsCompositionSelection(t *testing.T) {
	st := NewEditorState("abc")
	st.SelectAll()
	ApplyTextCommand(st, TextCommand{Kind: CmdPreedit, Text: "x"}, TextCommandEnv{})
	escaped := false
	env := TextCommandEnv{Escape: func() { escaped = true }}
	if !ApplyTextCommand(st, TextCommand{Kind: CmdKey, Command: CmdEscape}, env) {
		t.Fatal("escape 应被消费")
	}
	if st.HasPreedit() {
		t.Error("escape 应清组字")
	}
	if !escaped {
		t.Error("escape 应回调应用层")
	}
}

// TestInputTargetBindsToItsOwnNode 验证 InputTarget 的所有编辑动作都绑定到自身
// Node 的 InputState 实例，而不依赖全局焦点 fallback。这是阶段1实例化在
// InputTarget 适配层留的裂缝修复：过去 ClearPreedit/SelectAll/SelectedText/
// ClearSelection 走 focusState()，与带 node 的 CommitText/Backspace 等操作错实例。
func TestInputTargetBindsToItsOwnNode(t *testing.T) {
	nodeA, valA := newEditNode(t, "target-adapter-A", "abcdef")
	nodeB, valB := newEditNode(t, "target-adapter-B", "XYZ")

	targetA := &InputTarget{Node: nodeA, Value: valA}
	targetB := &InputTarget{Node: nodeB, Value: valB}
	stA := stateForID("target-adapter-A")
	stB := stateForID("target-adapter-B")

	// 选区/提交类命令只认 target.Node；组字类命令（InputPreedit）按既有语义
	// 要求目标节点处于焦点，这里显式 Focus(A) 后再发组字。
	Blur()

	// A 上选区 + 复制：应读 A 的选中文本，而非 fallback/B。
	targetA.SelectAll()
	env := TextCommandEnv{}
	ApplyTextCommand(targetA, TextCommand{Kind: CmdKey, Command: CmdCopy}, env)
	if !stA.HasSelection() {
		t.Error("A 应处于全选态（作用于自身实例）")
	}
	if stB.HasSelection() {
		t.Error("B 不应被 A 的 SelectAll 影响")
	}
	if got := targetA.SelectedText(); got != "abcdef" {
		t.Errorf("A 选中文本 want %q, got %q", "abcdef", got)
	}
	if got := targetB.SelectedText(); got != "" {
		t.Errorf("B 应无选区, got %q", got)
	}

	// A 组字然后清除：只清 A，不动 B。（组字需目标处于焦点）
	Focus(nodeA)
	ApplyTextCommand(targetA, TextCommand{Kind: CmdPreedit, Text: "拼音"}, env)
	if got := stA.PreeditText(); got != "拼音" {
		t.Errorf("A 组字串 want %q, got %q", "拼音", got)
	}
	ApplyTextCommand(targetA, TextCommand{Kind: CmdKey, Command: CmdEscape}, env)
	if stA.PreeditText() != "" {
		t.Error("Escape 应清 A 的组字串")
	}
	if stA.HasSelection() {
		t.Error("Escape 应清 A 的选区")
	}
	if stB.HasSelection() {
		t.Error("B 不应被 A 的 Escape 影响")
	}

	// B 独立编辑（整串提交走 CommitText→InputPasteAt，带 node）。
	// B 无选区、光标未定位 → commit 按既有语义追加到末尾。
	ApplyTextCommand(targetB, TextCommand{Kind: CmdCommit, Text: "新值"}, env)
	if got := valB(); got != "XYZ新值" {
		t.Errorf("B 提交 want %q, got %q", "XYZ新值", got)
	}
	if got := valA(); got != "abcdef" {
		t.Errorf("A 不应被 B 的提交影响, got %q", got)
	}
}

// TestAdapterPreeditRange 验证 ime_preedit 的候选选中区间（winit Ime::Preedit
// 第二参）经 ApplyTextCommand 贯通到 target：Editor 与 Input 两侧都要能读到。
// 这是 preedit range 从协议到 Core 打通的核心断言。
func TestAdapterPreeditRange(t *testing.T) {
	t.Run("Editor-带sel", func(t *testing.T) {
		st := NewEditorState("")
		st.SetText("")
		st.SetCursor(0, 0)
		// "ni hao" 的候选选中 [2,5)（rune）——模拟用户选中某个候选词。
		if !ApplyTextCommand(st, TextCommand{Kind: CmdPreedit, Text: "nihao", SelStart: 2, SelEnd: 5}, TextCommandEnv{}) {
			t.Fatal("preedit 应被消费")
		}
		if st.PreeditText() != "nihao" {
			t.Errorf("preedit 文本 want nihao, got %q", st.PreeditText())
		}
		a, b := st.PreeditSel()
		if a != 2 || b != 5 {
			t.Errorf("Editor PreeditSel want (2,5), got (%d,%d)", a, b)
		}
		if st.Text() != "" {
			t.Errorf("preedit 不应进文档, got %q", st.Text())
		}
	})

	t.Run("Editor-无sel回退", func(t *testing.T) {
		st := NewEditorState("")
		// 协议约定 -1=未提供（Rust 无 winit cursor 时明确发 -1）。
		// 无 sel 走旧 SetPreedit，sel 保持 -1。
		ApplyTextCommand(st, TextCommand{Kind: CmdPreedit, Text: "zhong", SelStart: -1, SelEnd: -1}, TextCommandEnv{})
		a, b := st.PreeditSel()
		if a != -1 || b != -1 {
			t.Errorf("无 sel 时 PreeditSel want (-1,-1), got (%d,%d)", a, b)
		}
	})

	t.Run("Editor-清空后sel复位", func(t *testing.T) {
		st := NewEditorState("")
		ApplyTextCommand(st, TextCommand{Kind: CmdPreedit, Text: "x", SelStart: 0, SelEnd: 1}, TextCommandEnv{})
		ApplyTextCommand(st, TextCommand{Kind: CmdPreedit, Text: "", SelStart: -1, SelEnd: -1}, TextCommandEnv{})
		a, b := st.PreeditSel()
		if a != -1 || b != -1 {
			t.Errorf("空 preedit 后 PreeditSel want (-1,-1), got (%d,%d)", a, b)
		}
	})

	t.Run("Editor-多字节byte转rune", func(t *testing.T) {
		st := NewEditorState("")
		// preedit "A你😀"，wire 传 byte offset [1,5)：覆盖 "你"（byte 1..4，rune 1）。
		// 经集中转换层 byte→rune 后，PreeditSel 应为 rune [1,2)。
		if !ApplyTextCommand(st, TextCommand{Kind: CmdPreedit, Text: "A你😀", SelStart: 1, SelEnd: 5}, TextCommandEnv{}) {
			t.Fatal("preedit 应被消费")
		}
		a, b := st.PreeditSel()
		if a != 1 || b != 2 {
			t.Errorf("byte[1,5) 应转 rune[1,2), got (%d,%d)", a, b)
		}
	})

	t.Run("Input-带sel", func(t *testing.T) {
		Blur()
		defer Blur()
		_, box, _ := newSelInput(t, "cmd-preedit-range", "")
		target := &InputTarget{Node: box, Value: func() string { return "" }}
		if !ApplyTextCommand(target, TextCommand{Kind: CmdPreedit, Text: "nihao", SelStart: 2, SelEnd: 5}, TextCommandEnv{}) {
			t.Fatal("preedit 应被消费")
		}
		st := stateOfNode(box)
		if st.PreeditText() != "nihao" {
			t.Errorf("preedit 文本 want nihao, got %q", st.PreeditText())
		}
		a, b := st.PreeditSel()
		if a != 2 || b != 5 {
			t.Errorf("Input PreeditSel want (2,5), got (%d,%d)", a, b)
		}
	})
}

// TestInputTargetNilNodeNoop 验证 Node 缺失时全方法安全 no-op。
func TestInputTargetNilNodeNoop(t *testing.T) {
	target := &InputTarget{}
	target.ClearPreedit()
	target.SelectAll()
	target.ClearSelection()
	target.Backspace()
	target.DeleteForward()
	target.DeleteSelection()
	if got := target.SelectedText(); got != "" {
		t.Errorf("nil node SelectedText want empty, got %q", got)
	}
}
