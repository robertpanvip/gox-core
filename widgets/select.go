package widgets

import (
	gxscene "github.com/robertpanvip/gox-core/runtime/scene"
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
func Select(props gxscene.Props) *gxscene.Instance {
	value := gxscene.Get[string](props, "value")
	options := optionsFrom(props, "options")
	onChange := gxscene.Get[gxscene.Handler](props, "onChange")
	placeholder := gxscene.Get[string](props, "placeholder")
	width := gxscene.Get[string](props, "width")
	menuWidth := gxscene.Get[string](props, "menu-width")
	tone := gxscene.Get[string](props, "tone")
	placement := gxscene.Get[string](props, "placement")
	disabled := gxscene.Get[bool](props, "disabled")
	stateGet := gxscene.Get[*PopoverState](props, "state")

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
	trigger := func() any { return selectTrigger(value, options(), ph, w, tone(), disabled()) }
	// content：菜单列表。点击选项 → 回传 + 关闭。
	content := func() any {
		return selectMenu(value, options, onChange, st, mw)
	}

	return Popover(gxscene.Props{
		"state":     func() any { return st },
		"placement": func() any { return pl },
		"trigger":   trigger,
		"content":   content,
	})
}

func selectTrigger(value func() string, options []Option, placeholder, width, tone string, disabled bool) *gxscene.Instance {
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
	// 下拉箭头用预制矢量图标组件（OpComp 插槽，语义对齐原 opComp）。
	SelectChevron := func(gxscene.Props) *gxscene.Instance { return iconNode("chevron-down", 14, "muted") }
	return gxscene.Render(gxscene.Template{Ops:[]gxscene.Op{gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"select-trigger",Key:"gx-role",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"width",Slot:0,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"bg",Slot:1,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border",Slot:2,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border-width",Slot:3,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border-radius",Slot:4,},gxscene.Op{Code:gxscene.OpAttr,Arg:"6",Key:"padding",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"height",Slot:5,},gxscene.Op{Code:gxscene.OpAttr,Arg:"row",Key:"flex-direction",},gxscene.Op{Code:gxscene.OpAttr,Arg:"center",Key:"align-items",},gxscene.Op{Code:gxscene.OpAttr,Arg:"space-between",Key:"justify-content",},gxscene.Op{Code:gxscene.OpAttr,Arg:"8",Key:"gap",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"opacity",Slot:6,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"color",Slot:7,},gxscene.Op{Code:gxscene.OpElem,Arg:"span",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"font-size",Slot:8,},gxscene.Op{Code:gxscene.OpDynChild,Slot:9,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpComp,Arg:"SelectChevron",Slot:10,},gxscene.Op{Code:gxscene.OpClose,},},N:11,}, func() any{ return width }, func() any{ return ThemeInputBg }, func() any{ return ThemeBorder }, func() any{ return HairlineWidth }, func() any{ return RadiusControl }, func() any{ return ControlHeight }, func() any{ return opacity }, func() any{ return textColor() }, func() any{ return FontBody }, func() any{ return labelOf() }, func() any{ return SelectChevron(gxscene.Props{}) })
}

func selectMenu(value func() string, options func() []Option, onChange func() gxscene.Handler, st *PopoverState, width string) *gxscene.Instance {
	return gxscene.Render(gxscene.Template{Ops:[]gxscene.Op{gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"select-menu",Key:"gx-role",},gxscene.Op{Code:gxscene.OpAttr,Arg:"column",Key:"flex-direction",},gxscene.Op{Code:gxscene.OpAttr,Arg:"2",Key:"gap",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"width",Slot:0,},gxscene.Op{Code:gxscene.OpAttr,Arg:"4",Key:"padding",},gxscene.Op{Code:gxscene.OpFor,Slot:1,},gxscene.Op{Code:gxscene.OpClose,},},N:2,}, func() any{ return width }, gxscene.ForGetterOfSignal[Option](func() []Option { return options() },func(o Option) any { return o.Value },func(o func() Option) *gxscene.Instance { return selectOptionItem(o(), value, onChange, st) }))
}

func selectOptionItem(o Option, value func() string, onChange func() gxscene.Handler, st *PopoverState) *gxscene.Instance {
	selected := func() bool { return value() == o.Value }
	disabled := o.Disabled
	onClick := func(ctx gxscene.EventContext) {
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
	SelectCheck := func(gxscene.Props) *gxscene.Instance {
		if selected() {
			return iconNode("check", 15, "primary")
		}
		return nil
	}
	return gxscene.Render(gxscene.Template{Ops:[]gxscene.Op{gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"select-option",Key:"gx-role",},gxscene.Op{Code:gxscene.OpAttr,Arg:"row",Key:"flex-direction",},gxscene.Op{Code:gxscene.OpAttr,Arg:"center",Key:"align-items",},gxscene.Op{Code:gxscene.OpAttr,Arg:"space-between",Key:"justify-content",},gxscene.Op{Code:gxscene.OpAttr,Arg:"8",Key:"gap",},gxscene.Op{Code:gxscene.OpAttr,Arg:"6",Key:"padding",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border-radius",Slot:0,},gxscene.Op{Code:gxscene.OpAttr,Arg:"bg 140ms ease",Key:"transition",},gxscene.Op{Code:gxscene.OpEvent,Key:"onClick",Slot:1,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"bg",Slot:2,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"color",Slot:3,},gxscene.Op{Code:gxscene.OpElem,Arg:"span",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"font-size",Slot:4,},gxscene.Op{Code:gxscene.OpDynChild,Slot:5,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpComp,Arg:"SelectCheck",Slot:6,},gxscene.Op{Code:gxscene.OpClose,},},N:7,}, func() any{ return RadiusSmall }, func() any{ return onClick }, func() any{ return bg() }, func() any{ return color() }, func() any{ return FontBody }, func() any{ return optionLabel(o) }, func() any{ return SelectCheck(gxscene.Props{}) })
}
