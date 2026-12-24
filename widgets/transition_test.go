package widgets

import (
	Signal "github.com/robertpanvip/gox-core/runtime/signal"
	"strings"
	"testing"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
	"github.com/robertpanvip/gox-core/runtime/signal"
)

// assertFadeHidden 断言浮层常驻但处于隐藏态：opacity=0 + pointer-events=none
// + 声明了 opacity transition。浮层从"条件卸载"改为"常驻淡入"后，关闭态的
// 正确性由这三个属性共同保证——缺 pointer-events=none 透明浮层仍会拦截点击。
// 调用方须先 BindReactive，否则动态属性尚未写入 Props。
func assertFadeHidden(t *testing.T, n *scene.Node, role string) {
	t.Helper()
	if n == nil {
		t.Fatalf("gx-role=%q 浮层应常驻（即使隐藏），但节点不存在", role)
	}
	if got := n.Props["opacity"]; got != "0" {
		t.Errorf("gx-role=%q 隐藏态 opacity=%v, want 0", role, got)
	}
	if got := n.Props["pointer-events"]; got != "none" {
		t.Errorf("gx-role=%q 隐藏态 pointer-events=%v, want none（透明浮层不应拦截点击）", role, got)
	}
	assertTransition(t, n, "opacity")
}

// assertFadeVisible 断言常驻浮层处于显示态：opacity=1 + pointer-events=auto。
func assertFadeVisible(t *testing.T, n *scene.Node, role string, wantPointer string) {
	t.Helper()
	if n == nil {
		t.Fatalf("gx-role=%q 浮层应常驻，但节点不存在", role)
	}
	if got := n.Props["opacity"]; got != "1" {
		t.Errorf("gx-role=%q 显示态 opacity=%v, want 1", role, got)
	}
	if got := n.Props["pointer-events"]; got != wantPointer {
		t.Errorf("gx-role=%q 显示态 pointer-events=%v, want %s", role, got, wantPointer)
	}
	assertTransition(t, n, "opacity")
}

// assertTransition 校验节点 transition 声明存在且包含所有期望的属性名。
func assertTransition(t *testing.T, n *scene.Node, wantProps ...string) {
	t.Helper()
	raw, ok := n.Props["transition"]
	if !ok {
		t.Fatalf("节点缺少 transition 声明（状态切换会瞬变、无渐变）")
	}
	s, ok := raw.(string)
	if !ok || s == "" {
		t.Fatalf("transition 不是非空字符串: %v", raw)
	}
	for _, p := range wantProps {
		if !strings.Contains(s, p+" ") && !strings.HasPrefix(s, p+" ") {
			t.Errorf("transition %q 未包含属性 %q", s, p)
		}
	}
}

// TestButtonTransition 锁定 Button 的 hover/active 底色走 transition 渐变。
// 配合后端「伪状态先覆盖、Animator 后采样」顺序，hover 颜色才不会瞬变。
func TestButtonTransition(t *testing.T) {
	btn := Button(ButtonProps{
		Label: signal.New("GO"), Variant: signal.New("primary"),
		OnClick: scene.Handler(func(scene.EventContext) {}),
		Width: signal.New(""), Height: signal.New(""), Icon: signal.New(""),
	})
	n := findKind(btn.Root(), "button")
	if n == nil {
		t.Fatal("未生成 button 节点")
	}
	assertTransition(t, n, "bg", "border")
}

// TestCheckboxTransition 锁定 Checkbox 勾选态的底色/边框/勾号透明度走渐变。
func TestCheckboxTransition(t *testing.T) {
	checked := signal.New(true)
	root := Checkbox(CheckboxProps{Checked:Signal.Computed(func() bool { return checked() }),Label:Signal.New("条款"),Tone:Signal.New(""),}).Root()
	box := findByRole(root, "checkbox")
	if box == nil || len(box.Children) == 0 {
		t.Fatal("未生成 checkbox 方框")
	}
	square := box.Children[0]
	assertTransition(t, square, "bg", "border")
	if len(square.Children) == 0 {
		t.Fatal("方框缺少勾号")
	}
	assertTransition(t, square.Children[0], "opacity")
}

// TestRadioTransition 锁定 Radio 选中态的圆环边框/圆点底色走渐变。
func TestRadioTransition(t *testing.T) {
	sel := signal.New("a")
	root := RadioGroup(RadioGroupProps{Value:Signal.Computed(func() string { return sel() }),Options:[]Option{
			{Label: "A", Value: "a"}, {Label: "B", Value: "b"},
		},Direction:Signal.New(""),Tone:Signal.New(""),Gap:Signal.New(""),}).Root()
	radios := findAllByRole(root, "radio")
	if len(radios) != 2 {
		t.Fatalf("应有 2 个 radio, got %d", len(radios))
	}
	ring := radios[0].Children[0]
	assertTransition(t, ring, "border")
	if len(ring.Children) == 0 {
		t.Fatal("圆环缺少圆点")
	}
	assertTransition(t, ring.Children[0], "bg")
}

// TestSliderTransition 锁定 Slider 的进度条 fill 宽度与 thumb 位置都走 transition 渐变。
// 回归：旧实现只有 thumb 声明了 left 过渡，fill 的 width 直接跳变，
// 视觉上「滑块滑动、进度条却瞬移」，两者不同步显得生硬。
func TestSliderTransition(t *testing.T) {
	val := signal.New(40.0)
	root := Slider(SliderProps{Value:Signal.Computed(func() float64 { return val() }),Min:0,Max:100,Step:1,OnChange:BindNumber(func(v float64) { val(v) }),Label:Signal.New("音量"),Tone:Signal.New(""),}).Root()

	// fill 与 thumb 都是 relative 轨道容器下的 absolute div：
	// fill 无 box-shadow、过渡 width；thumb 有 box-shadow、过渡 left。
	var fill, thumb *scene.Node
	var walk func(*scene.Node)
	walk = func(n *scene.Node) {
		if n == nil {
			return
		}
		if n.Kind == "div" {
			if pos, ok := n.Props["position"]; ok && pos == "absolute" {
				if tr, ok := n.Props["transition"].(string); ok && tr != "" {
					if _, hasShadow := n.Props["box-shadow"]; hasShadow {
						thumb = n
					} else {
						fill = n
					}
				}
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(root)
	if fill == nil {
		t.Fatal("未找到带 transition 的 Slider 进度条 fill 节点")
	}
	if thumb == nil {
		t.Fatal("未找到带 transition 的 Slider thumb 节点")
	}
	assertTransition(t, fill, "width")
	assertTransition(t, thumb, "left")
}
