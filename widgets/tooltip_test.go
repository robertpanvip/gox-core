package widgets

import (
	Signal "github.com/robertpanvip/gox-core/runtime/signal"
	"testing"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
	"github.com/robertpanvip/gox-core/runtime/signal"
)

func tipContent() *scene.Instance {
	return scene.Render(scene.Template{Ops: []scene.Op{
		{Code: scene.OpElem, Arg: "div"},
		{Code: scene.OpChildText, Arg: "提示内容"},
		{Code: scene.OpClose},
	}})
}

func TestTooltipClosedByDefault(t *testing.T) {
	st := NewPopoverState(false)
	tp := Tooltip(TooltipProps{State:st,Trigger:func() any { return triggerButton() },Content:func() any { return tipContent() },Open:Signal.New(false),Placement:Signal.New(""),Offset:Signal.New(""),Width:Signal.New(""),})
	tp.BindReactive(signal.Effect)
	root := tp.Root()
	if findByGxRole(root, "tooltip-anchor") == nil {
		t.Fatal("缺少 tooltip-anchor 锚点")
	}
	// 浮层常驻淡入：关闭态 tooltip 仍存在但 opacity=0、不拦截点击。
	// Tooltip 浮层始终 pointer-events=none（提示气泡不该拦截点击）。
	tip := findByGxRole(root, "tooltip")
	assertFadeHidden(t, tip, "tooltip")
	if got := tip.Props["pointer-events"]; got != "none" {
		t.Errorf("Tooltip 显示/隐藏都应 pointer-events=none, got %v", got)
	}
	// 无 scrim（与 Popover 的关键差异）
	if findByGxRole(root, "scrim") != nil {
		t.Error("Tooltip 不应有 scrim 遮罩")
	}
}

func TestTooltipHoverOpensAndCloses(t *testing.T) {
	st := NewPopoverState(false)
	tp := Tooltip(TooltipProps{State:st,Placement:Signal.New("bottom"),Trigger:func() any { return triggerButton() },Content:func() any { return tipContent() },Open:Signal.New(false),Offset:Signal.New(""),Width:Signal.New(""),})
	tp.BindReactive(signal.Effect)
	root := tp.Root()

	anchor := findByGxRole(root, "tooltip-anchor")
	if anchor == nil {
		t.Fatal("缺少锚点")
	}
	// hover enter → 打开
	var enter *scene.Node
	var walk func(*scene.Node)
	walk = func(n *scene.Node) {
		if n.Handler("onMouseEnter") != nil {
			enter = n
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(root)
	if enter == nil {
		t.Fatal("trigger 包装未绑定 onMouseEnter")
	}
	enter.Dispatch("onMouseEnter", scene.EventContext{})
	if !st.IsOpen() {
		t.Error("mouseEnter 后状态应打开")
	}

	// 重新接线使 Branch 解析浮层子树（signal 写触发 effect 自动重跑；单测显式刷新）。
	tp.BindReactive(signal.Effect)
	root = tp.Root()
	tip := findByGxRole(root, "tooltip")
	if tip == nil {
		t.Fatal("打开后应有 tooltip 浮层")
	}
	assertFadeVisible(t, tip, "tooltip", "none")
	if tip.Props["gx-placement"] != "bottom" {
		t.Errorf("placement=%v want bottom", tip.Props["gx-placement"])
	}
	aid, _ := findByGxRole(root, "tooltip-anchor").Props["gx-anchor-id"].(string)
	if ref, _ := tip.Props["gx-anchor"].(string); ref != aid {
		t.Errorf("gx-anchor=%q want %q", ref, aid)
	}

	// hover leave → 关闭
	var leave *scene.Node
	walk = func(n *scene.Node) {
		if n.Handler("onMouseLeave") != nil {
			leave = n
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	leave = nil
	walk(tp.Root())
	if leave == nil {
		t.Fatal("trigger 包装未绑定 onMouseLeave")
	}
	leave.Dispatch("onMouseLeave", scene.EventContext{})
	if st.IsOpen() {
		t.Error("mouseLeave 后状态应关闭")
	}
}
