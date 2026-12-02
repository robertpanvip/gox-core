package widgets

import (
	gxscene "github.com/robertpanvip/gox-core/runtime/scene"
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
func Tabs(props gxscene.Props) *gxscene.Instance {
	value := gxscene.Get[string](props, "value")
	tabs := optionsFrom(props, "tabs")
	onChange := gxscene.Get[gxscene.Handler](props, "onChange")
	tone := gxscene.Get[string](props, "tone")
	width := gxscene.Get[string](props, "width")
	tabWidth := gxscene.Get[string](props, "tab-width")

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
	ops := []gxscene.Op{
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
		gxscene.Op{Code: gxscene.OpFor, Slot: tabForSlot},
		closeEl(),
	)
	// 内容面板（仅在有 panels 时挂 Branch）
	if len(panels) > 0 {
		ops = append(ops, gxscene.Op{Code: gxscene.OpBranch, Slot: panelBranchSlot})
	}
	ops = append(ops, closeEl())

	tabFor := gxscene.NewFor(
		func() []any {
			ts := tabs()
			out := make([]any, len(ts))
			for i, o := range ts {
				out[i] = tabItemInput{index: i, option: o}
			}
			return out
		},
		func(v any) any { return v.(tabItemInput).option.Value },
		func(v any) *gxscene.Instance {
			in := v.(tabItemInput)
			return tabItem(in.index, in.option, value, tone(), onChange(), tabWidth())
		},
	)

	getters := []func() any{func() any { return tabFor }}
	if len(panels) > 0 {
		builders := make([]func() *gxscene.Instance, len(panels))
		for i, p := range panels {
			panelGetter := p
			builders[i] = func() *gxscene.Instance {
				v := panelGetter()
				if inst, ok := v.(*gxscene.Instance); ok {
					return inst
				}
				return nil
			}
		}
		branch := gxscene.NewBranch(
			func() int { return clampInt(activeIndex(), 0, len(builders)-1) },
			builders...,
		)
		getters = append(getters, func() any { return branch })
	}
	return gxscene.Render(gxscene.Template{Ops: ops, N: nSlots}, getters...)
}

type tabItemInput struct {
	index  int
	option Option
}

func tabItem(index int, o Option, value func() string, tone string, onChange gxscene.Handler, tabWidth string) *gxscene.Instance {
	active := func() bool { return value() == o.Value }
	disabled := o.Disabled
	onClick := func(ctx gxscene.EventContext) {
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
	return gxscene.Render(gxscene.Template{Ops:[]gxscene.Op{gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"tab",Key:"gx-role",},gxscene.Op{Code:gxscene.OpOptAttr,Key:"width",Slot:0,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"height",Slot:1,},gxscene.Op{Code:gxscene.OpAttr,Arg:"6",Key:"padding",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border-radius",Slot:2,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"font-size",Slot:3,},gxscene.Op{Code:gxscene.OpAttr,Arg:"center",Key:"align-items",},gxscene.Op{Code:gxscene.OpAttr,Arg:"center",Key:"justify-content",},gxscene.Op{Code:gxscene.OpAttr,Arg:"bg 160ms ease, color 160ms ease",Key:"transition",},gxscene.Op{Code:gxscene.OpEvent,Key:"onClick",Slot:4,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"bg",Slot:5,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"color",Slot:6,},gxscene.Op{Code:gxscene.OpDynChild,Slot:7,},gxscene.Op{Code:gxscene.OpClose,},},N:8,}, func() any{ return tabWidth }, func() any{ return ControlHeightSmall }, func() any{ return RadiusSmall }, func() any{ return FontBody }, func() any{ return onClick }, func() any{ return bg() }, func() any{ return color() }, func() any{ return optionLabel(o) })
}

// panelsFrom 读取内容面板 getter 列表，兼容 []func() any 与 func() []func() any。
func panelsFrom(props gxscene.Props, key string) []func() any {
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
func Segmented(props gxscene.Props) *gxscene.Instance {
	// 支持 "options" 与 "segments" 两种键。
	optsProps := props
	if _, ok := props["options"]; !ok {
		if seg, ok := props["segments"]; ok {
			cp := make(gxscene.Props, len(props)+1)
			for k, v := range props {
				cp[k] = v
			}
			cp["options"] = seg
			optsProps = cp
		}
	}
	value := gxscene.Get[string](props, "value")
	options := optionsFrom(optsProps, "options")
	onChange := gxscene.Get[gxscene.Handler](props, "onChange")
	tone := gxscene.Get[string](props, "tone")
	width := gxscene.Get[string](props, "width")

	items := func() []tabItemInput {
		os := options()
		out := make([]tabItemInput, len(os))
		for i, o := range os {
			out[i] = tabItemInput{index: i, option: o}
		}
		return out
	}
	return gxscene.Render(gxscene.Template{Ops:[]gxscene.Op{gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"segmented",Key:"gx-role",},gxscene.Op{Code:gxscene.OpAttr,Arg:"row",Key:"flex-direction",},gxscene.Op{Code:gxscene.OpAttr,Arg:"2",Key:"gap",},gxscene.Op{Code:gxscene.OpOptAttr,Key:"width",Slot:0,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border",Slot:1,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border-width",Slot:2,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border-radius",Slot:3,},gxscene.Op{Code:gxscene.OpAttr,Arg:"3",Key:"padding",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"bg",Slot:4,},gxscene.Op{Code:gxscene.OpFor,Slot:5,},gxscene.Op{Code:gxscene.OpClose,},},N:6,}, func() any{ return width() }, func() any{ return ThemeBorder }, func() any{ return HairlineWidth }, func() any{ return RadiusControl }, func() any{ return ThemePanel }, gxscene.ForGetterOfSignal[tabItemInput](func() []tabItemInput { return items() },func(v tabItemInput) any { return v.option.Value },func(v func() tabItemInput) *gxscene.Instance { return tabItem(v().index, v().option, value, tone(), onChange(), "") }))
}
