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
	// 全选区间
	if a, h := planSelectAll(5); a != 0 || h != 5 {
		t.Errorf("selectAll = (%d,%d)", a, h)
	}
}

// ropeToOffset 把 Editor helper 返回的 (line,col) 换算成全文 rune offset，便于对比。
func ropeToOffset(r *Rope.Rope, ln int, col int) int {
	return r.LineColToOffset(ln, col)
}

// TestSharedPlanMatchesEditorRope 验证「共享 plan 决策 + Rope 应用」与 Editor 现有
// rope helper 在纯文本与新光标位置上等价——这是 Editor 切换到共享原语的安全前提。
func TestSharedPlanMatchesEditorRope(t *testing.T) {
	texts := []struct {
		name, value string
		ln, col     int
		ins         string
	}{
		{"单行中插入", "abcdef", 0, 2, "XY"},
		{"多行行首插入", "abc\ndef", 1, 0, "中"},
		{"多行行尾插入", "abc\ndef", 0, 3, "!"},
		{"CJK 插入", "中文abc", 0, 1, "X"},
	}
	for _, c := range texts {
		t.Run(c.name, func(t *testing.T) {
			r := Rope.Of(c.value)
			n := r.RuneLen()
			off := r.LineColToOffset(c.ln, c.col)
			// 现有 Editor helper
			wantR, wantCol := ropeInsertText(r, c.ln, c.col, c.ins)
			wantOff := ropeToOffset(wantR, c.ln, wantCol)
			// 共享原语
			gotR, gotOff := editInsertRope(r, n, off, off, c.ins)
			if gotR.String() != wantR.String() {
				t.Errorf("insert 文本不一致: 现有=%q 共享=%q", wantR.String(), gotR.String())
			}
			if gotOff != wantOff {
				t.Errorf("insert 光标 offset 不一致: 现有=%d 共享=%d", wantOff, gotOff)
			}
		})
	}

	// 退格：含行首并入上一行
	bsCases := []struct {
		name, value string
		ln, col     int
	}{
		{"行内退格", "abcdef", 0, 3},
		{"行首退格并上一行", "abc\ndef", 1, 0},
	}
	for _, c := range bsCases {
		t.Run(c.name, func(t *testing.T) {
			r := Rope.Of(c.value)
			off := r.LineColToOffset(c.ln, c.col)
			wantR, wantLn, wantCol := ropeBackspaceAt(r, c.ln, c.col)
			wantOff := ropeToOffset(wantR, wantLn, wantCol)
			gotR, gotOff := editBackspaceRope(r, r.RuneLen(), off, off, off)
			if gotR.String() != wantR.String() {
				t.Errorf("backspace 文本不一致: 现有=%q 共享=%q", wantR.String(), gotR.String())
			}
			if gotOff != wantOff {
				t.Errorf("backspace 光标 offset 不一致: 现有=%d 共享=%d", wantOff, gotOff)
			}
		})
	}

	// 前向删：含行尾并入下一行
	dfCases := []struct {
		name, value string
		ln, col     int
	}{
		{"行内前向删", "abcdef", 0, 2},
		{"行尾前向删并下一行", "abc\ndef", 0, 3},
	}
	for _, c := range dfCases {
		t.Run(c.name, func(t *testing.T) {
			r := Rope.Of(c.value)
			off := r.LineColToOffset(c.ln, c.col)
			wantR, wantCol := ropeDeleteForward(r, c.ln, c.col)
			wantLn := c.ln
			wantOff := ropeToOffset(wantR, wantLn, wantCol)
			gotR, gotOff := editDeleteForwardRope(r, r.RuneLen(), off, off, off)
			if gotR.String() != wantR.String() {
				t.Errorf("delete 文本不一致: 现有=%q 共享=%q", wantR.String(), gotR.String())
			}
			if gotOff != wantOff {
				t.Errorf("delete 光标 offset 不一致: 现有=%d 共享=%d", wantOff, gotOff)
			}
		})
	}
}
