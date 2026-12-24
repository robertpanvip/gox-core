package widgets

import (
	Signal "github.com/robertpanvip/gox-core/runtime/signal"
	"testing"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
	"github.com/robertpanvip/gox-core/runtime/signal"
)

// findChevron 在 Select 场景树里定位箭头 canvas 节点（gx-role=select-chevron）。
func findChevron(root *scene.Node) *scene.Node {
	if root == nil {
		return nil
	}
	if root.Props["gx-role"] == "select-chevron" {
		return root
	}
	for _, c := range root.Children {
		if hit := findChevron(c); hit != nil {
			return hit
		}
	}
	return nil
}

// TestSelectChevronRotation 验证下拉箭头随浮层展开/收起切换 transform：
// 收起 rotate(0deg)、展开 rotate(180deg)，且带 transform transition 供后端插值动画。
// 之前箭头是静态 chevron-down 且 trigger 未感知展开态，点击后无任何视觉变化。
func TestSelectChevronRotation(t *testing.T) {
	st := NewPopoverState(false)
	value := signal.New("")
	inst := Select(SelectProps{Value:Signal.Computed(func() string { return value() }),Options:[]string{"苹果", "香蕉"},OnChange:BindValue(func(string) {}),State:st,Placeholder:Signal.New(""),Width:Signal.New(""),MenuWidth:Signal.New(""),Tone:Signal.New(""),Placement:Signal.New(""),Disabled:Signal.New(false),})
	inst.BindReactive(signal.Effect)
	inst.Update()

	chev := findChevron(inst.Root())
	if chev == nil {
		t.Fatal("缺少 select-chevron 箭头节点")
	}
	if got := chev.Props["transition"]; got != "transform 180ms ease" {
		t.Errorf("箭头应带 transform transition, got %v", got)
	}
	if got := chev.Props["transform"]; got != "rotate(0deg)" {
		t.Errorf("收起态箭头应 rotate(0deg), got %v", got)
	}

	// 展开 → 箭头翻到 180deg。
	st.Open()
	inst.Update()
	chev = findChevron(inst.Root())
	if chev == nil {
		t.Fatal("展开后缺少 select-chevron 箭头节点")
	}
	if got := chev.Props["transform"]; got != "rotate(180deg)" {
		t.Errorf("展开态箭头应 rotate(180deg), got %v", got)
	}

	// 收起 → 反向插回 0deg。
	st.Close()
	inst.Update()
	chev = findChevron(inst.Root())
	if chev == nil {
		t.Fatal("收起后缺少 select-chevron 箭头节点")
	}
	if got := chev.Props["transform"]; got != "rotate(0deg)" {
		t.Errorf("再次收起箭头应 rotate(0deg), got %v", got)
	}
}
