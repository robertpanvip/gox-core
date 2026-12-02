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
// ESC 关闭：GUI 层在键盘回调里调用 Modal.HandleKey(state, key)；
// 组件不直接监听键盘，保持 host / 后端零侵入（与 Input 的 InputChar 对称）。
import (
	"strconv"
	"sync/atomic"

	gxscene "github.com/robertpanvip/gox-core/runtime/scene"
)

var modalSeq atomic.Uint64

// ModalState 是 Modal 的开关状态，内部持有 bool sig 字段。
type ModalState struct {
	open Signal.Signal[bool]
}

func NewModalState(initial bool) *ModalState {
	var open = Signal.New(initial)
	return &ModalState{open: open}
}

func (s *ModalState) Open()        { s.open( true )}
func (s *ModalState) Close()       { s.open( false )}
func (s *ModalState) Toggle()      { s.open( !s.open() )}
func (s *ModalState) Set(v bool)   { s.open( v )}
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
func Modal(props gxscene.Props) *gxscene.Instance {
	// 唯一 id 写入根 attr：既便于外部引用，也让模板编译缓存按实例区分骨架，
	// 避免同结构模板（如 Portal）共用 slot 骨架导致的动态插槽绑定错位。
	uid := modalSeqName("modal")
	stateGet := gxscene.Get[*ModalState](props, "state")
	openGet := boolGet(props, "open", false)
	title := gxscene.Get[string](props, "title")
	contentGet := gxscene.Get[any](props, "content")
	actionsGet := gxscene.Get[any](props, "actions")
	width := gxscene.Get[string](props, "width")
	scrimColor := gxscene.Get[string](props, "scrim")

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

	w := width()
	if w == "" {
		w = "420"
	}
	scrim := scrimColor()
	if scrim == "" {
		scrim = ThemeScrim
	}
	closableGet := boolGet(props, "closable", true)
	maskCloseGet := boolGet(props, "maskClosable", false)
	hasTitle := title() != ""

	// 模板结构恒定（与 props 无关）：scrim + panel + 标题栏 + 关闭按钮 +
	// 内容区 + 操作区始终存在，有无由 getter 返回空值控制显隐。JSX if 分支
	// 生成 OpBranch，语义对齐原 newBranch。
	onScrimClick := func(gxscene.EventContext) {
		if maskCloseGet() {
			setOpen(false)
		}
	}
	onCloseClick := func(gxscene.EventContext) { setOpen(false) }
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

	return gxscene.Render(gxscene.Template{Ops:[]gxscene.Op{gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"gx-modal-id",Slot:0,},gxscene.Op{Code:gxscene.OpAttr,Arg:"column",Key:"flex-direction",},gxscene.Op{Code:gxscene.OpBranch,Slot:1,},gxscene.Op{Code:gxscene.OpClose,},},N:2,}, func() any{ return uid }, gxscene.BranchGetter(func() int{if isOpen() { return 0 }
return -1 }, func() *gxscene.Instance { return gxscene.Render(gxscene.Template{Ops:[]gxscene.Op{gxscene.Op{Code:gxscene.OpElem,Arg:"#frag",},gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"scrim",Key:"gx-role",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"bg",Slot:0,},gxscene.Op{Code:gxscene.OpEvent,Key:"onClick",Slot:1,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"modal",Key:"gx-role",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"width",Slot:2,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"bg",Slot:3,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border-radius",Slot:4,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border",Slot:5,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border-width",Slot:6,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"box-shadow",Slot:7,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"padding",Slot:8,},gxscene.Op{Code:gxscene.OpAttr,Arg:"column",Key:"flex-direction",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"gap",Slot:9,},gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"row",Key:"flex-direction",},gxscene.Op{Code:gxscene.OpAttr,Arg:"center",Key:"align-items",},gxscene.Op{Code:gxscene.OpAttr,Arg:"space-between",Key:"justify-content",},gxscene.Op{Code:gxscene.OpElem,Arg:"span",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"font-size",Slot:10,},gxscene.Op{Code:gxscene.OpAttr,Arg:"bold",Key:"weight",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"color",Slot:11,},gxscene.Op{Code:gxscene.OpDynChild,Slot:12,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpElem,Arg:"button",},gxscene.Op{Code:gxscene.OpAttr,Arg:"modal-close",Key:"gx-role",},gxscene.Op{Code:gxscene.OpAttr,Arg:"26",Key:"width",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"height",Slot:13,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border-radius",Slot:14,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"bg",Slot:15,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"color",Slot:16,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"font-size",Slot:17,},gxscene.Op{Code:gxscene.OpAttr,Arg:"center",Key:"align-items",},gxscene.Op{Code:gxscene.OpAttr,Arg:"center",Key:"justify-content",},gxscene.Op{Code:gxscene.OpEvent,Key:"onClick",Slot:18,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"opacity",Slot:19,},gxscene.Op{Code:gxscene.OpChildText,Arg:"×",},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"column",Key:"flex-direction",},gxscene.Op{Code:gxscene.OpDynChild,Slot:20,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"row",Key:"flex-direction",},gxscene.Op{Code:gxscene.OpAttr,Arg:"flex-end",Key:"justify-content",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"gap",Slot:21,},gxscene.Op{Code:gxscene.OpDynChild,Slot:22,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpClose,},},N:23,}, func() any{ return scrim }, func() any{ return onScrimClick }, func() any{ return w }, func() any{ return ThemeMaterial }, func() any{ return RadiusModal }, func() any{ return ThemeHairline }, func() any{ return HairlineWidth }, func() any{ return ShadowModal }, func() any{ return Space6 }, func() any{ return Space4 }, func() any{ return FontTitle2 }, func() any{ return ThemeText }, func() any{ return titleText() }, func() any{ return ControlHeightSmall }, func() any{ return RadiusPill }, func() any{ return ThemeFill }, func() any{ return ThemeMuted }, func() any{ return FontBody }, func() any{ return onCloseClick }, func() any{ return closeOpacity() }, func() any{ return contentGet() }, func() any{ return Space2 }, func() any{ return actionsGet() }) }))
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
func Portal(props gxscene.Props) *gxscene.Instance {
	uid := modalSeqName("portal")
	openGet := boolGet(props, "open", false)
	children := gxscene.Child(props)
	_, hasOpen := props["open"]
	isOpen := func() bool {
		if !hasOpen {
			return true // 无 open 属性视为常开
		}
		return openGet()
	}

	// portal 子树铺满画布作为定位上下文：子树用 absolute + inset 相对它定位。
	return gxscene.Render(gxscene.Template{Ops:[]gxscene.Op{gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"gx-portal-id",Slot:0,},gxscene.Op{Code:gxscene.OpAttr,Arg:"column",Key:"flex-direction",},gxscene.Op{Code:gxscene.OpBranch,Slot:1,},gxscene.Op{Code:gxscene.OpClose,},},N:2,}, func() any{ return uid }, gxscene.BranchGetter(func() int{if isOpen() { return 0 }
return -1 }, func() *gxscene.Instance { return gxscene.Render(gxscene.Template{Ops:[]gxscene.Op{gxscene.Op{Code:gxscene.OpElem,Arg:"#frag",},gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"portal",Key:"gx-role",},gxscene.Op{Code:gxscene.OpAttr,Arg:"absolute",Key:"position",},gxscene.Op{Code:gxscene.OpAttr,Arg:"0",Key:"top",},gxscene.Op{Code:gxscene.OpAttr,Arg:"0",Key:"left",},gxscene.Op{Code:gxscene.OpAttr,Arg:"0",Key:"right",},gxscene.Op{Code:gxscene.OpAttr,Arg:"0",Key:"bottom",},gxscene.Op{Code:gxscene.OpDynChild,Slot:0,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpClose,},},N:1,}, func() any{ return children() }) }))
}

// modalSeqName 生成一个稳定 id（预留给需要锚点引用的扩展）。
func modalSeqName(prefix string) string {
	return prefix + "-" + strconv.FormatUint(modalSeq.Add(1), 10)
}
