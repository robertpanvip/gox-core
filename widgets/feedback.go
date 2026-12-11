package widgets

import Signal "github.com/robertpanvip/gox-core/runtime/signal"

import (
	scene "github.com/robertpanvip/gox-core/runtime/scene"
)

// 反馈类组件：Alert / EmptyState / Skeleton。
// 这些组件展示状态信息，通常配合 signal 条件挂载（OpBranch）显示/隐藏。

// Alert 预制提示条。props:
//
//	title    string  标题
//	message  string  正文
//	tone     info/success/warning/danger（决定左侧色条与图标色）
//	width    宽度
 type AlertProps struct {
	 Title Signal.Signal[string]
	 Message Signal.Signal[string]
	 Tone Signal.Signal[string]
	 Width Signal.Signal[string]
}

 func Alert(props AlertProps) *scene.Instance {
	toneName := props.Tone()
	accent := toneColor(toneName)
	// 语义图标：Alert 用预制矢量图标替代纯色条旁的信息层级。
	iconName := alertIconName(toneName)
	// OpComp 插槽，语义对齐原 opComp（AlertIcon）。
	AlertIcon := func(scene.Props) *scene.Instance { return iconNode(iconName, 16, toneName) }
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"alert",Key:"gx-role",},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:0,},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:1,},scene.Op{Code:scene.OpDynAttr,Key:"corner-style",Slot:2,},scene.Op{Code:scene.OpAttr,Arg:"12",Key:"padding",},scene.Op{Code:scene.OpAttr,Arg:"column",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"6",Key:"gap",},scene.Op{Code:scene.OpOptAttr,Key:"width",Slot:3,},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"row",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"8",Key:"gap",},scene.Op{Code:scene.OpComp,Arg:"AlertIcon",Slot:4,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:5,},scene.Op{Code:scene.OpAttr,Arg:"bold",Key:"weight",},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:6,},scene.Op{Code:scene.OpDynChild,Slot:7,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:8,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:9,},scene.Op{Code:scene.OpDynChild,Slot:10,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:11,}, func() any{ return ThemePanel }, func() any{ return RadiusCard }, func() any{ return CornerStyleContinuous }, func() any{ return props.Width() }, func() any{ return AlertIcon(scene.Props{}) }, func() any{ return FontHeadline }, func() any{ return accent }, func() any{ return props.Title() }, func() any{ return FontBody }, func() any{ return ThemeMuted }, func() any{ return props.Message() })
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
 type EmptyStateProps struct {
	 Icon Signal.Signal[string]
	 Title Signal.Signal[string]
	 Description Signal.Signal[string]
	 Width Signal.Signal[string]
}

 func EmptyState(props EmptyStateProps) *scene.Instance {
	iconName := func() string {
		name := props.Icon()
		if name == "" {
			name = "folder"
		}
		return name
	}
	// OpComp 插槽，语义对齐原 opComp（EmptyIcon）。
	EmptyIcon := func(scene.Props) *scene.Instance { return iconNode(iconName(), 40, "muted") }
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"empty",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"column",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"justify-content",},scene.Op{Code:scene.OpAttr,Arg:"8",Key:"gap",},scene.Op{Code:scene.OpAttr,Arg:"28",Key:"padding",},scene.Op{Code:scene.OpOptAttr,Key:"width",Slot:0,},scene.Op{Code:scene.OpComp,Arg:"EmptyIcon",Slot:1,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:2,},scene.Op{Code:scene.OpAttr,Arg:"bold",Key:"weight",},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:3,},scene.Op{Code:scene.OpDynChild,Slot:4,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:5,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:6,},scene.Op{Code:scene.OpDynChild,Slot:7,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:8,}, func() any{ return props.Width() }, func() any{ return EmptyIcon(scene.Props{}) }, func() any{ return FontTitle2 }, func() any{ return ThemeText }, func() any{ return props.Title() }, func() any{ return FontBody }, func() any{ return ThemeMuted }, func() any{ return props.Description() })
}

// Skeleton 骨架屏占位块。props: width, height, tone, radius。
//
// 骨架色用专用令牌 ThemeSkeleton（浅色 #d8d8dd / 深色 #48484a），比次级填充
// 略深，保证在卡片底上清晰可见又不过分抢眼；通过 dynAttr 接 UseToken getter，
// 主题切换时自动重绘。tone 显式传入时优先用调用方颜色。
 type SkeletonProps struct {
	 Tone Signal.Signal[string]
	 Width Signal.Signal[string]
	 Height Signal.Signal[string] 
	 Radius Signal.Signal[string] 
}

 func Skeleton(props SkeletonProps) *scene.Instance {
	fallback := tkSkeleton()
	bg := func() string {
		if c := props.Tone(); c != "" {
			return resolveColor(c)
		}
		return fallback()
	}
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"skeleton",Key:"gx-role",},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:0,},scene.Op{Code:scene.OpOptAttr,Key:"width",Slot:1,},scene.Op{Code:scene.OpDynAttr,Key:"height",Slot:2,},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:3,},scene.Op{Code:scene.OpClose,},},N:4,}, func() any{ return bg() }, func() any{ return props.Width() }, func() any{ return props.Height() }, func() any{ return props.Radius() })
}
