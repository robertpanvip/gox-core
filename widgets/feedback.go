package widgets

import (
	gxscene "github.com/robertpanvip/gox-core/runtime/scene"
)

// 反馈类组件：Alert / EmptyState / Skeleton。
// 这些组件展示状态信息，通常配合 signal 条件挂载（OpBranch）显示/隐藏。

// Alert 预制提示条。props:
//
//	title    string  标题
//	message  string  正文
//	tone     info/success/warning/danger（决定左侧色条与图标色）
//	width    宽度
func Alert(props gxscene.Props) *gxscene.Instance {
	title := gxscene.Get[string](props, "title")
	message := gxscene.Get[string](props, "message")
	tone := gxscene.Get[string](props, "tone")
	width := gxscene.Get[string](props, "width")

	toneName := tone()
	accent := toneColor(toneName)
	// 语义图标：Alert 用预制矢量图标替代纯色条旁的信息层级。
	iconName := alertIconName(toneName)
	// OpComp 插槽，语义对齐原 opComp（AlertIcon）。
	AlertIcon := func(gxscene.Props) *gxscene.Instance { return iconNode(iconName, 16, toneName) }
	return gxscene.Render(gxscene.Template{Ops:[]gxscene.Op{gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"alert",Key:"gx-role",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"bg",Slot:0,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border-radius",Slot:1,},gxscene.Op{Code:gxscene.OpAttr,Arg:"12",Key:"padding",},gxscene.Op{Code:gxscene.OpAttr,Arg:"column",Key:"flex-direction",},gxscene.Op{Code:gxscene.OpAttr,Arg:"6",Key:"gap",},gxscene.Op{Code:gxscene.OpOptAttr,Key:"width",Slot:2,},gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"row",Key:"flex-direction",},gxscene.Op{Code:gxscene.OpAttr,Arg:"center",Key:"align-items",},gxscene.Op{Code:gxscene.OpAttr,Arg:"8",Key:"gap",},gxscene.Op{Code:gxscene.OpComp,Arg:"AlertIcon",Slot:3,},gxscene.Op{Code:gxscene.OpElem,Arg:"span",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"font-size",Slot:4,},gxscene.Op{Code:gxscene.OpAttr,Arg:"bold",Key:"weight",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"color",Slot:5,},gxscene.Op{Code:gxscene.OpDynChild,Slot:6,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpElem,Arg:"span",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"font-size",Slot:7,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"color",Slot:8,},gxscene.Op{Code:gxscene.OpDynChild,Slot:9,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpClose,},},N:10,}, func() any{ return ThemePanel }, func() any{ return RadiusCard }, func() any{ return width() }, func() any{ return AlertIcon(gxscene.Props{}) }, func() any{ return FontHeadline }, func() any{ return accent }, func() any{ return title() }, func() any{ return FontBody }, func() any{ return ThemeMuted }, func() any{ return message() })
}

// alertIconName 把语义 tone 映射到内置矢量图标名。
func alertIconName(tone string) string {
	switch tone {
	case "success", "green":
		return "check"
	case "warning", "orange", "yellow":
		return "warning"
	case "danger", "red":
		return "warning"
	default:
		return "info"
	}
}

// EmptyState 空状态占位。props: icon, title, description, width。
//
// icon 是内置矢量图标名（如 "folder" / "doc" / "tray"，支持别名），经预制图标
// 系统解析为 canvas 矢量节点；留空默认 "folder"。这是组件库用上自有图标系统的
// 一部分——不再用 "◻" 之类的字体字符凑数。
func EmptyState(props gxscene.Props) *gxscene.Instance {
	icon := gxscene.Get[string](props, "icon")
	title := gxscene.Get[string](props, "title")
	desc := gxscene.Get[string](props, "description")
	width := gxscene.Get[string](props, "width")

	iconName := func() string {
		name := icon()
		if name == "" {
			name = "folder"
		}
		return name
	}
	// OpComp 插槽，语义对齐原 opComp（EmptyIcon）。
	EmptyIcon := func(gxscene.Props) *gxscene.Instance { return iconNode(iconName(), 40, "muted") }
	return gxscene.Render(gxscene.Template{Ops:[]gxscene.Op{gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"empty",Key:"gx-role",},gxscene.Op{Code:gxscene.OpAttr,Arg:"column",Key:"flex-direction",},gxscene.Op{Code:gxscene.OpAttr,Arg:"center",Key:"align-items",},gxscene.Op{Code:gxscene.OpAttr,Arg:"center",Key:"justify-content",},gxscene.Op{Code:gxscene.OpAttr,Arg:"8",Key:"gap",},gxscene.Op{Code:gxscene.OpAttr,Arg:"28",Key:"padding",},gxscene.Op{Code:gxscene.OpOptAttr,Key:"width",Slot:0,},gxscene.Op{Code:gxscene.OpComp,Arg:"EmptyIcon",Slot:1,},gxscene.Op{Code:gxscene.OpElem,Arg:"span",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"font-size",Slot:2,},gxscene.Op{Code:gxscene.OpAttr,Arg:"bold",Key:"weight",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"color",Slot:3,},gxscene.Op{Code:gxscene.OpDynChild,Slot:4,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpElem,Arg:"span",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"font-size",Slot:5,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"color",Slot:6,},gxscene.Op{Code:gxscene.OpDynChild,Slot:7,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpClose,},},N:8,}, func() any{ return width() }, func() any{ return EmptyIcon(gxscene.Props{}) }, func() any{ return FontTitle2 }, func() any{ return ThemeText }, func() any{ return title() }, func() any{ return FontBody }, func() any{ return ThemeMuted }, func() any{ return desc() })
}

// Skeleton 骨架屏占位块。props: width, height, tone, radius。
//
// 骨架色用专用令牌 ThemeSkeleton（浅色 #d8d8dd / 深色 #48484a），比次级填充
// 略深，保证在卡片底上清晰可见又不过分抢眼；通过 dynAttr 接 UseToken getter，
// 主题切换时自动重绘。tone 显式传入时优先用调用方颜色。
func Skeleton(props gxscene.Props) *gxscene.Instance {
	tone := gxscene.Get[string](props, "tone")
	width := gxscene.Get[string](props, "width")
	height := gxscene.Get[string](props, "height")
	radius := gxscene.Get[string](props, "radius")

	fallback := tkSkeleton()
	bg := func() string {
		if c := tone(); c != "" {
			return resolveColor(c)
		}
		return fallback()
	}
	h := height()
	if h == "" {
		h = "14"
	}
	r := radius()
	if r == "" {
		r = RadiusXSmall
	}
	return gxscene.Render(gxscene.Template{Ops:[]gxscene.Op{gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"skeleton",Key:"gx-role",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"bg",Slot:0,},gxscene.Op{Code:gxscene.OpOptAttr,Key:"width",Slot:1,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"height",Slot:2,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border-radius",Slot:3,},gxscene.Op{Code:gxscene.OpClose,},},N:4,}, func() any{ return bg() }, func() any{ return width() }, func() any{ return h }, func() any{ return r })
}
