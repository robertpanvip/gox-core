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
