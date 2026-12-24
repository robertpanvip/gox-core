package widgets

import Signal "github.com/robertpanvip/gox-core/runtime/signal"

// Tooltip 悬浮提示——Popover 的轻量变体。与 Popover 的差异：
//   - 触发方式是 hover（onMouseEnter / onMouseLeave），不是点击；
//   - 没有全屏 scrim 遮罩，不拦截点击（提示浮层须 pointer-events:none 语义，
//     由后端按 gx-role=tooltip 处理，见 STYLE.md）；
//   - 鼠标移出 trigger 即关闭，不提供"点外部关闭"。
//
// 事件驱动：锚点包装节点上绑定 onMouseEnter/onMouseLeave 两个 handler，分别
// 打开/关闭一个 PopoverState；浮层子树用 OpBranch 按 open 动态挂载，与 Popover
// 共用同一套 gx-anchor/gx-placement/gx-offset 定位协议，因此跨后端天然一致。
// 后端只需在命中 tooltip-anchor 子树时派发标准 mouseEnter/mouseLeave 事件即可。
//
// Props:
//   - state        *PopoverState（非受控；与 open/onOpenChange 二选一）
//   - open         func() bool（受控开关）
//   - onOpenChange func(bool)（受控变更回调）
//   - trigger      func() any → *Instance（hover 目标子树）
//   - content      func() any → *Instance（提示气泡子树）
//   - placement    string（默认 "top"）
//   - offset       string（像素，默认 "6"）
//   - width        string（可选）
import (
	"strconv"
	"sync/atomic"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
)

var tooltipSeq atomic.Uint64

// Tooltip 构造一个悬浮提示组件实例。
 type TooltipProps struct {
	 State *PopoverState
	  Open Signal.Signal[bool]  
	  Placement Signal.Signal[string]  
	  Offset Signal.Signal[string]  
	  Width Signal.Signal[string]  
	 Trigger func() any
	 Content func() any
	 OnOpenChange func(bool)
}

 func Tooltip(props TooltipProps) *scene.Instance {
	uid := "tooltip-" + strconv.FormatUint(tooltipSeq.Add(1), 10)

	stateGet := func() *PopoverState { return props.State }
	openGet := func() bool { return props.Open() }
	placement := func() string { return props.Placement() }
	offset := func() string { return props.Offset() }
	width := func() string { return props.Width() }
	triggerGet := func() any {
		if props.Trigger == nil { return nil }
		return props.Trigger()
	}
	contentGet := func() any {
		if props.Content == nil { return nil }
		return props.Content()
	}

	// 变更回调与开关查询：优先内部 state，否则走受控 open/onOpenChange。
	setOpen := func(v bool) {
		if st := stateGet(); st != nil {
			st.Set(v)
		}
		if props.OnOpenChange != nil {
			props.OnOpenChange(v)
		}
	}
	isOpen := func() bool {
		if st := stateGet(); st != nil {
			return st.IsOpen()
		}
		return openGet()
	}

	buildChild := func(v any) *scene.Instance {
		if inst, ok := v.(*scene.Instance); ok && inst != nil {
			return inst
		}
		return nil
	}
	// OpComp 插槽，语义对齐原 opComp（TooltipTrigger / TooltipContent）。
	TooltipTrigger := func(scene.Props) *scene.Instance { return buildChild(triggerGet()) }
	TooltipContent := func(scene.Props) *scene.Instance { return buildChild(contentGet()) }
	onEnter := func(scene.EventContext) { setOpen(true) }
	onLeave := func(scene.EventContext) { setOpen(false) }

	// 浮层位置参数：空则用默认值。
	floatPlacement := func() string {
		if p := placement(); p != "" {
			return p
		}
		return "top"
	}
	floatOffset := func() string {
		if o := offset(); o != "" {
			return o
		}
		return "6"
	}

	// 淡入淡出：浮层从条件卸载改为常驻 + opacity 切换（后端 Animator 只对已存在
	// 节点做 transition，新挂载节点无 from 值可插值，必然瞬间出现/消失）。
	// Tooltip 浮层始终 pointer-events=none（提示气泡不该拦截点击），仅 opacity
	// 随开关 0↔1 走过渡；gx-anchor 脱离 flex 流，常驻不撑开 anchor。
	floatOpacity := func() string {
		if isOpen() {
			return "1"
		}
		return "0"
	}
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"tooltip-anchor",Key:"gx-role",},scene.Op{Code:scene.OpDynAttr,Key:"gx-anchor-id",Slot:0,},scene.Op{Code:scene.OpAttr,Arg:"column",Key:"flex-direction",},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpEvent,Key:"onMouseEnter",Slot:1,},scene.Op{Code:scene.OpEvent,Key:"onMouseLeave",Slot:2,},scene.Op{Code:scene.OpComp,Arg:"TooltipTrigger",Slot:3,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"tooltip",Key:"gx-role",},scene.Op{Code:scene.OpDynAttr,Key:"gx-anchor",Slot:4,},scene.Op{Code:scene.OpDynAttr,Key:"gx-placement",Slot:5,},scene.Op{Code:scene.OpDynAttr,Key:"gx-offset",Slot:6,},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:7,},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:8,},scene.Op{Code:scene.OpDynAttr,Key:"corner-style",Slot:9,},scene.Op{Code:scene.OpDynAttr,Key:"border",Slot:10,},scene.Op{Code:scene.OpDynAttr,Key:"border-width",Slot:11,},scene.Op{Code:scene.OpDynAttr,Key:"box-shadow",Slot:12,},scene.Op{Code:scene.OpAttr,Arg:"6",Key:"padding",},scene.Op{Code:scene.OpAttr,Arg:"column",Key:"flex-direction",},scene.Op{Code:scene.OpOptAttr,Key:"width",Slot:13,},scene.Op{Code:scene.OpDynAttr,Key:"opacity",Slot:14,},scene.Op{Code:scene.OpAttr,Arg:"none",Key:"pointer-events",},scene.Op{Code:scene.OpAttr,Arg:"opacity 140ms ease",Key:"transition",},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpComp,Arg:"TooltipContent",Slot:15,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:16,},func() any{return uid},func() any{return onEnter},func() any{return onLeave},func() any{return TooltipTrigger(scene.Props{})},func() any{return uid},func() any{return floatPlacement ( )},func() any{return floatOffset ( )},func() any{return ThemeMaterial},func() any{return RadiusSmall},func() any{return CornerStyleContinuous},func() any{return ThemeHairline},func() any{return HairlineWidth},func() any{return ShadowFloat},func() any{return width ( )},func() any{return floatOpacity ( )},func() any{return TooltipContent(scene.Props{})})
}
