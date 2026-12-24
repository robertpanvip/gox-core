package widgets

import (
	Signal "github.com/robertpanvip/gox-core/runtime/signal"
	"testing"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
	"github.com/robertpanvip/gox-core/runtime/signal"
)

func TestSelectStructureAndSelection(t *testing.T) {
	value := signal.New("")
	st := NewPopoverState(true) // 初始展开，便于检查菜单
	inst := Select(SelectProps{Value:Signal.Computed(func() string { return value() }),Options:[]Option{
			{Label: "苹果", Value: "apple"},
			{Label: "香蕉", Value: "banana"},
			{Label: "不可用", Value: "x", Disabled: true},
		},OnChange:BindValue(func(v string) { value(v) }),State:st,Placement:Signal.New("bottom-end"),Width:Signal.New("220"),Placeholder:Signal.New(""),MenuWidth:Signal.New(""),Tone:Signal.New(""),Disabled:Signal.New(false),})
	inst.BindReactive(signal.Effect)
	root := inst.Root()

	// 触发器存在，显示占位文字。
	trig := findByRole(root, "select-trigger")
	if trig == nil {
		t.Fatal("缺少 select-trigger")
	}
	txt := scene.TextBackend{}.Paint(root)
	if !containsStr(txt, "请选择") {
		t.Errorf("未选中应显示占位: %q", txt)
	}

	// 菜单与 3 个选项存在（浮层展开）。
	menu := findByRole(root, "select-menu")
	if menu == nil {
		t.Fatal("展开后缺少 select-menu")
	}
	pop := findByRole(root, "popover")
	if pop == nil || pop.Props["gx-placement"] != "bottom-end" {
		t.Errorf("浮层 placement 错误: %+v", pop)
	}
	opts := findAllByRole(root, "select-option")
	if len(opts) != 3 {
		t.Fatalf("应有 3 个选项, got %d", len(opts))
	}

	// 点击第二项 → 回传 banana + 关闭浮层。
	fireClick(t, opts[1])
	if got := value(); got != "banana" {
		t.Fatalf("选中后 value=%q, want banana", got)
	}
	if st.IsOpen() {
		t.Error("选中后浮层应关闭")
	}

	// 点击禁用项不改变值。
	value("apple")
	inst.BindReactive(signal.Effect) // 重新展开前先确保状态
	st.Open()
	inst.Update()
	opts2 := findAllByRole(inst.Root(), "select-option")
	if len(opts2) == 3 {
		fireClick(t, opts2[2])
		if got := value(); got != "apple" {
			t.Errorf("禁用项不应改变选中, got %q", got)
		}
	}
}

func TestSelectClosedNoMenu(t *testing.T) {
	inst := Select(SelectProps{Value:Signal.New(""),Options:[]string{"a", "b"},OnChange:BindValue(func(string) {}),State:NewPopoverState(false),Placeholder:Signal.New(""),Width:Signal.New(""),MenuWidth:Signal.New(""),Tone:Signal.New(""),Placement:Signal.New(""),Disabled:Signal.New(false),})
	inst.BindReactive(signal.Effect)
	root := inst.Root()
	// 浮层常驻淡入：菜单子树仍在，但外层 popover opacity=0 + pointer-events=none
	assertFadeHidden(t, findByGxRole(root, "popover"), "popover")
	if findByRole(root, "select-menu") == nil {
		t.Error("关闭时菜单子树应常驻（由浮层 opacity 控制显隐）")
	}
	if findByRole(root, "select-trigger") == nil {
		t.Error("关闭时也应有触发器")
	}
}

// TestSelectTriggerClickOpens 锁定真实交互路径：初始关闭，点击 trigger
// 子树（文字节点）应冒泡到锚点包装层把浮层打开。此前 Select/Popover 的
// trigger 包装层未挂 onClick，导致三端下拉框都点不开（测试一直用初始展开
// 绕过）。本测试从关闭态出发，必须点击后才出现菜单。
func TestSelectTriggerClickOpens(t *testing.T) {
	st := NewPopoverState(false)
	value := signal.New("")
	inst := Select(SelectProps{Value:Signal.Computed(func() string { return value() }),Options:[]string{"苹果", "香蕉", "橙子"},OnChange:BindValue(func(v string) { value(v) }),State:st,Placeholder:Signal.New(""),Width:Signal.New(""),MenuWidth:Signal.New(""),Tone:Signal.New(""),Placement:Signal.New(""),Disabled:Signal.New(false),})
	inst.BindReactive(signal.Effect)
	root := inst.Root()

	trig := findByRole(root, "select-trigger")
	if trig == nil {
		t.Fatal("缺少 select-trigger")
	}
	// 初始关闭：浮层常驻但隐藏（opacity=0）
	assertFadeHidden(t, findByGxRole(root, "popover"), "popover")

	// 点击 trigger 内的最深子节点，验证事件冒泡到包装层也能打开。
	leaf := deepestChild(trig)
	leaf.DispatchBubble("onClick", scene.EventContext{
		Synthetic: &scene.SyntheticEvent{Type: scene.EvClick, NativeName: "onClick"},
	})
	inst.Update()
	if !st.IsOpen() {
		t.Fatal("点击 trigger 后浮层应打开，但 state 仍为关闭")
	}
	inst.BindReactive(signal.Effect) // 刷新动态 opacity
	// 点击后浮层淡入：opacity=1 + 菜单子树可见
	assertFadeVisible(t, findByGxRole(inst.Root(), "popover"), "popover", "auto")
	if findByRole(inst.Root(), "select-menu") == nil {
		t.Fatal("点击 trigger 后应出现 select-menu 菜单子树")
	}
}

func deepestChild(n *scene.Node) *scene.Node {
	for len(n.Children) > 0 {
		n = n.Children[0]
	}
	return n
}
