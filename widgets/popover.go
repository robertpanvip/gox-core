package widgets

import Signal "github.com/robertpanvip/gox-core/runtime/signal"

// Popover 浮层组件——下拉菜单/Select/Dropdown/Tooltip 的共同底座。
//
// 它把「锚点 + 遮罩 + 浮层」组合成一棵场景树，并用条件分支（OpBranch）在 open
// 变化时动态挂载/卸载浮层子树。所有定位语义都编码进 gx-* 属性由后端解释
// （见 backend/skia/overlay.go 与 rust/src/render.rs），host 与组件库零侵入。
//
// 场景树结构：
//
//	#frag (Popover)
//	├── div[gx-anchor-id]        ← 锚点包装（trigger 子树挂在其下，矩形贴合 trigger）
//	│   └── <trigger subtree>    (OpComp slot 0)
//	└── #frag (OpBranch slot 1)  ← selector = open ? 1 : 0
//	    ├── [1] div[gx-role=scrim, onClick=close]   ← 全屏遮罩，点外部关闭
//	    │       div[gx-role=popover, gx-anchor, gx-placement, gx-offset]
//	    │       └── <content subtree> (builder 内 Render)
//	    └── [0] (空)
//
// 用法（非受控，内部状态）：
//
//	state := widgets.NewPopoverState()
//	widgets.Popover(Props{
//	    "state": state,
//	    "placement": "bottom-start",
//	    "trigger": func() any { return widgets.Button(Props{"label": "Open"}) },
//	    "content": func() any { return myMenu },
//	})
//	// 业务在别处：state.Toggle()
//
// 受控模式：传 "open" (func() bool) + "onOpenChange" (func(bool)) 代替 "state"。
import (
	"strconv"
	"sync/atomic"

	gxscene "github.com/robertpanvip/gox-core/runtime/scene"
)

var popoverSeq atomic.Uint64

// PopoverState 是 Popover 的开关状态，内部持有一个 bool sig 字段。
// 业务持有它即可在任意位置打开/关闭浮层（如选中菜单项后关闭）。
type PopoverState struct {
	open Signal.Signal[bool]
}

func NewPopoverState(initial bool) *PopoverState {
	var open = Signal.New(initial)
	return &PopoverState{open: open}
}

func (s *PopoverState) Open()             { s.open( true )}
func (s *PopoverState) Close()            { s.open( false )}
func (s *PopoverState) Toggle()           { s.open( !s.open() )}
func (s *PopoverState) Set(v bool)        { s.open( v )}
func (s *PopoverState) IsOpen() bool      { return s.open() }
// Getter 返回可用于 JSX 插值的 bool getter。
func (s *PopoverState) Getter() func() bool { return func() bool { return s.open() } }

// Popover 构造一个浮层组件实例。
// Props:
//   - state        *PopoverState（非受控；与 open/onOpenChange 二选一）
//   - open         func() bool（受控开关）
//   - onOpenChange func(bool)（受控变更回调）
//   - trigger      func() any → 返回 *gxscene.Instance（触发按钮子树）
//   - content      func() any → 返回 *gxscene.Instance（浮层内容子树）
//   - placement    string（bottom-start / bottom / top-start ...）
//   - offset       string（像素，缺省 "6"）
//   - width        string（浮层宽度，缺省按内容）
func Popover(props gxscene.Props) *gxscene.Instance {
	uid := "popover-" + strconv.FormatUint(popoverSeq.Add(1), 10)

	stateGet := gxscene.Get[*PopoverState](props, "state")
	openGet := gxscene.Get[bool](props, "open")
	placement := gxscene.Get[string](props, "placement")
	noScrim := gxscene.Get[bool](props, "noScrim")
	offset := gxscene.Get[string](props, "offset")
	width := gxscene.Get[string](props, "width")
	triggerGet := gxscene.Get[any](props, "trigger")
	contentGet := gxscene.Get[any](props, "content")

	// 变更回调：受控模式调业务 onOpenChange；非受控模式写内部 state。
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
		// 受控协议声明为 open: func() bool，但 gxscene.Get 只识别 func() any
		// getter——这里显式兑现 func() bool，否则类型断言失败恒为 false。
		if gb, ok := props["open"].(func() bool); ok {
			return gb()
		}
		return openGet()
	}

	// OpComp 插槽，语义对齐原 opComp（trigger / content）。
	buildContent := func() *gxscene.Instance {
		if inst, ok := contentGet().(*gxscene.Instance); ok {
			return inst
		}
		return nil
	}
	PopoverTrigger := func(gxscene.Props) *gxscene.Instance {
		if inst, ok := triggerGet().(*gxscene.Instance); ok {
			return inst
		}
		return nil
	}
	PopoverContent := func(gxscene.Props) *gxscene.Instance { return buildContent() }
	// trigger 点击 → toggle。同 Tooltip 的 setOpen(true/false)，这里取反当前态；
	// setOpen 内部同时处理非受控 state 与受控 onOpenChange。
	onTriggerClick := func(gxscene.EventContext) { setOpen(!isOpen()) }
	onScrimClick := func(gxscene.EventContext) { setOpen(false) }
	// placement/offset 有默认值（对齐原创建时快照）。
	floatPlacement := func() string {
		if v := placement(); v != "" {
			return v
		}
		return "bottom-start"
	}
	floatOffset := func() string {
		if v := offset(); v != "" {
			return v
		}
		return "6"
	}

	// 根透明包装 + trigger 包装层：onClick 绑在这一层而非 trigger 子树内部，
	// 任何命中 trigger 子节点的点击都能冒泡至此（对齐 Tooltip 的 hover 包装）。
	// 浮层开关用 JSX if（生成 OpBranch），语义对齐原 newBranch。
	// 遮罩点击关闭（noScrim 模式跳过——顶部菜单条场景用全局点击收起，
	// 不挡住相邻顶级菜单的点击切换，桌面语义）。
	return gxscene.Render(gxscene.Template{Ops:[]gxscene.Op{gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"anchor",Key:"gx-role",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"gx-anchor-id",Slot:0,},gxscene.Op{Code:gxscene.OpAttr,Arg:"column",Key:"flex-direction",},gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpEvent,Key:"onClick",Slot:1,},gxscene.Op{Code:gxscene.OpComp,Arg:"PopoverTrigger",Slot:2,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpBranch,Slot:3,},gxscene.Op{Code:gxscene.OpClose,},},N:4,}, func() any{ return uid }, func() any{ return onTriggerClick }, func() any{ return PopoverTrigger(gxscene.Props{}) }, gxscene.BranchGetter(func() int{if isOpen() { return 0 }
return -1 }, func() *gxscene.Instance { return gxscene.Render(gxscene.Template{Ops:[]gxscene.Op{gxscene.Op{Code:gxscene.OpElem,Arg:"#frag",},gxscene.Op{Code:gxscene.OpBranch,Slot:0,},gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"popover",Key:"gx-role",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"gx-anchor",Slot:1,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"gx-placement",Slot:2,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"gx-offset",Slot:3,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"bg",Slot:4,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border-radius",Slot:5,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border",Slot:6,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border-width",Slot:7,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"box-shadow",Slot:8,},gxscene.Op{Code:gxscene.OpAttr,Arg:"column",Key:"flex-direction",},gxscene.Op{Code:gxscene.OpAttr,Arg:"6",Key:"padding",},gxscene.Op{Code:gxscene.OpOptAttr,Key:"width",Slot:9,},gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpComp,Arg:"PopoverContent",Slot:10,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpClose,},},N:11,}, gxscene.BranchGetter(func() int{if !noScrim() { return 0 }
return -1 }, func() *gxscene.Instance { return gxscene.Render(gxscene.Template{Ops:[]gxscene.Op{gxscene.Op{Code:gxscene.OpElem,Arg:"#frag",},gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"scrim",Key:"gx-role",},gxscene.Op{Code:gxscene.OpEvent,Key:"onClick",Slot:0,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpClose,},},N:1,}, func() any{ return onScrimClick }) }), func() any{ return uid }, func() any{ return floatPlacement() }, func() any{ return floatOffset() }, func() any{ return ThemeMaterial }, func() any{ return RadiusCard }, func() any{ return ThemeHairline }, func() any{ return HairlineWidth }, func() any{ return ShadowFloat }, func() any{ return width() }, func() any{ return PopoverContent(gxscene.Props{}) }) }))
}
