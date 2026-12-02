package widgets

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

	gxscene "github.com/robertpanvip/gox-core/runtime/scene"
)

var tooltipSeq atomic.Uint64

// Tooltip 构造一个悬浮提示组件实例。
func Tooltip(props gxscene.Props) *gxscene.Instance {
	uid := "tooltip-" + strconv.FormatUint(tooltipSeq.Add(1), 10)

	stateGet := gxscene.Get[*PopoverState](props, "state")
	openGet := gxscene.Get[bool](props, "open")
	placement := gxscene.Get[string](props, "placement")
	offset := gxscene.Get[string](props, "offset")
	width := gxscene.Get[string](props, "width")
	triggerGet := gxscene.Get[any](props, "trigger")
	contentGet := gxscene.Get[any](props, "content")

	// 变更回调与开关查询：优先内部 state，否则走受控 open/onOpenChange。
	setOpen := func(v bool) {
		if st := stateGet(); st != nil {
			st.Set(v)
		}
		if cb, ok := props["onOpenChange"].(func(bool)); ok && cb != nil {
			cb(v)
		}
	}
	isOpen := func() bool {
		if st := stateGet(); st != nil {
			return st.IsOpen()
		}
		return openGet()
	}

	buildChild := func(v any) *gxscene.Instance {
		if inst, ok := v.(*gxscene.Instance); ok && inst != nil {
			return inst
		}
		return nil
	}
	// OpComp 插槽，语义对齐原 opComp（TooltipTrigger / TooltipContent）。
	TooltipTrigger := func(gxscene.Props) *gxscene.Instance { return buildChild(triggerGet()) }
	TooltipContent := func(gxscene.Props) *gxscene.Instance { return buildChild(contentGet()) }
	onEnter := func(gxscene.EventContext) { setOpen(true) }
	onLeave := func(gxscene.EventContext) { setOpen(false) }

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

	return gxscene.Render(gxscene.Template{Ops:[]gxscene.Op{gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"tooltip-anchor",Key:"gx-role",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"gx-anchor-id",Slot:0,},gxscene.Op{Code:gxscene.OpAttr,Arg:"column",Key:"flex-direction",},gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpEvent,Key:"onMouseEnter",Slot:1,},gxscene.Op{Code:gxscene.OpEvent,Key:"onMouseLeave",Slot:2,},gxscene.Op{Code:gxscene.OpComp,Arg:"TooltipTrigger",Slot:3,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpBranch,Slot:4,},gxscene.Op{Code:gxscene.OpClose,},},N:5,}, func() any{ return uid }, func() any{ return onEnter }, func() any{ return onLeave }, func() any{ return TooltipTrigger(gxscene.Props{}) }, gxscene.BranchGetter(func() int{if isOpen() { return 0 }
return -1 }, func() *gxscene.Instance { return gxscene.Render(gxscene.Template{Ops:[]gxscene.Op{gxscene.Op{Code:gxscene.OpElem,Arg:"#frag",},gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"tooltip",Key:"gx-role",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"gx-anchor",Slot:0,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"gx-placement",Slot:1,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"gx-offset",Slot:2,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"bg",Slot:3,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border-radius",Slot:4,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border",Slot:5,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border-width",Slot:6,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"box-shadow",Slot:7,},gxscene.Op{Code:gxscene.OpAttr,Arg:"6",Key:"padding",},gxscene.Op{Code:gxscene.OpAttr,Arg:"column",Key:"flex-direction",},gxscene.Op{Code:gxscene.OpOptAttr,Key:"width",Slot:8,},gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpComp,Arg:"TooltipContent",Slot:9,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpClose,},},N:10,}, func() any{ return uid }, func() any{ return floatPlacement() }, func() any{ return floatOffset() }, func() any{ return ThemeMaterial }, func() any{ return RadiusSmall }, func() any{ return ThemeHairline }, func() any{ return HairlineWidth }, func() any{ return ShadowFloat }, func() any{ return width() }, func() any{ return TooltipContent(gxscene.Props{}) }) }))
}
