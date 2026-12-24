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

	scene "github.com/robertpanvip/gox-core/runtime/scene"
)

var popoverSeq atomic.Uint64

// PopoverState 是 Popover 的开关状态，内部持有一个 bool sig 字段。
// 业务持有它即可在任意位置打开/关闭浮层（如选中菜单项后关闭）。
 type PopoverState struct {
	 open Signal.Signal[bool]
}

 func NewPopoverState(initial bool) *PopoverState {
	var open = Signal.New(initial)
	return &PopoverState{open:open}
}

 func (s *PopoverState) Open()             { s.open(true) }
 func (s *PopoverState) Close()            { s.open(false) }
 func (s *PopoverState) Toggle()           { s.open(!s.open()) }
 func (s *PopoverState) Set(v bool)        { s.open(v) }
 func (s *PopoverState) IsOpen() bool      { return s.open() }
// Getter 返回可用于 JSX 插值的 bool getter。
 func (s *PopoverState) Getter() func() bool { return func() bool { return s.open() } }

// PopoverProps 是 Popover 的静态 props 契约。
 type PopoverProps struct {
	 State *PopoverState // 非受控；与 open/onOpenChange 二选一
	  Open Signal.Signal[bool]   // 受控开关
	 OnOpenChange func(bool)
	 Trigger func() any // 返回 *scene.Instance（触发按钮子树）
	 Content func() any // 返回 *scene.Instance（浮层内容子树）
	  Placement Signal.Signal[string]  
	  Offset Signal.Signal[string]  
	  Width Signal.Signal[string]  
	  NoScrim Signal.Signal[bool]  
}

// Popover 构造一个浮层组件实例。
// Props:
//   - state        *PopoverState（非受控；与 open/onOpenChange 二选一）
//   - open         bool（受控开关，可传 getter）
//   - onOpenChange func(bool)（受控变更回调）
//   - trigger      func() any → 返回 *scene.Instance（触发按钮子树）
//   - content      func() any → 返回 *scene.Instance（浮层内容子树）
//   - placement    string（bottom-start / bottom / top-start ...）
//   - offset       string（像素，缺省 "6"）
//   - width        string（浮层宽度，缺省按内容）
 func Popover(props PopoverProps) *scene.Instance {
	uid := "popover-" + strconv.FormatUint(popoverSeq.Add(1), 10)

	stateGet := func() *PopoverState { return props.State }
	openGet := func() bool { return props.Open() }
	placement := func() string { return props.Placement() }
	noScrim := func() bool { return props.NoScrim() }
	offset := func() string { return props.Offset() }
	width := func() string { return props.Width() }
	triggerGet := func() any {
		if props.Trigger == nil {
			return nil
		}
		return props.Trigger()
	}
	contentGet := func() any {
		if props.Content == nil {
			return nil
		}
		return props.Content()
	}

	// 变更回调：受控模式调业务 onOpenChange；非受控模式写内部 state。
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

	// OpComp 插槽，语义对齐原 opComp（trigger / content）。
	buildContent := func() *scene.Instance {
		if inst, ok := contentGet().(*scene.Instance); ok {
			return inst
		}
		return nil
	}
	PopoverTrigger := func(scene.Props) *scene.Instance {
		if inst, ok := triggerGet().(*scene.Instance); ok {
			return inst
		}
		return nil
	}
	PopoverContent := func(scene.Props) *scene.Instance { return buildContent() }
	// trigger 点击 → toggle。同 Tooltip 的 setOpen(true/false)，这里取反当前态；
	// setOpen 内部同时处理非受控 state 与受控 onOpenChange。
	onTriggerClick := func(scene.EventContext) { setOpen(!isOpen()) }
	onScrimClick := func(scene.EventContext) { setOpen(false) }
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

	// 淡入淡出：浮层从"条件卸载（OpBranch）"改为"常驻 + opacity/pointer-events 切换"。
	// 后端 Animator 只对已存在节点的属性变化做 transition，新挂载节点无 from 值可插值，
	// 所以条件卸载时浮层必然瞬间出现/消失（生硬）。常驻后 opacity 由 0→1 走过渡即可淡入。
	// 浮层由 gx-role 识别为 overlay 脱离 flex 流、单独定位，常驻不撑开 anchor；
	// 隐藏时 pointer-events=none 让透明浮层/遮罩不拦截点击（三端均支持）。
	floatOpacity := func() string {
		if isOpen() {
			return "1"
		}
		return "0"
	}
	floatPointer := func() string {
		if isOpen() {
			return "auto"
		}
		return "none"
	}
	// 根透明包装 + trigger 包装层：onClick 绑在这一层而非 trigger 子树内部，
	// 任何命中 trigger 子节点的点击都能冒泡至此（对齐 Tooltip 的 hover 包装）。
	// 遮罩点击关闭（noScrim 模式跳过——顶部菜单条场景用全局点击收起，
	// 不挡住相邻顶级菜单的点击切换，桌面语义）。
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"anchor",Key:"gx-role",},scene.Op{Code:scene.OpDynAttr,Key:"gx-anchor-id",Slot:0,},scene.Op{Code:scene.OpAttr,Arg:"column",Key:"flex-direction",},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpEvent,Key:"onClick",Slot:1,},scene.Op{Code:scene.OpComp,Arg:"PopoverTrigger",Slot:2,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpBranch,Slot:3,},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"popover",Key:"gx-role",},scene.Op{Code:scene.OpDynAttr,Key:"gx-anchor",Slot:4,},scene.Op{Code:scene.OpDynAttr,Key:"gx-placement",Slot:5,},scene.Op{Code:scene.OpDynAttr,Key:"gx-offset",Slot:6,},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:7,},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:8,},scene.Op{Code:scene.OpDynAttr,Key:"corner-style",Slot:9,},scene.Op{Code:scene.OpDynAttr,Key:"border",Slot:10,},scene.Op{Code:scene.OpDynAttr,Key:"border-width",Slot:11,},scene.Op{Code:scene.OpDynAttr,Key:"box-shadow",Slot:12,},scene.Op{Code:scene.OpAttr,Arg:"column",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"6",Key:"padding",},scene.Op{Code:scene.OpOptAttr,Key:"width",Slot:13,},scene.Op{Code:scene.OpDynAttr,Key:"opacity",Slot:14,},scene.Op{Code:scene.OpDynAttr,Key:"pointer-events",Slot:15,},scene.Op{Code:scene.OpAttr,Arg:"opacity 160ms ease",Key:"transition",},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpComp,Arg:"PopoverContent",Slot:16,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:17,},func() any{return uid},func() any{return onTriggerClick},func() any{return PopoverTrigger(scene.Props{})},scene.BranchGetter(func() int{ if ! noScrim ( ) {return 0}
return -1},func() *scene.Instance {return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"#frag",},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"scrim",Key:"gx-role",},scene.Op{Code:scene.OpEvent,Key:"onClick",Slot:0,},scene.Op{Code:scene.OpDynAttr,Key:"opacity",Slot:1,},scene.Op{Code:scene.OpDynAttr,Key:"pointer-events",Slot:2,},scene.Op{Code:scene.OpAttr,Arg:"opacity 160ms ease",Key:"transition",},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:3,},func() any{return onScrimClick},func() any{return floatOpacity ( )},func() any{return floatPointer ( )})}),func() any{return uid},func() any{return floatPlacement ( )},func() any{return floatOffset ( )},func() any{return ThemeMaterial},func() any{return RadiusCard},func() any{return CornerStyleContinuous},func() any{return ThemeHairline},func() any{return HairlineWidth},func() any{return ShadowFloat},func() any{return width ( )},func() any{return floatOpacity ( )},func() any{return floatPointer ( )},func() any{return PopoverContent(scene.Props{})})
}
