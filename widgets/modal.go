package widgets

import Signal "github.com/robertpanvip/gox-core/runtime/signal"

// Modal / Portal —— 基于协议级浮层的模态对话框与传送门。
//
// 与 Popover（贴锚点的轻量浮层）不同：
//
//	Modal  视口居中的对话框，带遮罩、标题栏、内容区、底部操作区；常用于确认、
//	       表单、详情。可配置点遮罩关闭、显示关闭按钮、ESC 关闭。
//	Portal 更基础的"传送"原语：把子树渲染到浮层层，脱离父级 overflow 裁剪与
//	       flex 流、最后绘制在最上层；子树用普通 position:absolute + inset
//	       自主定位。Modal / Toast / 全局提示都可建立在它之上。
//
// 二者与 Popover 共用浮层协议（见 backend/skia/overlay.go）：
// gx-role=modal/portal/scrim，脱离主树最后绘制，浮层优先命中。
// 生命周期用 OpBranch 动态挂载——closed 时子树不存在，open 时整棵出现。
//
// 场景树结构（Modal）：
//
//	#frag (Modal)
//	└── #frag (OpBranch, open?1:0)
//	    ├── [1] div[gx-role=scrim, onClick=maybeClose]
//	    │       div[gx-role=modal, 居中, 材质/阴影]
//	    │       └── 标题栏 + 内容 + 底部操作
//	    └── [0] (空)
//
// 用法（非受控，内部 state）：
//
//	st := widgets.NewModalState(false)
//	widgets.Modal(Props{
//	    "state": st,
//	    "title": func() any { return "删除确认" },
//	    "content": func() any { return Text(...) },
//	    "actions": func() any { return []any{cancelBtn, okBtn} },
//	})
//	st.Open() // 业务在别处打开
//
// type 字段（呈现形态，默认 "modal"）：
//
//	"modal"  —— 视口居中的窗内遮罩对话框（scrim + 圆角/阴影面板），默认行为。
//	"window" —— 独立新窗口的内容根：无 scrim、无圆角/阴影/固定宽，面板 flexGrow
//	            铺满整扇窗口。组件仍是纯场景树、不自己开 OS 窗口，由宿主层
//	            app.OpenModalWindow 用 handle.Render 渲染成一扇新窗口，关闭时
//	            宿主 CloseWindow。纯场景树模式下 type=window 等价于"无遮罩铺满容器"。
//
// 因为 FilePicker / AppleFilePicker 都是"modal 形态"的对话框，把 type 语义放在
// Modal 协议层后，任何基于 modal 的对话框都能复用同一套 window 呈现，而不必
// 各自重画一遍。
//
// ESC 关闭：GUI 层在键盘回调里调用 Modal.HandleKey(state, key)；
// 组件不直接监听键盘，保持 host / 后端零侵入（与 Input 的 InputChar 对称）。
import (
	"strconv"
	"sync/atomic"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
)

var modalSeq atomic.Uint64

// ModalState 是 Modal 的开关状态，内部持有 bool sig 字段。
 type ModalState struct {
	 open Signal.Signal[bool]
}

 func NewModalState(initial bool) *ModalState {
	var open = Signal.New(initial)
	return &ModalState{open:open}
}

 func (s *ModalState) Open()        { s.open(true) }
 func (s *ModalState) Close()       { s.open(false) }
 func (s *ModalState) Toggle()      { s.open(!s.open()) }
 func (s *ModalState) Set(v bool)   { s.open(v) }
 func (s *ModalState) IsOpen() bool { return s.open() }
 func (s *ModalState) Getter() func() bool {
	return func() bool { return s.open() }
}

// ModalHandleKey 供 GUI 层在键盘回调里调用：ESC/Escape 关闭模态框。
// 返回是否消费了该按键（true 表示模态框当前打开且被 ESC 关闭）。
 func ModalHandleKey(s *ModalState, key string) bool {
	if s == nil || !s.IsOpen() {
		return false
	}
	switch key {
	case "Escape", "Esc", "escape", "esc":
		s.Close()
		return true
	}
	return false
}

// Modal 构造 Apple 风格的模态对话框。Props:
//
//	state          *ModalState（非受控；与 open/onOpenChange 二选一）
//	open           func() bool（受控开关）
//	onOpenChange   func(bool)（受控变更回调）
//	title          string / func() any（标题，默认空）
//	content        func() any → *Instance（内容子树）
//	actions        func() any → []any/*Instance（底部操作按钮，默认无底部区）
//	width          string（面板宽度，默认 "420"）
//	closable       bool（显示右上角关闭按钮，默认 true）
//	maskClosable   bool（点遮罩关闭，默认 false——Apple 模态通常需显式操作）
//	scrim          string（遮罩色，默认 ThemeScrim）
//	type           string（"modal" 窗内遮罩 / "window" 独立新窗口内容根，默认 "modal"）
 type ModalProps struct {
	 State *ModalState
	 Open any
	  Title Signal.Signal[string]  
	 Content func() any
	 Actions func() any
	  Width Signal.Signal[string]  
	  Scrim Signal.Signal[string]  
	 Type any
	 OnOpenChange func(bool)
	 Closable any
	 MaskClosable any
}

 func Modal(props ModalProps) *scene.Instance {
	// 唯一 id 写入根 attr：既便于外部引用，也让模板编译缓存按实例区分骨架，
	// 避免同结构模板（如 Portal）共用 slot 骨架导致的动态插槽绑定错位。
	uid := modalSeqName("modal")
	stateGet := func() *ModalState { return props.State }
	openGet := boolFrom(props.Open, false)
	title := func() string { return props.Title() }
	contentGet := func() any {
		if props.Content == nil { return nil }
		return props.Content()
	}
	actionsGet := func() any {
		if props.Actions == nil { return nil }
		return props.Actions()
	}
	width := func() string { return props.Width() }
	scrimColor := func() string { return props.Scrim() }
	typeGet := stringFrom(props.Type)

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

	w := width()
	if w == "" {
		w = "420"
	}
	scrim := scrimColor()
	if scrim == "" {
		scrim = ThemeScrim
	}
	closableGet := boolFrom(props.Closable, true)
	maskCloseGet := boolFrom(props.MaskClosable, false)
	hasTitle := title() != ""

	// 两种形态的面板样式完全一致（标题/位置/边框/圆角/阴影/内边距同一套 token），
	// 唯一区别是面板放在哪里：modal 浮在 scrim 之上居中；window 撑满整扇新窗口、
	// 无 scrim。所以圆角/边框/阴影不再按 isWindow 剥离。
	isWindow := func() bool { return typeGet() == "window" }
	panelWidth := func() string {
		if isWindow() {
			return "" // 宽度撑满窗口；modal 用固定 420
		}
		return w
	}
	panelGrow := func() string {
		if isWindow() {
			return "1"
		}
		return ""
	}
	// 面板装饰与 modal 完全一致。
	panelRadius := func() string { return RadiusModal }
	panelShadow := func() string { return ShadowModal }
	panelBorder := func() string { return ThemeHairline }
	panelBorderWidth := func() string { return HairlineWidth }
	borderOf := panelBorder
	borderWidthOf := panelBorderWidth

	// 模板结构恒定（与 props 无关）：scrim + panel + 标题栏 + 关闭按钮 +
	// 内容区 + 操作区始终存在，有无由 getter 返回空值控制显隐。JSX if 分支
	// 生成 OpBranch，语义对齐原 newBranch。
	onScrimClick := func(scene.EventContext) {
		if maskCloseGet() {
			setOpen(false)
		}
	}
	onCloseClick := func(scene.EventContext) { setOpen(false) }
	titleText := func() string {
		if hasTitle {
			return title()
		}
		return ""
	}
	closeOpacity := func() string {
		if closableGet() {
			return "1"
		}
		return "0"
	}

	// 淡入淡出：浮层从条件卸载改为常驻 + opacity/pointer-events 切换（后端
	// Animator 只对已存在节点做 transition，新挂载节点无 from 值可插值）。
	// scrim/modal 由 gx-role 识别为 overlay 脱离 flex 流，常驻不撑开容器；
	// 隐藏时 pointer-events=none 让透明遮罩/面板不拦截点击。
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
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpDynAttr,Key:"gx-modal-id",Slot:0,},scene.Op{Code:scene.OpAttr,Arg:"column",Key:"flex-direction",},scene.Op{Code:scene.OpDynAttr,Key:"flex-grow",Slot:1,},scene.Op{Code:scene.OpBranch,Slot:2,},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"modal",Key:"gx-role",},scene.Op{Code:scene.OpOptAttr,Key:"width",Slot:3,},scene.Op{Code:scene.OpOptAttr,Key:"flex-grow",Slot:4,},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:5,},scene.Op{Code:scene.OpOptAttr,Key:"border-radius",Slot:6,},scene.Op{Code:scene.OpDynAttr,Key:"corner-style",Slot:7,},scene.Op{Code:scene.OpOptAttr,Key:"border",Slot:8,},scene.Op{Code:scene.OpOptAttr,Key:"border-width",Slot:9,},scene.Op{Code:scene.OpOptAttr,Key:"box-shadow",Slot:10,},scene.Op{Code:scene.OpDynAttr,Key:"padding",Slot:11,},scene.Op{Code:scene.OpAttr,Arg:"column",Key:"flex-direction",},scene.Op{Code:scene.OpDynAttr,Key:"gap",Slot:12,},scene.Op{Code:scene.OpDynAttr,Key:"opacity",Slot:13,},scene.Op{Code:scene.OpDynAttr,Key:"pointer-events",Slot:14,},scene.Op{Code:scene.OpAttr,Arg:"opacity 180ms ease",Key:"transition",},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"row",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"space-between",Key:"justify-content",},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:15,},scene.Op{Code:scene.OpAttr,Arg:"bold",Key:"weight",},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:16,},scene.Op{Code:scene.OpDynChild,Slot:17,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpElem,Arg:"button",},scene.Op{Code:scene.OpAttr,Arg:"modal-close",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"26",Key:"width",},scene.Op{Code:scene.OpDynAttr,Key:"height",Slot:18,},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:19,},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:20,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:21,},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:22,},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"justify-content",},scene.Op{Code:scene.OpEvent,Key:"onClick",Slot:23,},scene.Op{Code:scene.OpDynAttr,Key:"opacity",Slot:24,},scene.Op{Code:scene.OpChildText,Arg:"×",},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"column",Key:"flex-direction",},scene.Op{Code:scene.OpDynChild,Slot:25,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"row",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"flex-end",Key:"justify-content",},scene.Op{Code:scene.OpDynAttr,Key:"gap",Slot:26,},scene.Op{Code:scene.OpDynChild,Slot:27,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:28,},func() any{return uid},func() any{return panelGrow ( )},scene.BranchGetter(func() int{ if ! isWindow ( ) {return 0}
return -1},func() *scene.Instance {return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"#frag",},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"scrim",Key:"gx-role",},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:0,},scene.Op{Code:scene.OpEvent,Key:"onClick",Slot:1,},scene.Op{Code:scene.OpDynAttr,Key:"opacity",Slot:2,},scene.Op{Code:scene.OpDynAttr,Key:"pointer-events",Slot:3,},scene.Op{Code:scene.OpAttr,Arg:"opacity 180ms ease",Key:"transition",},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:4,},func() any{return scrim},func() any{return onScrimClick},func() any{return floatOpacity ( )},func() any{return floatPointer ( )})}),func() any{return panelWidth ( )},func() any{return panelGrow ( )},func() any{return ThemeMaterial},func() any{return panelRadius ( )},func() any{return CornerStyleContinuous},func() any{return borderOf ( )},func() any{return borderWidthOf ( )},func() any{return panelShadow ( )},func() any{return Space6},func() any{return Space4},func() any{return floatOpacity ( )},func() any{return floatPointer ( )},func() any{return FontTitle2},func() any{return ThemeText},func() any{return titleText ( )},func() any{return ControlHeightSmall},func() any{return RadiusPill},func() any{return ThemeFill},func() any{return ThemeMuted},func() any{return FontBody},func() any{return onCloseClick},func() any{return closeOpacity ( )},func() any{return contentGet ( )},func() any{return Space2},func() any{return actionsGet ( )})
}

// Portal 构造一个"传送门"：子树被提升到浮层层，脱离父级 overflow 裁剪与 flex 流，
// 最后绘制在最上层。子树自身用 position:absolute + inset 定位（相对画布）。
// Props:
//
//	open     func() bool（可选；缺省视为常开）
//	children func() any → *Instance/[]any（要传送的子树）
//
// 注意：Portal 根节点本身透明（无 bg），尺寸由子树撑开；调用方如需铺满，
// 给子树节点设置 position:absolute + top/right/bottom/left=0。
 type PortalProps struct {
	 Open any
	 Children func() any
}

 func Portal(props PortalProps) *scene.Instance {
	uid := modalSeqName("portal")
	openGet := boolFrom(props.Open, false)
	children := func() any {
		if props.Children == nil { return nil }
		return props.Children()
	}
	hasOpen := props.Open != nil
	isOpen := func() bool {
		if !hasOpen {
			return true // 无 open 属性视为常开
		}
		return openGet()
	}

	// 淡入淡出：portal 从条件卸载改为常驻 + opacity/pointer-events 切换。
	// gx-role=portal 脱离 flex 流、子树用 absolute 自主定位，常驻不影响布局；
	// 隐藏时 pointer-events=none 让透明传送门不拦截点击。
	portalOpacity := func() string {
		if isOpen() {
			return "1"
		}
		return "0"
	}
	portalPointer := func() string {
		if isOpen() {
			return "auto"
		}
		return "none"
	}
	// portal 子树铺满画布作为定位上下文：子树用 absolute + inset 相对它定位。
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpDynAttr,Key:"gx-portal-id",Slot:0,},scene.Op{Code:scene.OpAttr,Arg:"column",Key:"flex-direction",},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"portal",Key:"gx-role",},scene.Op{Code:scene.OpAttr,Arg:"absolute",Key:"position",},scene.Op{Code:scene.OpAttr,Arg:"0",Key:"top",},scene.Op{Code:scene.OpAttr,Arg:"0",Key:"left",},scene.Op{Code:scene.OpAttr,Arg:"0",Key:"right",},scene.Op{Code:scene.OpAttr,Arg:"0",Key:"bottom",},scene.Op{Code:scene.OpDynAttr,Key:"opacity",Slot:1,},scene.Op{Code:scene.OpDynAttr,Key:"pointer-events",Slot:2,},scene.Op{Code:scene.OpAttr,Arg:"opacity 160ms ease",Key:"transition",},scene.Op{Code:scene.OpDynChild,Slot:3,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:4,},func() any{return uid},func() any{return portalOpacity ( )},func() any{return portalPointer ( )},func() any{return children ( )})
}

// modalSeqName 生成一个稳定 id（预留给需要锚点引用的扩展）。
func modalSeqName(prefix string) string {
	return prefix + "-" + strconv.FormatUint(modalSeq.Add(1), 10)
}
