package widgets

import (
	"testing"

	gxscene "github.com/robertpanvip/gox-core/runtime/scene"
	"github.com/robertpanvip/gox-core/runtime/signal"
)

// newPreeditInput 建一个受控输入框并返回 [value signal, instance, input 节点]。
func newPreeditInput(t *testing.T, initial string) (*signal.Signal[string], *gxscene.Instance, *gxscene.Node) {
	t.Helper()
	text := signal.New(initial)
	inp := Input(InputProps{
		Value: text, Placeholder: signal.New("占位"),
		OnInput: BindInput(func(s string) { text(s) }),
		Id: signal.New(""), Width: signal.New("240"), Tone: signal.New(""), Icon: signal.New(""),
	})
	box := findKind(inp.Root(), "input")
	if box == nil || !IsInput(box) {
		t.Fatal("未生成可聚焦的 input 节点")
	}
	return &text, inp, box
}


// TestInputPreeditShown 验证组字态：聚焦后 InputPreedit 的临时串进入显示层，
// 占位符让位；ClearPreedit 后组字串消失、占位符恢复。
func TestInputPreeditShown(t *testing.T) {
	Blur()
	defer Blur()
	_, inp, box := newPreeditInput(t, "")

	// 未聚焦：组字不应生效。
	if InputPreedit(box, "ni") {
		t.Fatal("无焦点时 InputPreedit 不应生效")
	}
	inp.Update()
	if got := paint(inp); containsStr(got, "ni") {
		t.Fatalf("未聚焦却显示了组字串: %q", got)
	}

	// 聚焦后组字：显示 "ni"，占位符让位。
	Focus(box)
	inp.Update()
	if !InputPreedit(box, "ni") {
		t.Fatal("聚焦后 InputPreedit 应生效")
	}
	inp.Update()
	painted := paint(inp)
	if !containsStr(painted, "ni") {
		t.Errorf("组字串未显示: %q", painted)
	}
	if containsStr(painted, "占位") {
		t.Errorf("组字中占位符应让位: %q", painted)
	}

	// 更新组字串：显示随之刷新，旧串消失。
	InputPreedit(box, "nihao")
	inp.Update()
	painted = paint(inp)
	if !containsStr(painted, "nihao") {
		t.Errorf("更新后的组字串未显示: %q", painted)
	}

	// 清空：组字串消失，占位符恢复。
	ClearPreedit()
	inp.Update()
	painted = paint(inp)
	if containsStr(painted, "nihao") {
		t.Errorf("ClearPreedit 后仍显示组字串: %q", painted)
	}
	if !containsStr(painted, "占位") {
		t.Errorf("无组字时应恢复占位符: %q", painted)
	}
}

// TestPreeditDoesNotPolluteValue 验证组字串不进入业务 value/onInput；
// 只有 commit 后经 ClearPreedit + InputChar 才落库。这是中文输入的核心语义。
func TestPreeditDoesNotPolluteValue(t *testing.T) {
	Blur()
	defer Blur()
	text, inp, box := newPreeditInput(t, "")
	Focus(box)
	inp.Update()

	// 模拟拼音逐键组字：每帧更新 preedit，业务 signal 始终为空。
	for _, s := range []string{"z", "zh", "zho", "zhong", "zhongw", "zhongwen"} {
		InputPreedit(box, s)
		inp.Update()
		if got := (*text)(); got != "" {
			t.Fatalf("组字阶段 %q 污染了 value signal: %q", s, got)
		}
	}

	// 上屏：清 preedit，再逐中文 rune 落库。
	ClearPreedit()
	for _, r := range "中文" {
		if !InputChar(FocusedInputIn(inp.Root()), r) {
			t.Fatalf("InputChar(%q) 未处理", r)
		}
		inp.Update()
	}
	if got := (*text)(); got != "中文" {
		t.Errorf("上屏后 value = %q, want 中文", got)
	}
	if got := findKind(inp.Root(), "input").Props["value"]; got != "中文" {
		t.Errorf("上屏后显示 value = %v, want 中文", got)
	}
	// 组字串已清空，不应与已提交文本同时出现。
	if painted := paint(inp); containsStr(painted, "zhongwen") {
		t.Errorf("上屏后仍残留组字串: %q", painted)
	}
}

// TestPreeditCJKAndCommittedPrefix 验证已有提交文本时，组字串作为后缀显示，
// 二者同时在渲染文本里可见，且中文 rune 组字串正确。
func TestPreeditCJKAndCommittedPrefix(t *testing.T) {
	Blur()
	defer Blur()
	_, inp, box := newPreeditInput(t, "我已提交")
	Focus(box)
	inp.Update()
	InputPreedit(box, "拼yin")
	inp.Update()
	painted := paint(inp)
	if !containsStr(painted, "我已提交") || !containsStr(painted, "拼yin") {
		t.Errorf("已提交文本 + 组字串应同时显示: %q", painted)
	}
}

// TestPreeditClearedOnFocusChange 验证切换/失焦输入框时旧组字串被清掉，
// 不会被新聚焦的输入框读到。
func TestPreeditClearedOnFocusChange(t *testing.T) {
	Blur()
	defer Blur()
	_, a, boxA := newPreeditInput(t, "")
	_, b, boxB := newPreeditInput(t, "")
	Focus(boxA)
	a.Update()
	InputPreedit(boxA, "ni")
	a.Update()
	if painted := paint(a); !containsStr(painted, "ni") {
		t.Fatalf("A 未显示组字串: %q", painted)
	}

	// 切换到 B：A 的组字串应被清除，B 不应显示它。
	Focus(boxB)
	a.Update()
	b.Update()
	if painted := paint(a); containsStr(painted, "ni") {
		t.Errorf("切换焦点后 A 仍显示组字串: %q", painted)
	}
	if painted := paint(b); containsStr(painted, "ni") {
		t.Errorf("B 不应显示 A 的组字串: %q", painted)
	}

	// 失焦清场。
	InputPreedit(boxB, "hao")
	b.Update()
	Blur()
	b.Update()
	if painted := paint(b); containsStr(painted, "hao") {
		t.Errorf("Blur 后仍显示组字串: %q", painted)
	}
}
