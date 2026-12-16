package widgets

import (
	"testing"

	Rope "github.com/robertpanvip/gox-core/runtime/rope"
	scene "github.com/robertpanvip/gox-core/runtime/scene"
)

// 构造一个带 gx-input-id 的 input 节点，onInput handler 把编辑结果写回 props.value，
// 从而让现有 InputCharAt 等函数能像真实组件那样跑通（dispatchText → handler 回写）。
func newEditNode(t *testing.T, id, value string) (*scene.Node, func() string) {
	t.Helper()
	n := &scene.Node{Kind: "input", Props: map[string]any{"gx-input-id": id, "value": value}}
	n.Handlers = map[string]any{
		"onInput": BindInput(func(s string) { n.Props["value"] = s }),
	}
	get := func() string {
		v, _ := n.Props["value"].(string)
		return v
	}
	return n, get
}

// TestSharedEditDrivesInput 验证 Input 的编辑函数（现已改走共享原语）产生正确文本与光标。
// 这是行为断言：不依赖任何被替代的旧实现，直接锁定期望结果，防止回归。
func TestSharedEditDrivesInput(t *testing.T) {
	t.Run("插入-空框", func(t *testing.T) {
		n, get := newEditNode(t, "se-ins0", "")
		InputCharAt(n, 'a')
		if get() != "a" {
			t.Errorf("want %q, got %q", "a", get())
		}
		if got := stateForID("se-ins0").CaretCol(); got != 1 {
			t.Errorf("caret want 1, got %d", got)
		}
	})
	t.Run("插入-选区替换", func(t *testing.T) {
		n, get := newEditNode(t, "se-ins1", "abcdef")
		st := stateForID("se-ins1")
		st.SetSelection("abcdef", 1, 4)
		InputCharAt(n, 'X')
		if get() != "aXef" {
			t.Errorf("want %q, got %q", "aXef", get())
		}
		if got := st.CaretCol(); got != 2 {
			t.Errorf("caret want 2, got %d", got)
		}
	})
	t.Run("退格-末尾", func(t *testing.T) {
		n, get := newEditNode(t, "se-bs1", "abc")
		stateForID("se-bs1").SetCaretColumn("abc", 3)
		InputBackspaceAt(n)
		if get() != "ab" {
			t.Errorf("want %q, got %q", "ab", get())
		}
	})
	t.Run("退格-列0无动作", func(t *testing.T) {
		n, get := newEditNode(t, "se-bs0", "abc")
		stateForID("se-bs0").SetCaretColumn("abc", 0)
		InputBackspaceAt(n)
		if get() != "abc" {
			t.Errorf("want %q, got %q", "abc", get())
		}
	})
	t.Run("退格-选区", func(t *testing.T) {
		n, get := newEditNode(t, "se-bss", "abcdef")
		st := stateForID("se-bss")
		st.SetSelection("abcdef", 1, 4)
		InputBackspaceAt(n)
		if get() != "aef" {
			t.Errorf("want %q, got %q", "aef", get())
		}
	})
	t.Run("前向删-中间", func(t *testing.T) {
		n, get := newEditNode(t, "se-df1", "abcdef")
		stateForID("se-df1").SetCaretColumn("abcdef", 2)
		InputDeleteAt(n)
		if get() != "abdef" {
			t.Errorf("want %q, got %q", "abdef", get())
		}
	})
	t.Run("前向删-末尾无动作", func(t *testing.T) {
		n, get := newEditNode(t, "se-df0", "abc")
		stateForID("se-df0").SetCaretColumn("abc", 3)
		InputDeleteAt(n)
		if get() != "abc" {
			t.Errorf("want %q, got %q", "abc", get())
		}
	})
	t.Run("粘贴-选区替换", func(t *testing.T) {
		n, get := newEditNode(t, "se-pa1", "abcdef")
		st := stateForID("se-pa1")
		st.SetSelection("abcdef", 1, 4)
		InputPasteAt(n, "XYZ")
		if get() != "aXYZef" {
			t.Errorf("want %q, got %q", "aXYZef", get())
		}
		if got := st.CaretCol(); got != 4 {
			t.Errorf("caret want 4, got %d", got)
		}
	})
}

// TestEditPlanDecisions 直接验证共享决策函数（端到端函数）在边界场景的正确性。
func TestEditPlanDecisions(t *testing.T) {
	// 空文本插入
	if next, caret, changed := editInsertString("", -1, -1, "中"); next != "中" || caret != 1 || !changed {
		t.Errorf("insert empty = (%q,%d,%v)", next, caret, changed)
	}
	// 空串插入无变更
	if _, _, changed := editInsertString("abc", 1, 1, ""); changed {
		t.Error("insert empty text should be no-op")
	}
	// 退格选区优先
	if next, caret, changed := editBackspaceString("abcdef", 1, 4, 4); next != "aef" || caret != 1 || !changed {
		t.Errorf("backspace sel = (%q,%d,%v)", next, caret, changed)
	}
	// 前向删越界夹紧
	if next, _, changed := editDeleteForwardString("abc", 9, 9, 9); changed || next != "abc" {
		t.Errorf("delete OOB = (%q,%v)", next, changed)
	}
	// 选区删除：删中间选区，光标落选区起点
	if next, caret, changed := editDeleteSelectionString("abcdef", 1, 4); next != "aef" || caret != 1 || !changed {
		t.Errorf("deleteSelection = (%q,%d,%v)", next, caret, changed)
	}
	// 选区删除：无选区 no-op
	if next, caret, changed := editDeleteSelectionString("abc", 2, 2); changed || next != "abc" || caret != 0 {
		t.Errorf("deleteSelection no-sel = (%q,%d,%v)", next, caret, changed)
	}
	// 选区删除：越界夹紧到 [0,n]
	if next, _, changed := editDeleteSelectionString("abc", -3, 99); !changed || next != "" {
		t.Errorf("deleteSelection OOB = (%q,%v)", next, changed)
	}
	// 全选区间
	if a, h := planSelectAll(5); a != 0 || h != 5 {
		t.Errorf("selectAll = (%d,%d)", a, h)
	}
}

// TestEditDeleteSelectionRope 验证 Rope 版选区删除与 String 版同源同结果。
func TestEditDeleteSelectionRope(t *testing.T) {
	cases := []struct {
		value, want string
		s, e        int
		wantCaret   int
		wantChanged bool
	}{
		{"abcdef", "aef", 1, 4, 1, true},
		{"abc\ndef", "abef", 2, 5, 2, true}, // 跨行选区：删 "c\nd"
		{"abc", "abc", 2, 2, 0, false},      // 无选区 no-op
	}
	for _, c := range cases {
		r := Rope.Of(c.value)
		nr, caret := editDeleteSelectionRope(r, Rope.Of(c.value).RuneLen(), c.s, c.e)
		if got := nr.String(); got != c.want {
			t.Errorf("deleteSelectionRope(%q,%d,%d) = %q, want %q", c.value, c.s, c.e, got, c.want)
		}
		if c.wantChanged && caret != c.wantCaret {
			t.Errorf("caret = %d, want %d", caret, c.wantCaret)
		}
	}
}

// TestWordBoundarySharedByEditorAndInput 锁定已下沉到共享层的词边界函数：
// Editor（SelectWord）与单行 Input（双击选词）都调这两个函数，口径必须一致。
func TestWordBoundarySharedByEditorAndInput(t *testing.T) {
	// 词字符口径：ASCII 字母数字/下划线 + CJK 全角。
	for _, r := range []rune{'a', 'Z', '0', '_', '中', '你'} {
		if !isWordRune(r) {
			t.Errorf("isWordRune(%q) 应为 true", r)
		}
	}
	for _, r := range []rune{' ', '.', '\n'} {
		if isWordRune(r) {
			t.Errorf("isWordRune(%q) 应为 false", r)
		}
	}
	// 英文词区间：落在词内任一点取整个词。
	if s, e := wordRunAt("hello world foo", 8); s != 6 || e != 11 {
		t.Errorf("wordRunAt(world) = (%d,%d) want (6,11)", s, e)
	}
	// 词尾空格优先取左侧词。
	if s, e := wordRunAt("hello world foo", 11); s != 6 || e != 11 {
		t.Errorf("wordRunAt(词尾空格) = (%d,%d) want (6,11)", s, e)
	}
	// CJK 连续串算一个词。
	if s, e := wordRunAt("你好 world", 1); s != 0 || e != 2 {
		t.Errorf("wordRunAt(CJK) = (%d,%d) want (0,2)", s, e)
	}
	// 空串。
	if s, e := wordRunAt("", 0); s != 0 || e != 0 {
		t.Errorf("wordRunAt(空) = (%d,%d) want (0,0)", s, e)
	}
}

// TestEditorCommandsUseSharedDecisions 是 Editor 切到共享原语后的行为断言。
// 直接构造 EditorState、下公开命令、断言文本与光标——不依赖任何 rope helper
// （它们内部已改走共享原语，对拍会退化成自己和自己比）。这些期望值来自切换前的
// string oracle，锁定多行合并 / CJK / 选区替换 / 边界 no-op 等关键语义。
func TestEditorCommandsUseSharedDecisions(t *testing.T) {
	// 插入：单行中段 / 多行行首 / CJK
	insCases := []struct {
		name, value, want string
		ln, col           int
		text              string
		wantLn, wantCol   int
	}{
		{"单行中段", "abcdef", "abXYcdef", 0, 2, "XY", 0, 4},
		{"多行行首", "abc\ndef", "abc\n中def", 1, 0, "中", 1, 1},
		{"多行行尾", "abc\ndef", "abc!\ndef", 0, 3, "!", 0, 4},
		{"CJK 内插", "中文abc", "中X文abc", 0, 1, "X", 0, 2},
	}
	for _, c := range insCases {
		t.Run("插入-"+c.name, func(t *testing.T) {
			st := NewEditorState(c.value)
			st.SetCursor(c.ln, c.col)
			st.Insert(c.text)
			if got := st.Text(); got != c.want {
				t.Errorf("text want %q, got %q", c.want, got)
			}
			if st.Line() != c.wantLn || st.Col() != c.wantCol {
				t.Errorf("cursor want (%d,%d), got (%d,%d)", c.wantLn, c.wantCol, st.Line(), st.Col())
			}
		})
	}

	// 退格：行内 / 行首并入上一行 / 列0 无动作
	bsCases := []struct {
		name, value, want string
		ln, col           int
		wantLn, wantCol   int
	}{
		{"行内", "abcdef", "abdef", 0, 3, 0, 2},
		{"行首并上一行", "abc\ndef", "abcdef", 1, 0, 0, 3},
		{"列0无动作", "abc", "abc", 0, 0, 0, 0},
	}
	for _, c := range bsCases {
		t.Run("退格-"+c.name, func(t *testing.T) {
			st := NewEditorState(c.value)
			st.SetCursor(c.ln, c.col)
			st.Backspace()
			if got := st.Text(); got != c.want {
				t.Errorf("text want %q, got %q", c.want, got)
			}
			if st.Line() != c.wantLn || st.Col() != c.wantCol {
				t.Errorf("cursor want (%d,%d), got (%d,%d)", c.wantLn, c.wantCol, st.Line(), st.Col())
			}
		})
	}

	// 前向删：行内 / 行尾并下一行 / 末尾无动作（保留光标位置）
	dfCases := []struct {
		name, value, want string
		ln, col           int
		wantLn, wantCol   int
	}{
		{"行内", "abcdef", "abdef", 0, 2, 0, 2},
		{"行尾并下一行", "abc\ndef", "abcdef", 0, 3, 0, 3},
		{"末尾无动作", "abc", "abc", 0, 3, 0, 3},
	}
	for _, c := range dfCases {
		t.Run("前向删-"+c.name, func(t *testing.T) {
			st := NewEditorState(c.value)
			st.SetCursor(c.ln, c.col)
			st.DeleteForward()
			if got := st.Text(); got != c.want {
				t.Errorf("text want %q, got %q", c.want, got)
			}
			if st.Line() != c.wantLn || st.Col() != c.wantCol {
				t.Errorf("cursor want (%d,%d), got (%d,%d)", c.wantLn, c.wantCol, st.Line(), st.Col())
			}
		})
	}

	// 粘贴：选区替换（一次完成删+插）
	st := NewEditorState("abcdef")
	st.SetSelect(0, 1)
	st.ExtendTo(0, 4)
	st.Paste("XYZ")
	if got := st.Text(); got != "aXYZef" {
		t.Errorf("粘贴选区替换 text want %q, got %q", "aXYZef", got)
	}
	if st.Line() != 0 || st.Col() != 4 {
		t.Errorf("粘贴 cursor want (0,4), got (%d,%d)", st.Line(), st.Col())
	}

	// 选区删除：Ctrl+X / Backspace(有选区) / DeleteForward(有选区) 三入口共用
	// planDeleteSelection，删除范围与光标落点（选区起点）保持一致。
	delCases := []struct {
		name, value, want string
		fl, fc, tl, tc    int
		invoke            string
		wantLn, wantCol   int
	}{
		{"Ctrl+X 单行", "abcdef", "aef", 0, 1, 0, 4, "delete", 0, 1},
		{"退格带选区", "abcdef", "aef", 0, 1, 0, 4, "backspace", 0, 1},
		{"前向删带选区", "abcdef", "aef", 0, 1, 0, 4, "forward", 0, 1},
		{"跨行选区", "abc\ndef", "abef", 0, 2, 1, 1, "delete", 0, 2},
	}
	for _, c := range delCases {
		t.Run("选区删除-"+c.name, func(t *testing.T) {
			st := NewEditorState(c.value)
			st.SetSelect(c.fl, c.fc)
			st.ExtendTo(c.tl, c.tc)
			switch c.invoke {
			case "delete":
				st.DeleteSelection()
			case "backspace":
				st.Backspace()
			case "forward":
				st.DeleteForward()
			}
			if got := st.Text(); got != c.want {
				t.Errorf("text want %q, got %q", c.want, got)
			}
			if st.Line() != c.wantLn || st.Col() != c.wantCol {
				t.Errorf("cursor want (%d,%d), got (%d,%d)", c.wantLn, c.wantCol, st.Line(), st.Col())
			}
		})
	}
	// 无选区：Ctrl+X 是 no-op。
	stNo := NewEditorState("abc")
	stNo.DeleteSelection()
	if got := stNo.Text(); got != "abc" {
		t.Errorf("无选区 DeleteSelection 应 no-op, got %q", got)
	}
}
