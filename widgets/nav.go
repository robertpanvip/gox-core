package widgets

import (
	scene "github.com/robertpanvip/gox-core/runtime/scene"
)

// 导航类组件：Tabs / Segmented。
// 两者都基于 Option 列表 + 当前 value + onChange(BindValue) 的受控模式。

// Tabs 标签页。props:
//
//	value     func() string        当前激活 tab 的 value
//	tabs      []Option 等          标签项（label + value）
//	onChange  Handler              切换回传，用 BindValue 包装
//	panels    []func() any         每个 tab 对应的内容 getter（与 tabs 同序；可选）
//	tone      强调色
//	width     宽度
//	tab-width 单个标签宽（默认按内容 padding）
//
// panels 存在时用 OpBranch 按激活索引切换内容子树；未提供时 Tabs 只渲染标签栏，
// 业务自行在别处根据 value 决定内容。
 func Tabs(props scene.Props) *scene.Instance {
	value := scene.Get[string](props, "value")
	tabs := optionsFrom(props, "tabs")
	onChange := scene.Get[scene.Handler](props, "onChange")
	tone := scene.Get[string](props, "tone")
	width := scene.Get[string](props, "width")
	tabWidth := scene.Get[string](props, "tab-width")

	// panels: []func() any 或 func() []func() any
	panels := panelsFrom(props, "panels")

	activeIndex := func() int {
		v := value()
		for i, o := range tabs() {
			if o.Value == v {
				return i
			}
		}
		return 0
	}

	const (
		tabForSlot = iota // 0
		panelBranchSlot   // 1
		nSlots            // 2
	)
	ops := []scene.Op{
		el("div"), attr("gx-role", "tabs"),
		attr("flex-direction", "column"), attr("gap", "0"),
	}
	if w := width(); w != "" {
		ops = append(ops, attr("width", w))
	}
	// 标签栏
	ops = append(ops,
		el("div"), attr("flex-direction", "row"), attr("gap", "2"),
		attr("border", ThemeBorder), attr("border-width", HairlineWidth),
		attr("border-radius", RadiusControl), attr("padding", "3"), attr("bg", ThemePanel),
		scene.Op{Code: scene.OpFor, Slot: tabForSlot},
		closeEl(),
	)
	// 内容面板（仅在有 panels 时挂 Branch）
	if len(panels) > 0 {
		ops = append(ops, scene.Op{Code: scene.OpBranch, Slot: panelBranchSlot})
	}
	ops = append(ops, closeEl())

	tabFor := scene.NewFor(
		func() []any {
			ts := tabs()
			out := make([]any, len(ts))
			for i, o := range ts {
				out[i] = tabItemInput{index: i, option: o}
			}
			return out
		},
		func(v any) any { return v.(tabItemInput).option.Value },
		func(v any) *scene.Instance {
			in := v.(tabItemInput)
			return tabItem(in.index, in.option, value, tone(), onChange(), tabWidth())
		},
	)

	getters := []func() any{func() any { return tabFor }}
	if len(panels) > 0 {
		builders := make([]func() *scene.Instance, len(panels))
		for i, p := range panels {
			panelGetter := p
			builders[i] = func() *scene.Instance {
				v := panelGetter()
				if inst, ok := v.(*scene.Instance); ok {
					return inst
				}
				return nil
			}
		}
		branch := scene.NewBranch(
			func() int { return clampInt(activeIndex(), 0, len(builders)-1) },
			builders...,
		)
		getters = append(getters, func() any { return branch })
	}
	return scene.Render(scene.Template{Ops: ops, N: nSlots}, getters...)
}

type tabItemInput struct {
	index  int
	option Option
}

func tabItem(index int, o Option, value func() string, tone string, onChange scene.Handler, tabWidth string) *scene.Instance {
	active := func() bool { return value() == o.Value }
	disabled := o.Disabled
	onClick := func(ctx scene.EventContext) {
		if disabled {
			return
		}
		emitValue(onChange, ctx, o.Value)
	}
	bg := func() string {
		if active() {
			return toneColor(tone)
		}
		return ThemePanel
	}
	color := func() string {
		if active() {
			return ThemeOnAccent
		}
		return ThemeMuted
	}
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"tab",Key:"gx-role",},scene.Op{Code:scene.OpOptAttr,Key:"width",Slot:0,},scene.Op{Code:scene.OpDynAttr,Key:"height",Slot:1,},scene.Op{Code:scene.OpAttr,Arg:"6",Key:"padding",},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:2,},scene.Op{Code:scene.OpDynAttr,Key:"corner-style",Slot:3,},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:4,},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"justify-content",},scene.Op{Code:scene.OpAttr,Arg:"bg 160ms ease, color 160ms ease",Key:"transition",},scene.Op{Code:scene.OpEvent,Key:"onClick",Slot:5,},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:6,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:7,},scene.Op{Code:scene.OpDynChild,Slot:8,},scene.Op{Code:scene.OpClose,},},N:9,}, func() any{ return tabWidth }, func() any{ return ControlHeightSmall }, func() any{ return RadiusSmall }, func() any{ return CornerStyleContinuous }, func() any{ return FontBody }, func() any{ return onClick }, func() any{ return bg() }, func() any{ return color() }, func() any{ return optionLabel(o) })
}

// panelsFrom 读取内容面板 getter 列表，兼容 []func() any 与 func() []func() any。
func panelsFrom(props scene.Props, key string) []func() any {
	raw, ok := props[key]
	if !ok {
		return nil
	}
	switch v := evalProp(raw).(type) {
	case []func() any:
		return v
	case func() []func() any:
		return v()
	default:
		return nil
	}
}

func clampInt(v, lo, hi int) int {
	if hi < lo {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// Segmented 分段控件（偏设置切换的紧凑标签栏，语义与 Tabs 相同但无 panels）。
// props: value, options(alias: segments), onChange(BindValue), tone, width。
 func Segmented(props scene.Props) *scene.Instance {
	// 支持 "options" 与 "segments" 两种键。
	optsProps := props
	if _, ok := props["options"]; !ok {
		if seg, ok := props["segments"]; ok {
			cp := make(scene.Props, len(props)+1)
			for k, v := range props {
				cp[k] = v
			}
			cp["options"] = seg
			optsProps = cp
		}
	}
	value := scene.Get[string](props, "value")
	options := optionsFrom(optsProps, "options")
	onChange := scene.Get[scene.Handler](props, "onChange")
	tone := scene.Get[string](props, "tone")
	width := scene.Get[string](props, "width")

	items := func() []tabItemInput {
		os := options()
		out := make([]tabItemInput, len(os))
		for i, o := range os {
			out[i] = tabItemInput{index: i, option: o}
		}
		return out
	}
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"segmented",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"row",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"2",Key:"gap",},scene.Op{Code:scene.OpOptAttr,Key:"width",Slot:0,},scene.Op{Code:scene.OpDynAttr,Key:"border",Slot:1,},scene.Op{Code:scene.OpDynAttr,Key:"border-width",Slot:2,},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:3,},scene.Op{Code:scene.OpDynAttr,Key:"corner-style",Slot:4,},scene.Op{Code:scene.OpAttr,Arg:"3",Key:"padding",},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:5,},scene.Op{Code:scene.OpFor,Slot:6,},scene.Op{Code:scene.OpClose,},},N:7,}, func() any{ return width() }, func() any{ return ThemeBorder }, func() any{ return HairlineWidth }, func() any{ return RadiusControl }, func() any{ return CornerStyleContinuous }, func() any{ return ThemePanel }, scene.ForGetterOfSignal[tabItemInput](func() []tabItemInput { return items() },func(v tabItemInput) any { return v.option.Value },func(v func() tabItemInput) *scene.Instance { return tabItem(v().index, v().option, value, tone(), onChange(), "") }))
}
