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
