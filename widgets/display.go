package widgets

import Signal "github.com/robertpanvip/gox-core/runtime/signal"

import (
	scene "github.com/robertpanvip/gox-core/runtime/scene"
)

// 数据展示类组件：Text / Heading / Avatar / Stat / Tag / Spinner。
// 全部只产出带样式属性的场景树，不含交互状态。

// Text 预制文本。props:
//
//	value  string  文本内容（可传 getter）
//	tone   颜色（tone 名或 #rrggbb；默认 ThemeText）
//	size   字号（默认 14）
//	weight normal/bold（默认 normal）
//	align  left/center/right
 type TextProps struct {
	  Value Signal.Signal[string]
	  Tone Signal.Signal[string]
	  Size Signal.Signal[string]  
	  Weight Signal.Signal[string]  
	  Align Signal.Signal[string]
}

 func Text(props TextProps) *scene.Instance {
	textColor := func() string {
		if c := resolveColor(props.Tone()); c != "" {
			return c
		}
		return ThemeText
	}
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:0,},scene.Op{Code:scene.OpDynAttr,Key:"weight",Slot:1,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:2,},scene.Op{Code:scene.OpOptAttr,Key:"text-align",Slot:3,},scene.Op{Code:scene.OpDynChild,Slot:4,},scene.Op{Code:scene.OpClose,},},N:5,},func() any{return props.Size()},func() any{return props.Weight()},func() any{return textColor ( )},func() any{return props.Align()},func() any{return props.Value()})
}

// resolveColor 把 tone 名解析为颜色；已是 #rrggbb/#rrggbbaa 的原样返回。
func resolveColor(tone string) string {
	if tone == "" {
		return ""
	}
	if len(tone) > 0 && tone[0] == '#' {
		return tone
	}
	c, ok := tones[tone]
	if ok {
		return c
	}
	// 主题名
	switch tone {
	case "text":
		return ThemeText
	case "muted":
		return ThemeMuted
	case "border":
		return ThemeBorder
	case "panel":
		return ThemePanel
	case "bg":
		return ThemeBg
	}
	return ""
}

// Heading 预制标题。props: value, level(1/2/3), tone。
 type HeadingProps struct {
	  Value Signal.Signal[string]
	  Level Signal.Signal[int]
	  Tone Signal.Signal[string]
}

 func Heading(props HeadingProps) *scene.Instance {
	sz := "18"
	switch props.Level() {
	case 1:
		sz = "26"
	case 2:
		sz = "20"
	case 3:
		sz = "16"
	}
	textColor := func() string {
		if c := resolveColor(props.Tone()); c != "" {
			return c
		}
		return ThemeText
	}
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:0,},scene.Op{Code:scene.OpAttr,Arg:"bold",Key:"weight",},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:1,},scene.Op{Code:scene.OpDynChild,Slot:2,},scene.Op{Code:scene.OpClose,},},N:3,},func() any{return sz},func() any{return textColor ( )},func() any{return props.Value()})
}

// Avatar 预制头像（首字母圆形色块）。props:
//
//	text    string  显示文字/首字母（默认取 name 首字符）
//	name    string  用于取首字母
//	tone    背景强调色
//	size    直径（默认 40）
 type AvatarProps struct {
	  Text Signal.Signal[string]  
	  Name Signal.Signal[string]  
	  Tone Signal.Signal[string]  
	  Size Signal.Signal[float64]  
}

 func Avatar(props AvatarProps) *scene.Instance {
	text := func() string { return props.Text() }
	name := func() string { return props.Name() }
	tone := func() string { return props.Tone() }
	size := props.Size()
	d := fmtNum(size)

	bg := func() string {
		if c := resolveColor(tone()); c != "" {
			return c
		}
		return ThemeAccent
	}
	label := func() string {
		if t := text(); t != "" {
			return t
		}
		n := name()
		if n == "" {
			return "?"
		}
		return n[:1]
	}
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"avatar",Key:"gx-role",},scene.Op{Code:scene.OpDynAttr,Key:"width",Slot:0,},scene.Op{Code:scene.OpDynAttr,Key:"height",Slot:1,},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:2,},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"justify-content",},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:3,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:4,},scene.Op{Code:scene.OpAttr,Arg:"bold",Key:"weight",},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:5,},scene.Op{Code:scene.OpDynChild,Slot:6,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:7,},func() any{return d},func() any{return d},func() any{return fmtNum ( size / 2 )},func() any{return bg ( )},func() any{return fmtNum ( size * 0.4 )},func() any{return ThemeOnAccent},func() any{return label ( )})
}

// Stat 预制统计卡：大数字 + 说明 + 可选变化量。props:
//
//	value   string  主数值
//	label   string  说明
//	delta   string  变化量（如 "+12.5%"）
//	tone    主数值/变化量颜色
//	width   宽度
 type StatProps struct {
	  Value Signal.Signal[string]
	  Label Signal.Signal[string]
	  Delta Signal.Signal[string]
	  Tone Signal.Signal[string]
	  Width Signal.Signal[string]
}

 func Stat(props StatProps) *scene.Instance {
	accent := toneColor(props.Tone())
	hasDelta := props.Delta() != ""
	ops := []scene.Op{
		el("div"), attr("gx-role", "stat"),
		attr("bg", ThemePanel), attr("border", ThemeBorder), attr("border-width", HairlineWidth),
		attr("border-radius", RadiusCard), attr("box-shadow", ShadowCard), attr("padding", "14"),
		attr("flex-direction", "column"), attr("gap", "4"),
	}
	if w := props.Width(); w != "" {
		ops = append(ops, attr("width", w))
	}
	ops = append(ops,
		el("span"), attr("font-size", "12"), attr("color", ThemeMuted), dynChild(0), closeEl(),
		el("span"), attr("font-size", "26"), attr("weight", "bold"),
		attr("color", accent), dynChild(1), closeEl(),
	)
	if hasDelta {
		ops = append(ops,
			el("span"), attr("font-size", "12"), attr("weight", "bold"),
			attr("color", accent), dynChild(2), closeEl(),
		)
	}
	ops = append(ops, closeEl())

	getters := []func() any{
		func() any { return props.Label() },
		func() any { return props.Value() },
	}
	n := 2
	if hasDelta {
		getters = append(getters, func() any { return props.Delta() })
		n = 3
	}
	return scene.Render(scene.Template{Ops: ops, N: n}, getters...)
}

// Tag 预制标签（彩色小 chip，与 Badge 不同：Tag 带实色背景）。props:
//
//	label string, tone 颜色, outline bool（描边风格）
 type TagProps struct {
	  Label Signal.Signal[string]
	  Tone Signal.Signal[string]
	  Outline Signal.Signal[bool]
}

 func Tag(props TagProps) *scene.Instance {
	bg := func() string {
		if props.Outline() {
			return ThemeInputBg
		}
		return toneColor(props.Tone())
	}
	color := func() string {
		if props.Outline() {
			return toneColor(props.Tone())
		}
		return ThemeOnAccent
	}
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpAttr,Arg:"tag",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"6",Key:"border-radius",},scene.Op{Code:scene.OpDynAttr,Key:"corner-style",Slot:0,},scene.Op{Code:scene.OpAttr,Arg:"4",Key:"padding",},scene.Op{Code:scene.OpAttr,Arg:"12",Key:"font-size",},scene.Op{Code:scene.OpAttr,Arg:"bold",Key:"weight",},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:1,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:2,},scene.Op{Code:scene.OpDynAttr,Key:"border",Slot:3,},scene.Op{Code:scene.OpDynAttr,Key:"border-width",Slot:4,},scene.Op{Code:scene.OpDynChild,Slot:5,},scene.Op{Code:scene.OpClose,},},N:6,},func() any{return CornerStyleContinuous},func() any{return bg ( )},func() any{return color ( )},func() any{return toneColor(props.Tone())},func() any{return HairlineWidth},func() any{return props.Label()})
}

// Spinner 预制加载指示器。props: size(直径,默认 24), tone。
//
// 用预制矢量 reload 图标（环形箭头）表达"加载中"，替代原先的 ◌ 字符——
// 字符在不同字体下会渲染成奇怪的小图形，矢量图标跨后端一致且清晰。
// 外层不再画圆环描边，避免矢量图标与描边叠成两个圆圈。
 type SpinnerProps struct {
	  Tone Signal.Signal[string]  
	  Size Signal.Signal[float64]  
}

 func Spinner(props SpinnerProps) *scene.Instance {
	tone := func() string { return props.Tone() }
	size := props.Size()
	toneName := tone()
	if toneName == "" {
		toneName = "accent"
	}
	// OpComp 插槽，语义对齐原 opComp（SpinnerIcon）。
	SpinnerIcon := func(scene.Props) *scene.Instance { return iconNode("reload", size*0.85, toneName) }
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpAttr,Arg:"spinner",Key:"gx-role",},scene.Op{Code:scene.OpDynAttr,Key:"width",Slot:0,},scene.Op{Code:scene.OpDynAttr,Key:"height",Slot:1,},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"justify-content",},scene.Op{Code:scene.OpComp,Arg:"SpinnerIcon",Slot:2,},scene.Op{Code:scene.OpClose,},},N:3,},func() any{return fmtNum ( size )},func() any{return fmtNum ( size )},func() any{return SpinnerIcon(scene.Props{})})
}
