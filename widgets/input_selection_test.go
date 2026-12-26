package widgets

import (
	"testing"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
	"github.com/robertpanvip/gox-core/runtime/signal"
)

func newSelInput(t *testing.T, id, value string) (*scene.Instance, *scene.Node, signal.Signal[string]) {
	t.Helper()
	v := signal.New(value)
	inp := Input(InputProps{
		Id: signal.New(id), Value: v, Placeholder: signal.New(""),
		Width: signal.New("200"), Tone: signal.New(""), Icon: signal.New(""),
		OnInput: BindInput(func(s string) { v(s) }),
	})
	box := findKind(inp.Root(), "input")
	return inp, box, v
}

// TestInputSelectAllAndReplace 验证 Ctrl+A 全选后输入字符会替换整段文本。
func TestInputSelectAllAndReplace(t *testing.T) {
	Blur()
	defer Blur()
	inp, box, v := newSelInput(t, "sel-all", "abcdef")
	Focus(box)
	inp.Update()

	SelectAllInput(v())
	inp.Update()
	if !HasSelection() {
		t.Fatal("SelectAllInput 后应有选区")
	}
	if s, e := SelectionRange(v()); s != 0 || e != 6 {
		t.Fatalf("全选区间应为 0:6, got %d:%d", s, e)
	}

	InputCharAt(box, 'X')
	inp.Update()
	if got := v(); got != "X" {
		t.Errorf("全选后输入应替换整段, got %q", got)
	}
	if HasSelection() {
		t.Error("替换后选区应清空")
	}
}

// TestLegacyInputAPIsUseSharedEditPlan 验证 InputChar/InputBackspace 这两个兼容别名
// 已委托到共享编辑原语：存在选区时分别替换/删除选区，而非绕开旧实现直接拼串。
// 旧实现 InputChar = inputValue+ch、InputBackspace = 删末尾 rune，均会无视选区。
func TestLegacyInputAPIsUseSharedEditPlan(t *testing.T) {
	Blur()
	defer Blur()
	inp, box, v := newSelInput(t, "legacy-api", "abcdef")
	Focus(box)
	inp.Update()

	SetSelection(v(), 1, 4) // 选中 "bcd"
	inp.Update()
	InputChar(box, 'X') // 应替换选区为 "X"
	inp.Update()
	if got := v(); got != "aXef" {
		t.Errorf("InputChar 应经共享原语替换选区得到 aXef, got %q", got)
	}

	SetSelection(v(), 1, 2) // 在 "aXef" 中选中 "X"
	inp.Update()
	InputBackspace(box) // 应删除选区 "X"
	inp.Update()
	if got := v(); got != "aef" {
		t.Errorf("InputBackspace 应经共享原语删除选区得到 aef, got %q", got)
	}
}

// TestInputSelectionDelete 验证选中区间后 Backspace/Delete 删除整段选区。
func TestInputSelectionDelete(t *testing.T) {
	Blur()
	defer Blur()
	inp, box, v := newSelInput(t, "sel-del", "abcdef")
	Focus(box)
	inp.Update()

	SetSelection(v(), 1, 4) // 选中 "bcd"
	inp.Update()
	if got := SelectedText(v()); got != "bcd" {
		t.Fatalf("SelectedText 应为 bcd, got %q", got)
	}
	DeleteSelection(box)
	inp.Update()
	if got := v(); got != "aef" {
		t.Errorf("删除选区后应为 aef, got %q", got)
	}
	if got := stateForID("sel-del").CaretCol(); got != 1 {
		t.Errorf("删除选区后光标应落选区起点 1, got %d", got)
	}
}

// TestInputSelectionPaste 验证选区存在时粘贴替换选区内容。
func TestInputSelectionPaste(t *testing.T) {
	Blur()
	defer Blur()
	inp, box, v := newSelInput(t, "sel-paste", "hello world")
	Focus(box)
	inp.Update()

	SetSelection(v(), 6, 11) // 选中 "world"
	inp.Update()
	InputPasteAt(box, "gox")
	inp.Update()
	if got := v(); got != "hello gox" {
		t.Errorf("粘贴应替换选区, got %q", got)
	}
}

// TestInputSelectionRenderRange 验证选区区间以全局 rune 区间写入单文本 span 的
// selection-range 协议（正向/反向选区归一化为 [start,end)）。
func TestInputSelectionRenderRange(t *testing.T) {
	Blur()
	defer Blur()
	SetInputMetrics(7.15, 13.0)
	inp, box, v := newSelInput(t, "sel-render", "abcdef")
	Focus(box)
	inp.Update()
	// 正向选区 [1,5)：head=5 → 全区间 "1:5"
	SetSelection(v(), 1, 5)
	inp.Update()

	ranges := collectSelRanges(box)
	if len(ranges) != 1 || ranges[0] != "1:5" {
		t.Errorf("正向选区应为全局区间 1:5, got %v", ranges)
	}

	// 反向选区 [5,1)：anchor=5, head=1，归一化后仍为 "1:5"
	SetSelection(v(), 5, 1)
	inp.Update()
	ranges = collectSelRanges(box)
	if len(ranges) != 1 || ranges[0] != "1:5" {
		t.Errorf("反向选区应归一化为 1:5, got %v", ranges)
	}

	// 无选区：不写 selection-range
	SetCaretColumn(v(), 3)
	inp.Update()
	if ranges = collectSelRanges(box); len(ranges) != 0 {
		t.Errorf("无选区时不应有 selection-range, got %v", ranges)
	}
}

func collectSelRanges(box *scene.Node) []string {
	var out []string
	for _, c := range box.Children {
		if r, ok := c.Props["selection-range"].(string); ok && r != "" {
			out = append(out, r)
		}
	}
	return out
}

// TestInputMoveCaret 验证方向键移动光标与 Shift 扩展选区。
func TestInputMoveCaret(t *testing.T) {
	Blur()
	defer Blur()
	inp, box, v := newSelInput(t, "move-caret", "abcd")
	Focus(box)
	inp.Update()

	SetCaretColumn(v(), 1)
	inp.Update()
	MoveCaret(box, 1, false) // 右移到列 2
	inp.Update()
	if got := CaretColumn(); got != 2 {
		t.Fatalf("右移后光标列应为 2, got %d", got)
	}
	MoveCaret(box, 1, true) // Shift+右扩展到列 3
	inp.Update()
	if !HasSelection() {
		t.Fatal("扩展后应有选区")
	}
	if s, e := SelectionRange(v()); s != 2 || e != 3 {
		t.Fatalf("扩展选区应为 2:3, got %d:%d", s, e)
	}
}

// TestInputWindowTruncation 验证超长文本用 rune 窗口截断：
// scroll-left 恒 0（绕开 Rust 绘制期平移裁剪缺陷），显示子串随光标滚动。
func TestInputWindowTruncation(t *testing.T) {
	Blur()
	defer Blur()
	defer SetInputWindowCap(0)
	value := "abcdefghijklmnopqrst"
	inp, box, v := newSelInput(t, "window", value)
	Focus(box) // 实例化后需确立焦点：全局 API 与渲染都读该实例 state
	SetInputWindowCap(8)
	// 光标在末尾（未 pin）→ 窗口显示尾部 8 字符 p..t
	inp.Update()
	if got, _ := box.Props["scroll-left"].(string); got != "0.00" {
		t.Errorf("scroll-left 应恒为 0.00, got %q", got)
	}
	s, e := inputWindowBounds(value)
	if got := string([]rune(value)[s:e]); got != "mnopqrst" {
		t.Errorf("末尾窗口应为 mnopqrst, got %q", got)
	}
	// 光标移到开头 → 窗口显示头部 abcdefgh
	SetCaretColumn(v(), 0)
	inp.Update()
	s, e = inputWindowBounds(value)
	if got := string([]rune(value)[s:e]); got != "abcdefgh" {
		t.Errorf("头部窗口应为 abcdefgh, got %q", got)
	}
	// 显示子串的 selection-range 相对窗口（不在窗口内则为空）
	SetSelection(v(), 0, 3)
	inp.Update()
	if got := focusState().WindowedSelRange(value); got != "0:3" {
		t.Errorf("窗口选区应为 0:3, got %q", got)
	}
}
