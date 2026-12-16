package widgets

import (
	"testing"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
	"github.com/robertpanvip/gox-core/runtime/signal"
)

// caretSpans 返回 input 直接子节点里两个光标 span 的 width（前置/末尾），
// 以及文本 span、组字 span 在子节点序列中的索引，用于断言光标相对位置。
type caretLayout struct {
	startW, endW     any
	textIdx, preIdx  int // 文本/组字 span 在 input.Children 中的下标，-1 表示无
	startIdx, endIdx int // 前置/末尾光标 span 的下标，-1 表示无
}

func inputCaretLayout(inp *scene.Instance) caretLayout {
	box := findKind(inp.Root(), "input")
	l := caretLayout{textIdx: -1, preIdx: -1, startIdx: -1, endIdx: -1}
	for i, c := range box.Children {
		if c.Kind != "span" {
			continue
		}
		role, _ := c.Props["gx-role"].(string)
		switch role {
		case "caret-start":
			l.startIdx, l.startW = i, c.Props["width"]
		case "caret-end":
			l.endIdx, l.endW = i, c.Props["width"]
		default:
			if _, ul := c.Props["text-decoration-line"]; ul {
				l.preIdx = i
			} else {
				l.textIdx = i
			}
		}
	}
	return l
}

// TestInputCaretAtStartWhenEmpty 验证空输入框聚焦时，光标停在占位符左侧（起始位置），
// 而不是占位符末尾——这是用户可感知的输入法基本行为。
func TestInputCaretAtStartWhenEmpty(t *testing.T) {
	Blur()
	defer Blur()
	text := signal.New("")
	inp := Input(InputProps{
		Value: text, Placeholder: signal.New("请输入"),
		Id: signal.New(""), Width: signal.New("240"), Tone: signal.New(""), Icon: signal.New(""),
	})
	box := findKind(inp.Root(), "input")
	Focus(box)
	inp.Update()

	l := inputCaretLayout(inp)
	if l.startIdx < 0 || l.endIdx < 0 || l.textIdx < 0 {
		t.Fatalf("缺少光标/文本节点: %+v", l)
	}
	if l.startW != "2" {
		t.Errorf("空值聚焦时前置光标应显示(width=2), got %v", l.startW)
	}
	if l.endW != "0" {
		t.Errorf("空值聚焦时末尾光标应隐藏(width=0), got %v", l.endW)
	}
	if !(l.startIdx < l.textIdx) {
		t.Errorf("空值聚焦时光标应在占位符之前: startIdx=%d textIdx=%d", l.startIdx, l.textIdx)
	}
}

// TestInputCaretAtEndWhenFilled 验证有真实值时，光标回到文本末尾（常规输入行为）。
func TestInputCaretAtEndWhenFilled(t *testing.T) {
	Blur()
	defer Blur()
	text := signal.New("")
	inp := Input(InputProps{
		Value: text, Placeholder: signal.New("请输入"),
		Id: signal.New(""), Width: signal.New("240"), Tone: signal.New(""), Icon: signal.New(""),
	})
	box := findKind(inp.Root(), "input")
	Focus(box)
	inp.Update()

	text("中文字")
	inp.Update()
	l := inputCaretLayout(inp)
	if l.startW != "0" {
		t.Errorf("有值时前置光标应隐藏(width=0), got %v", l.startW)
	}
	if l.endW != "2" {
		t.Errorf("有值时末尾光标应显示(width=2), got %v", l.endW)
	}
	if !(l.endIdx > l.textIdx) {
		t.Errorf("有值时末尾光标应在文本之后: endIdx=%d textIdx=%d", l.endIdx, l.textIdx)
	}
}

// TestInputCaretAtEndWhenPreedit 验证组字态光标跟在组字串末尾，且不因 value 为空而误判为起始位。
func TestInputCaretAtEndWhenPreedit(t *testing.T) {
	Blur()
	defer Blur()
	text := signal.New("")
	inp := Input(InputProps{
		Value: text, Placeholder: signal.New("请输入"),
		Id: signal.New(""), Width: signal.New("240"), Tone: signal.New(""), Icon: signal.New(""),
	})
	box := findKind(inp.Root(), "input")
	Focus(box)
	inp.Update()

	InputPreedit(box, "nihao")
	inp.Update()
	l := inputCaretLayout(inp)
	if l.startW != "0" {
		t.Errorf("组字时前置光标应隐藏(width=0), got %v", l.startW)
	}
	if l.endW != "2" {
		t.Errorf("组字时末尾光标应显示(width=2), got %v", l.endW)
	}
	if !(l.endIdx > l.preIdx) {
		t.Errorf("组字时光标应在组字串之后: endIdx=%d preIdx=%d", l.endIdx, l.preIdx)
	}
}

// TestInputCaretFollowsEmptyTransition 验证从有值删回空值时，光标位置能随 Update 切回起始位，
// 不依赖 Branch 的独立 effect。
func TestInputCaretFollowsEmptyTransition(t *testing.T) {
	Blur()
	defer Blur()
	text := signal.New("ab")
	inp := Input(InputProps{
		Value: text, Placeholder: signal.New("请输入"),
		Id: signal.New(""), Width: signal.New("240"), Tone: signal.New(""), Icon: signal.New(""),
	})
	box := findKind(inp.Root(), "input")
	Focus(box)
	inp.Update()
	if l := inputCaretLayout(inp); l.endW != "2" || l.startW != "0" {
		t.Fatalf("初始有值应末尾光标显示: %+v", l)
	}

	text("")
	inp.Update()
	l := inputCaretLayout(inp)
	if l.startW != "2" || l.endW != "0" {
		t.Errorf("删空后光标应切回起始位: %+v", l)
	}
}

// ---------- 审计修复：字符级光标定位 + 超长裁剪 ----------

// newCaretInput 构造一个固定 id 的 Input 并返回根节点，供光标定位测试复用。
func newCaretInput(t *testing.T, id, value string) (*scene.Instance, *scene.Node) {
	t.Helper()
	v := signal.New(value)
	inp := Input(InputProps{
		Id: signal.New(id), Value: v, Placeholder: signal.New("请输入"),
		Width: signal.New("200"), Tone: signal.New(""), Icon: signal.New(""),
	})
	box := findKind(inp.Root(), "input")
	if box == nil {
		t.Fatal("未找到 input 根节点")
	}
	return inp, box
}

// TestInputOverflowHiddenByDefault 验证 overflow=hidden 是 Input 默认行为——
// 超长文字必须裁剪在框内，不依赖调用方设置 overflow 属性。
func TestInputOverflowHiddenByDefault(t *testing.T) {
	_, box := newCaretInput(t, "ovf-default", "abc")
	if got, _ := box.Props["overflow"].(string); got != "hidden" {
		t.Errorf("Input 默认 overflow 应为 hidden, got %q", got)
	}
}

// TestFocusAtCaretColumn 验证点击命中：x 落在第几个字符间隙，光标就定位到该列。
// 用 ASCII（7.15px/char）：x=7 → 列 1；x=15 → 列 2；x=100 → 末尾。
func TestFocusAtCaretColumn(t *testing.T) {
	Blur()
	defer Blur()
	SetInputMetrics(7.15, 13.0)
	inp, box := newCaretInput(t, "focus-at", "abcdef")
	Focus(box)
	inp.Update()

	for _, tc := range []struct {
		name string
		x    float64
		want int
	}{
		{"头部", 0, 0},
		{"第1字符后", 7.15, 1},
		{"第2字符后", 15.0, 2},
		{"中间就近", 10.7, 1},
		{"超出末尾", 100, 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !FocusAt(box, tc.x) {
				t.Fatal("FocusAt 应命中输入框")
			}
			inp.Update()
			if got := CaretColumn(); got != tc.want {
				t.Errorf("x=%.1f 光标列应为 %d, got %d", tc.x, tc.want, got)
			}
			l := inputCaretLayout(inp)
			midW, _ := findCaretRole(inp, "caret-mid")
			if tc.want > 0 && tc.want < len("abcdef") {
				if midW != "2" {
					t.Errorf("中间列应显示 caret-mid(width=2), got %v", midW)
				}
			}
			_ = l
		})
	}
}

// findCaretRole 返回指定 gx-role 的 caret span width。
func findCaretRole(inp *scene.Instance, role string) (any, bool) {
	box := findKind(inp.Root(), "input")
	if box == nil {
		return nil, false
	}
	for _, c := range box.Children {
		if r, _ := c.Props["gx-role"].(string); r == role {
			return c.Props["width"], true
		}
	}
	return nil, false
}

// TestInputCharAtInsertsAtCaret 验证在光标列插入字符（非末尾）。
func TestInputCharAtInsertsAtCaret(t *testing.T) {
	Blur()
	defer Blur()
	SetInputMetrics(7.15, 13.0)
	val := signal.New("ac")
	inp := Input(InputProps{
		Id: signal.New("insert-at"), Value: val, Placeholder: signal.New(""),
		Width: signal.New("200"), Tone: signal.New(""), Icon: signal.New(""),
		OnInput: BindInput(func(s string) { val(s) }),
	})
	box := findKind(inp.Root(), "input")
	Focus(box)
	inp.Update()

	// 点击到 "ac" 中间（列 1），插入 'b' → "abc"。
	FocusAt(box, 7.15)
	inp.Update()
	if got := CaretColumn(); got != 1 {
		t.Fatalf("点击后光标列应为 1, got %d", got)
	}
	if !InputCharAt(box, 'b') {
		t.Fatal("InputCharAt 应成功")
	}
	inp.Update()
	if got := val(); got != "abc" {
		t.Errorf("插入后文本应为 abc, got %q", got)
	}
	if got := CaretColumn(); got != 2 {
		t.Errorf("插入后光标列应为 2, got %d", got)
	}
}

// TestInputBackspaceAtDeletesBeforeCaret 验证退格删除光标左侧字符。
func TestInputBackspaceAtDeletesBeforeCaret(t *testing.T) {
	Blur()
	defer Blur()
	SetInputMetrics(7.15, 13.0)
	val := signal.New("abc")
	inp := Input(InputProps{
		Id: signal.New("bs-at"), Value: val, Placeholder: signal.New(""),
		Width: signal.New("200"), Tone: signal.New(""), Icon: signal.New(""),
		OnInput: BindInput(func(s string) { val(s) }),
	})
	box := findKind(inp.Root(), "input")
	Focus(box)
	inp.Update()

	// 光标到列 2（b 与 c 之间），退格删 'b' → "ac"。
	FocusAt(box, 14.3)
	inp.Update()
	if got := CaretColumn(); got != 2 {
		t.Fatalf("点击后光标列应为 2, got %d", got)
	}
	if !InputBackspaceAt(box) {
		t.Fatal("InputBackspaceAt 应成功")
	}
	inp.Update()
	if got := val(); got != "ac" {
		t.Errorf("退格后文本应为 ac, got %q", got)
	}
	if got := CaretColumn(); got != 1 {
		t.Errorf("退格后光标列应为 1, got %d", got)
	}
}

// TestCaretCJKWidth 验证 CJK 宽字符命中换算（2 格宽度）与 ASCII 不同。
// 命中逻辑现由 InputState 的实例方法承载（caretPickColumnState），
// 与旧 widgets.gx 的 caretPickColumn 同源同口径。
func TestCaretCJKWidth(t *testing.T) {
	SetInputMetrics(7.15, 13.0)
	// "中a"：第 1 列边界在 6.5px（宽字符一半），第 2 列边界在 13+3.575=16.575px。
	if got := caretPickColumnState("中a", 6.0); got != 0 {
		t.Errorf("x=6 应落在列 0, got %d", got)
	}
	if got := caretPickColumnState("中a", 10.0); got != 1 {
		t.Errorf("x=10 应落在列 1(宽字符后), got %d", got)
	}
	if got := caretPickColumnState("中a", 20.0); got != 2 {
		t.Errorf("x=20 应落在列 2(末尾), got %d", got)
	}
}
