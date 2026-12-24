package widgets

import Signal "github.com/robertpanvip/gox-core/runtime/signal"

import (
	"github.com/robertpanvip/gox-core/runtime/canvas"
	gxicon "github.com/robertpanvip/gox-core/runtime/icon"
	scene "github.com/robertpanvip/gox-core/runtime/scene"
)

// Select 下拉选择器——基于 Popover 浮层底座实现，是 Select/Dropdown/Menu 的
// 通用形态。它把"当前值展示 + 点击展开 + 选项列表 + 选中关闭"封装成一个组件，
// 业务只需提供 value / options / onChange。
//
// Props:
//
//	value       func() string      当前选中值
//	options     []Option 等        候选项（见 optionsFrom 支持的形态）
//	onChange    Handler            变更回传，用 BindValue 包装
//	placeholder string             未选中时的占位文字（默认 "请选择"）
//	width       string             触发器宽度（默认 200）
//	menu-width  string             菜单宽度（默认与触发器相同）
//	tone        强调色
//	placement   浮层位置（默认 bottom-start，透传给 Popover）
//	state       *PopoverState      可选：外部持有浮层开关（默认内部新建）
//	disabled    bool               禁用
//
// 结构：
//
//	Popover
//	├── trigger: 按钮（显示选中 label + 下拉箭头）
//	└── content: 菜单（OpFor 选项，每项点击 → onChange + 关闭浮层）
 type SelectProps struct {
	  Value Signal.Signal[string]  
	 Options any
	 OnChange scene.Handler
	  Placeholder Signal.Signal[string]  
	  Width Signal.Signal[string]  
	  MenuWidth Signal.Signal[string]  
	  Tone Signal.Signal[string]  
	  Placement Signal.Signal[string]  
	  Disabled Signal.Signal[bool]  
	 State *PopoverState
}

 func Select(props SelectProps) *scene.Instance {
	value := func() string { return props.Value() }
	options := optionsFrom(props.Options)
	onChange := func() scene.Handler { return props.OnChange }
	placeholder := func() string { return props.Placeholder() }
	width := func() string { return props.Width() }
	menuWidth := func() string { return props.MenuWidth() }
	tone := func() string { return props.Tone() }
	placement := func() string { return props.Placement() }
	disabled := func() bool { return props.Disabled() }
	stateGet := func() *PopoverState { return props.State }

	ph := placeholder()
	if ph == "" {
		ph = "请选择"
	}
	w := width()
	if w == "" {
		w = "200"
	}
	mw := menuWidth()
	if mw == "" {
		mw = w
	}
	pl := placement()
	if pl == "" {
		pl = "bottom-start"
	}
	st := stateGet()
	if st == nil {
		st = NewPopoverState(false)
	}

	// trigger：显示当前选中 label。
	trigger := func() any { return selectTrigger(value, options(), ph, w, tone(), disabled(), st.IsOpen) }
	// content：菜单列表。点击选项 → 回传 + 关闭。
	content := func() any {
		return selectMenu(value, options, onChange, st, mw)
	}

	return Popover(PopoverProps{State:st,Placement:Signal.New(pl),Trigger:trigger,Content:content,Open:Signal.New(false),Offset:Signal.New(""),Width:Signal.New(""),NoScrim:Signal.New(false),})
}

func selectTrigger(value func() string, options []Option, placeholder, width, tone string, disabled bool, isOpen func() bool) *scene.Instance {
	labelOf := func() string {
		v := value()
		for _, o := range options {
			if o.Value == v {
				return optionLabel(o)
			}
		}
		return placeholder
	}
	textColor := func() string {
		if value() == "" {
			return ThemeMuted
		}
		return ThemeText
	}
	opacity := "1"
	if disabled {
		opacity = "0.5"
	}
	// 下拉箭头随浮层展开态旋转 180 度，带 transform 过渡。
	SelectChevron := func(scene.Props) *scene.Instance { return selectChevronNode(isOpen) }
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"select-trigger",Key:"gx-role",},scene.Op{Code:scene.OpDynAttr,Key:"width",Slot:0,},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:1,},scene.Op{Code:scene.OpDynAttr,Key:"border",Slot:2,},scene.Op{Code:scene.OpDynAttr,Key:"border-width",Slot:3,},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:4,},scene.Op{Code:scene.OpDynAttr,Key:"corner-style",Slot:5,},scene.Op{Code:scene.OpAttr,Arg:"6",Key:"padding",},scene.Op{Code:scene.OpDynAttr,Key:"height",Slot:6,},scene.Op{Code:scene.OpAttr,Arg:"row",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"space-between",Key:"justify-content",},scene.Op{Code:scene.OpAttr,Arg:"8",Key:"gap",},scene.Op{Code:scene.OpDynAttr,Key:"opacity",Slot:7,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:8,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:9,},scene.Op{Code:scene.OpDynChild,Slot:10,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpComp,Arg:"SelectChevron",Slot:11,},scene.Op{Code:scene.OpClose,},},N:12,},func() any{return width},func() any{return ThemeInputBg},func() any{return ThemeBorder},func() any{return HairlineWidth},func() any{return RadiusControl},func() any{return CornerStyleContinuous},func() any{return ControlHeight},func() any{return opacity},func() any{return textColor ( )},func() any{return FontBody},func() any{return labelOf ( )},func() any{return SelectChevron(scene.Props{})})
}

// selectChevronNode 下拉箭头（canvas 矢量节点）。transform 必须落在 canvas 节点
// 本身而非外层包装，否则旋转会被 overflow 裁掉；展开态 180deg，收起态 0deg，
// transition 让旋转有平滑动画。
func selectChevronNode(isOpen func() bool) *scene.Instance {
	ops, _ := gxicon.IconOps("chevron-down", "", gxicon.ParseOptions{
		Size: 14,
		Color: ThemeMuted,
		StrokeWidth: 1.8,
	})
	transform := func() any {
		if isOpen() {
			return "rotate(180deg)"
		}
		return "rotate(0deg)"
	}
	return scene.Render(scene.Template{Ops: []scene.Op{
		el("canvas"),
		attr("gx-role", "select-chevron"),
		attr("width", "14"),
		attr("height", "14"),
		attr(canvas.PropKey, canvas.Encode(ops)),
		attr("transition", "transform 180ms ease"),
		dynAttr("transform", 0),
		closeEl(),
	}, N: 1}, transform)
}

func selectMenu(value func() string, options func() []Option, onChange func() scene.Handler, st *PopoverState, width string) *scene.Instance {
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"select-menu",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"column",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"2",Key:"gap",},scene.Op{Code:scene.OpDynAttr,Key:"width",Slot:0,},scene.Op{Code:scene.OpAttr,Arg:"4",Key:"padding",},scene.Op{Code:scene.OpFor,Slot:1,},scene.Op{Code:scene.OpClose,},},N:2,},func() any{return width},scene.ForGetterOfSignal[Option](func() []Option {return options ( )},func(o Option) any {return o . Value},func(o func() Option) *scene.Instance {return selectOptionItem(o(),value,onChange,st)}))
}

func selectOptionItem(o Option, value func() string, onChange func() scene.Handler, st *PopoverState) *scene.Instance {
	selected := func() bool { return value() == o.Value }
	disabled := o.Disabled
	onClick := func(ctx scene.EventContext) {
		if disabled {
			return
		}
		emitValue(onChange(), ctx, o.Value) // 回传选中值
		st.Close()                          // 选中后关闭浮层
	}
	bg := func() string {
		if selected() {
			return ThemeFill
		}
		return ThemePanel
	}
	color := func() string {
		if selected() {
			return ThemeAccent
		}
		return ThemeText
	}
	// 选中勾用预制矢量图标组件（OpComp 插槽，语义对齐原 opComp）。
	SelectCheck := func(scene.Props) *scene.Instance {
		if selected() {
			return iconNode("check", 15, "primary")
		}
		return nil
	}
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"select-option",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"row",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"space-between",Key:"justify-content",},scene.Op{Code:scene.OpAttr,Arg:"8",Key:"gap",},scene.Op{Code:scene.OpAttr,Arg:"6",Key:"padding",},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:0,},scene.Op{Code:scene.OpDynAttr,Key:"corner-style",Slot:1,},scene.Op{Code:scene.OpAttr,Arg:"bg 140ms ease",Key:"transition",},scene.Op{Code:scene.OpEvent,Key:"onClick",Slot:2,},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:3,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:4,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:5,},scene.Op{Code:scene.OpDynChild,Slot:6,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpComp,Arg:"SelectCheck",Slot:7,},scene.Op{Code:scene.OpClose,},},N:8,},func() any{return RadiusSmall},func() any{return CornerStyleContinuous},func() any{return onClick},func() any{return bg ( )},func() any{return color ( )},func() any{return FontBody},func() any{return optionLabel ( o )},func() any{return SelectCheck(scene.Props{})})
}
