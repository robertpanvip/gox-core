// Package widgets 是 skia 后端预制的 GX 控件库。
//
// 它是一组「组件函数」——签名为 func(scene.Props) *scene.Instance，与 GX
// 编译器对大写组件名的调用约定完全一致。因此 GX 侧只需：
//
//	import widgets "github.com/robertpanvip/gox-core/widgets"
//	<widgets.button label="Go" variant="primary" onClick={...}/>
//
// 全部外观（配色、圆角、描边、间距、字号）都预制在这里，业务 JSX 只描述语义。
// 包名小写在 GX 侧书写，编译器按 Go 来源约定还原为大写导出名（button → Button）。
//
// 本包只依赖 host 的 scene / signal，不依赖 skia 绘制代码——它产出的是「带样式
// 属性的场景树」，任何理解这些 additive 属性的后端都能绘制。因此核心 runtime 零改动。
//
// Input 的焦点与键盘输入也封装在本包：
//   - 每个 Input 用业务传入的 id（Props["gx-input-id"]）作稳定焦点标识——组件嵌在
//     动态 children 插槽里会被反复重建，随机 token 会失效，id 跨重建不变；未提供 id
//     时按组件序号兜底生成。
//   - Focus(node) 写入全局焦点 id（signal），边框/光标 getter 读它 → 自动重绘；
//   - 全局 blink signal 由后台 goroutine 定期翻转，光标 getter 读它 → 光标闪烁；
//   - InputChar/InputBackspace 读焦点节点当前 value、算新文本，派发其 onInput handler。
//   - InputPreedit/ClearPreedit 管理输入法「组字态」（preedit/composition）：拼音等
//     未上屏的临时串只在显示层可见，不进入 value/onInput，真正文字由 IME commit 经
//     InputChar 落库。这样组字每敲一键都不会污染业务数据。
//
// GUI 层（如 GLFW 适配）只需在命中/键盘回调里调这几个函数，无需理解控件内部结构。
package widgets

import Signal "github.com/robertpanvip/gox-core/runtime/signal"

import (
	"fmt"
	"strconv"
	"sync/atomic"
	"time"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
)

// ---- 预制主题（Apple HIG，默认深色，SetTheme 可整体切换）----
// 集中在这里，业务无需（也不应）在 JSX 里散写颜色。tone 名 → 强调色。
// Theme* 保留原名称以兼容现有业务与测试；它们现在由 SetTheme 同步为当前
// 明暗主题的令牌值，因此旧组件在浅色主题下也不会残留深色控件。
// 更完整的 Apple 配色/圆角/阴影/材质标度见 apple_theme.go。
var (
	ThemeBg       = AppleWindowBg   // 页面底色
	ThemeGrouped  = AppleGroupedBg  // 分组底
	ThemePanel    = AppleElevated   // 卡片底
	ThemeFill     = AppleFill       // 控件填充 / 次级底
	ThemeSkeleton = AppleFill2      // 骨架屏占位块
	ThemeBorder   = AppleSeparator  // 常规描边
	ThemeBorder2  = AppleSeparator2 // 更亮描边 / 分隔线
	ThemeHairline = AppleHairline   // 高光细描边（浮层）
	ThemeMaterial = AppleMaterialThick // 半透明材质（浮层）
	ThemeScrim    = AppleScrim      // 遮罩
	ThemeText     = AppleLabel      // 主文字
	ThemeMuted    = AppleLabel2     // 次要文字/占位符
	ThemeFaint    = AppleLabel3     // 三级文字
	ThemeOnAccent = "#ffffff"       // 强调色背景上的文字
	ThemeAccent   = AppleBlue       // 主强调（系统蓝）
	ThemeInputBg  = AppleInputBg    // 输入框底（光标靠同色隐藏）
	CursorColor   = AppleBlue
)

var tones = map[string]string{
	"primary": AppleBlue,
	"cyan":    AppleTeal,
	"purple":  ApplePurple,
	"orange":  AppleOrange,
	"green":   AppleGreen,
	"yellow":  AppleYellow,
	"pink":    ApplePink,
	"indigo":  AppleIndigo,
	"danger":  AppleRed,
	"info":    AppleBlue,
}

func toneColor(tone string) string {
	if c, ok := appleTones[tone]; ok {
		return c
	}
	if c, ok := tones[tone]; ok {
		return c
	}
	// 语义令牌（onaccent/text/muted/…）走当前主题全局，避免"onaccent 兜底成
	// accent 蓝"导致强调色背景上的元素隐形（与 semanticToneColor 同源语义）。
	if c := semanticToneColor(tone); c != "" {
		return c
	}
	return ThemeAccent
}

// ---------- 焦点与光标状态（全局，signal 驱动重绘）----------

var (
	inputSeq atomic.Uint64 // token 生成器
)

var focusToken = Signal.New(""   )// 当前聚焦输入框的 token；空串表示无焦点
var blinkOn = Signal.New(true )// 光标是否可见
var preeditText = Signal.New(""   )// 当前组字态文本（IME preedit，未上屏）；空串表示无组字

// toggleBlink 经 UI Runtime 投递翻转光标状态。
//
// 它是 blinkOn 唯一的写入点。后台 ticker 只负责定时调用它，绝不直接读写
// 响应式 signal——读写会重建依赖图（clearDeps/track 改 map），与 UI 线程
// 并发写会触发 fatal error: concurrent map writes。UI 未就绪/已关闭时
// Signal.safe 安全跳过，不静默在后台线程执行。
func toggleBlink() {
	Signal.Safe(func() { blinkOn(!blinkOn() )})
}

func init() {
	// 光标闪烁：每 530ms 翻转一次。写 signal 会触发订阅了光标 getter 的 app
	// 聚合 effect 重跑 → Update → Draw。窗口关闭后 effect 被 Dispose，写 signal
	// 不再触发任何重绘。
	go func() {
		t := time.NewTicker(530 * time.Millisecond)
		defer t.Stop()
		for range t.C {
			toggleBlink()
		}
	}()
}

// defaultOnInput 让 Input 在没有 onInput 回调时也能安全派发（丢弃输入）。
func defaultOnInput(_ scene.EventContext) {}

// ---------- Button ----------

// Button 预制按钮。props:
//
//	label   按钮文字
//	variant primary / secondary / ghost / danger（默认 secondary）
//	width   像素宽度（默认按内容）
//	height  像素高度（默认按内容，padding 撑开）
//	onClick Handler 事件
type ButtonProps struct {
	Label Signal.Signal[string]
	Variant Signal.Signal[string]
	Width Signal.Signal[string]
	Height Signal.Signal[string]
	Icon Signal.Signal[string]
	OnClick scene.Handler
}

func Button(props ButtonProps) *scene.Instance {
	// 全部走主题 getter：主题切换时按钮自动重绘（浅色模式不再残留深色底）。
	accentOf := tkTone("primary")
	dangerOf := tkTone("danger")
	panelOf := tkPanel()
	bgOf := tkBg()
	textOf := tkText()
	onAccentOf := tkOnAccent()
	borderOf := tkBorder()

	bgGetter := func() any {
		switch props.Variant() {
		case "primary":
			return accentOf()
		case "danger":
			return dangerOf()
		case "ghost":
			return panelOf()
		default:
			return panelOf()
		}
	}
	colorGetter := func() any {
		switch props.Variant() {
		case "primary", "danger":
			return onAccentOf() // 实色底配白字
		default:
			return textOf()
		}
	}
	borderGetter := func() any {
		switch props.Variant() {
		case "primary":
			return accentOf()
		case "danger":
			return dangerOf()
		case "ghost":
			return bgOf() // 与底同色 → 视觉无描边
		default:
			return borderOf()
		}
	}

	// 实色按钮（primary/danger）图标用白，其它用正文色。
	ButtonIcon := func(scene.Props) *scene.Instance {
		tone := "text"
		if v := props.Variant(); v == "primary" || v == "danger" {
			tone = "onaccent"
		}
		return iconNode(props.Icon(), 15, tone)
	}
	hasIcon := props.Icon() != ""
	// height：默认 ControlHeight；显式 height 覆盖（对齐原「先写默认、再条件 append」）。
	heightVal := func() string {
		if h := props.Height(); h != "" {
			return h
		}
		return ControlHeight
	}

	// macOS 控件高 28pt：固定 height + 对称 padding，紧凑对齐 HIG。
	// width 空则不写（对齐原 if append）；icon + label 横向并排：
	// 显式 row，否则默认 column 会把图标与文字竖排。
	// hover/active：后端伪状态子表覆盖 bg+border；值由当前底色动态派生，主题切换
	// 后自动重算。插槽 11/12 对应 &:hover / &:active（见下方 getter 末两项）。
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"button",},scene.Op{Code:scene.OpAttr,Arg:"7",Key:"padding",},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:0,},scene.Op{Code:scene.OpAttr,Arg:"continuous",Key:"corner-style",},scene.Op{Code:scene.OpDynAttr,Key:"border-width",Slot:1,},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:2,},scene.Op{Code:scene.OpAttr,Arg:"bold",Key:"weight",},scene.Op{Code:scene.OpAttr,Arg:"row",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"5",Key:"gap",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"justify-content",},scene.Op{Code:scene.OpDynAttr,Key:"height",Slot:3,},scene.Op{Code:scene.OpAttr,Arg:"pointer",Key:"cursor",},scene.Op{Code:scene.OpOptAttr,Key:"width",Slot:4,},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:5,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:6,},scene.Op{Code:scene.OpDynAttr,Key:"border",Slot:7,},scene.Op{Code:scene.OpAttr,Arg:"bg 160ms ease, border 160ms ease",Key:"transition",},scene.Op{Code:scene.OpDynAttr,Key:"&:hover",Slot:11,},scene.Op{Code:scene.OpDynAttr,Key:"&:active",Slot:12,},scene.Op{Code:scene.OpEvent,Key:"onClick",Slot:8,},scene.Op{Code:scene.OpBranch,Slot:9,},scene.Op{Code:scene.OpDynChild,Slot:10,},scene.Op{Code:scene.OpClose,},},N:13,}, func() any{ return RadiusSmall }, func() any{ return HairlineWidth }, func() any{ return FontBody }, func() any{ return heightVal() }, func() any{ return props.Width() }, func() any{ return bgGetter() }, func() any{ return colorGetter() }, func() any{ return borderGetter() }, func() any{ return props.OnClick }, scene.BranchGetter(func() int{if hasIcon { return 0 }
return -1 }, func() *scene.Instance { return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"#frag",},scene.Op{Code:scene.OpComp,Arg:"ButtonIcon",Slot:0,},scene.Op{Code:scene.OpClose,},},N:1,}, func() any{ return ButtonIcon(scene.Props{}) }) }), func() any{ return props.Label() }, func() any{ return pseudoBgStyle(bgGetter(), false) }, func() any{ return pseudoBgStyle(bgGetter(), true) })
}

// ---------- Input ----------

// Input 预制单行输入框。props:
//
//	value       当前文本（string getter，通常传 signal）
//	placeholder 占位符（默认空）
//	onInput     输入回调 Handler；用 BindInput 包装 func(string)
//	width       像素宽度（默认 240）
//	tone        聚焦强调色（默认 primary）
//
// 根节点标记 Props["gx-input-id"]，供 GUI 层做焦点管理与键盘派发。
//
// id 是业务传入的稳定标识（HTML input 也有 id 概念）：Input 嵌在动态 children 插槽
// 里会被反复重建，随机 token 每重建一次就变、焦点会丢；id 跨重建不变。未传 id 时
// 才按组件序号兜底生成（这种情形下的焦点稳定性由调用方负责）。
type InputProps struct {
	Id Signal.Signal[string]
	Value Signal.Signal[string]
	Placeholder Signal.Signal[string]
	Width Signal.Signal[string] 
	Tone Signal.Signal[string]
	Icon Signal.Signal[string]
	OnInput scene.Handler
}

func Input(props InputProps) *scene.Instance {
	focusID := props.Id()
	if focusID == "" {
		focusID = "input-" + strconv.FormatUint(inputSeq.Add(1), 10)
	}
	w := props.Width()
	if w == "" {
		w = "240"
	}
	// 全部主题 getter：跟随明暗切换。
	accentOf := tkTone(props.Tone())
	inputBgOf := tkInput()
	borderOf := tkBorder()
	textOf := tkText()
	mutedOf := tkMuted()

	hasIcon := props.Icon() != ""

	focused := func() bool { return focusToken() == focusID }
	text := func() string {
		v := props.Value()
		if v != "" {
			return v
		}
		// 组字中（当前输入框聚焦且 preedit 非空）隐藏占位符，交给组字 span。
		if focused() && preeditText() != "" {
			return ""
		}
		return props.Placeholder()
	}
	// preedit 仅对当前聚焦输入框可见；组字时即使 value 为空也让占位符让位，
	// 避免 "占位符 + 组字串" 重叠。
	preedit := func() string {
		if !focused() {
			return ""
		}
		return preeditText()
	}
	// 各动态属性 getter（对齐原插槽语义）。
	border := func() string {
		if focused() {
			return accentOf()
		}
		return borderOf()
	}
	textColor := func() string {
		if props.Value() != "" {
			return textOf()
		}
		return mutedOf()
	}
	cursorBg := func() string {
		if focused() && blinkOn() {
			return accentOf()
		}
		return inputBgOf()
	}
	onInputHandler := props.OnInput
	if onInputHandler == nil {
		onInputHandler = scene.Handler(defaultOnInput)
	}
	// 可选前置矢量图标（如 search），随主题用 muted 色（OpComp 插槽）。
	InputIcon := func(scene.Props) *scene.Instance { return iconNode(props.Icon(), 15, "muted") }

	// 光标位置语义：空值且无组字时光标停在起始位置（占位符左侧），与原生输入框一致；
	// 有真实值或组字中时光标跟在文本/组字串末尾。
	// 前置/末尾各放一个光标 span，用动态 width getter 控制显隐（0=隐藏、2=显示）。
	// 动态属性 getter 每次 Update 都重算，不依赖 Branch 的独立 effect，场景树测试亦可见。
	caretAtStart := func() bool {
		return props.Value() == "" && !(focused() && preeditText() != "")
	}
	caretWidthStart := func() string {
		if caretAtStart() {
			return "2"
		}
		return "0"
	}
	caretWidthEnd := func() string {
		if caretAtStart() {
			return "0"
		}
		return "2"
	}

	// macOS 输入框高 28pt：固定 height + padding，13px 文字自然居中。
	// value 写回根 Props，供 GUI 层计算插入/退格后的新文本。
	// 组字态 span：IME 未上屏的临时串带下划线、强调色，紧跟已提交文本；
	// 空串时不可见，只读 preeditText，不参与 value/onInput。
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"input",},scene.Op{Code:scene.OpDynAttr,Key:"gx-input-id",Slot:0,},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:1,},scene.Op{Code:scene.OpAttr,Arg:"continuous",Key:"corner-style",},scene.Op{Code:scene.OpDynAttr,Key:"border-width",Slot:2,},scene.Op{Code:scene.OpAttr,Arg:"6",Key:"padding",},scene.Op{Code:scene.OpDynAttr,Key:"height",Slot:3,},scene.Op{Code:scene.OpAttr,Arg:"row",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpDynAttr,Key:"width",Slot:4,},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:5,},scene.Op{Code:scene.OpDynAttr,Key:"border",Slot:6,},scene.Op{Code:scene.OpDynAttr,Key:"value",Slot:7,},scene.Op{Code:scene.OpEvent,Key:"onInput",Slot:8,},scene.Op{Code:scene.OpBranch,Slot:9,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpAttr,Arg:"caret-start",Key:"gx-role",},scene.Op{Code:scene.OpDynAttr,Key:"width",Slot:10,},scene.Op{Code:scene.OpAttr,Arg:"13",Key:"height",},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:11,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:12,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:13,},scene.Op{Code:scene.OpDynChild,Slot:14,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:15,},scene.Op{Code:scene.OpAttr,Arg:"underline",Key:"text-decoration-line",},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:16,},scene.Op{Code:scene.OpDynChild,Slot:17,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpAttr,Arg:"caret-end",Key:"gx-role",},scene.Op{Code:scene.OpDynAttr,Key:"width",Slot:18,},scene.Op{Code:scene.OpAttr,Arg:"13",Key:"height",},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:19,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:20,},func() any{ return focusID }, func() any{ return RadiusSmall }, func() any{ return HairlineWidth }, func() any{ return ControlHeight }, func() any{ return w }, func() any{ return inputBgOf() }, func() any{ return border() }, func() any{ return props.Value() }, func() any{ return onInputHandler }, scene.BranchGetter(func() int{if hasIcon { return 0 }
return -1 }, func() *scene.Instance { return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"#frag",},scene.Op{Code:scene.OpComp,Arg:"InputIcon",Slot:0,},scene.Op{Code:scene.OpClose,},},N:1,}, func() any{ return InputIcon(scene.Props{}) }) }), func() any{ return caretWidthStart() }, func() any{ return cursorBg() }, func() any{ return FontBody }, func() any{ return textColor() }, func() any{ return text() }, func() any{ return FontBody }, func() any{ return textColor() }, func() any{ return preedit() }, func() any{ return caretWidthEnd() }, func() any{ return cursorBg() })

}

// BindInput 把 func(string) 包装成 Input 的 onInput Handler。
// 新文本从 EventContext.Synthetic.Data["text"] 取出后回调 fn——业务侧写：
//
//	<widgets.input value={text} onInput={widgets.bindInput(func(s string) { text = s })}/>
func BindInput(fn func(string)) scene.Handler {
	return scene.Handler(func(ctx scene.EventContext) {
		s := ""
		if ctx.Synthetic != nil {
			if v, ok := ctx.Synthetic.Data["text"]; ok {
				s, _ = v.(string)
			}
		}
		fn(s)
	})
}

// IsInput 报告节点是否是预制输入框（带焦点 id 标记）。
func IsInput(n *scene.Node) bool {
	if n == nil || n.Props == nil {
		return false
	}
	_, ok := n.Props["gx-input-id"]
	return ok
}

// Focus 把节点设为当前焦点输入框；非输入框则清空焦点。
// 写焦点 id 会触发订阅了边框/光标 getter 的 effect 重绘。
func Focus(n *scene.Node) {
	if !IsInput(n) {
		focusToken("")
		preeditText("" )// 失焦即结束组字，避免残留串被下一个输入框读到
		return
	}
	id := fmt.Sprint(n.Props["gx-input-id"])
	// 切换到不同输入框时清掉旧组字串；同一输入框重设焦点则保留（IME 组字中重绘不丢串）。
	if id != focusToken() {
		preeditText("")
	}
	focusToken(id)
}

// Blur 清空焦点并结束组字。
func Blur() { focusToken(""); preeditText("" )}

// Focused 返回当前是否有聚焦输入框。
func Focused() bool { return focusToken() != "" }

// FocusedInputIn 从当前帧场景树里找回焦点输入框节点。
// 用稳定的 gx-input-id 而非裸指针定位，嵌在动态插槽里的组件被重建后仍能命中；
// GUI 层每次按键时调用它。
func FocusedInputIn(root *scene.Node) *scene.Node {
	id := focusToken()
	if id == "" {
		return nil
	}
	var found *scene.Node
	var walk func(*scene.Node)
	walk = func(n *scene.Node) {
		if found != nil || n == nil {
			return
		}
		if n.Props != nil {
			if v, ok := n.Props["gx-input-id"]; ok && fmt.Sprint(v) == id {
				found = n
				return
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(root)
	return found
}

// inputValue 读输入框节点当前显示的值（由动态属性插槽写入 Props）。
func inputValue(n *scene.Node) string {
	if n == nil || n.Props == nil {
		return ""
	}
	v, _ := n.Props["value"].(string)
	return v
}

// dispatchText 计算新文本并派发节点上的 onInput handler。
func dispatchText(n *scene.Node, next string) bool {
	if n == nil {
		return false
	}
	h := n.Handler("onInput")
	if h == nil {
		return false
	}
	fn, ok := h.(scene.Handler)
	if !ok {
		return false
	}
	fn(scene.EventContext{
		Synthetic: &scene.SyntheticEvent{
			Type:       scene.EvInput,
			NativeName: "onInput",
			Target:     n,
			Data:       map[string]any{"text": next},
		},
	})
	return true
}

// InputPreedit 更新当前焦点输入框的「组字态」（IME preedit/composition）文本。
// 拼音等输入法在未上屏前每敲一键都会回调一次，此时文字只是候选预览：它只写入显示层
// preedit signal，不碰 value/onInput——业务 signal 不会被未上屏的拼音污染。
// 真正上屏时由 IME commit 调用 ClearPreedit 清掉预览，再经 InputChar 逐个 rune 落库。
// text 为空串等价于 ClearPreedit（输入法取消组字 / unmark）。
// 返回是否命中了焦点输入框（无焦点或 n 非输入框时不生效）。
func InputPreedit(n *scene.Node, text string) bool {
	if !IsInput(n) || !Focused() {
		return false
	}
	preeditText(text)
	return true
}

// ClearPreedit 清空组字态。IME 上屏、取消组字或失焦时调用。
func ClearPreedit() { preeditText("" )}

// InputChar 把一个可打印字符追加到焦点输入框，返回是否处理。
func InputChar(n *scene.Node, ch rune) bool {
	if !IsInput(n) {
		return false
	}
	return dispatchText(n, inputValue(n)+string(ch))
}

// InputBackspace 删除焦点输入框末尾一个字符（按 rune），返回是否处理。
func InputBackspace(n *scene.Node) bool {
	if !IsInput(n) {
		return false
	}
	rs := []rune(inputValue(n))
	if len(rs) == 0 {
		return false
	}
	return dispatchText(n, string(rs[:len(rs)-1]))
}

// ---------- Card / Badge / Progress / Divider ----------

// Card 预制圆角卡片容器。props: title, width, padding, tone（左侧强调条颜色），children。
// Card 已迁移到 card.gx（GX 语言编写），编译产物为 card.go。

// Badge 预制小徽章。props: label, tone, dot（是否前置圆点）。
type BadgeProps struct {
	Label Signal.Signal[string]
	Tone Signal.Signal[string]
	Dot Signal.Signal[bool]
}

func Badge(props BadgeProps) *scene.Instance {
	toneOf := tkTone(props.Tone())
	panelOf := tkPanel()

	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:0,},scene.Op{Code:scene.OpAttr,Arg:"5",Key:"padding",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:1,},scene.Op{Code:scene.OpAttr,Arg:"bold",Key:"weight",},scene.Op{Code:scene.OpAttr,Arg:"row",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"center",Key:"align-items",},scene.Op{Code:scene.OpAttr,Arg:"5",Key:"gap",},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:2,},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:3,},scene.Op{Code:scene.OpBranch,Slot:4,},scene.Op{Code:scene.OpDynChild,Slot:5,},scene.Op{Code:scene.OpClose,},},N:6,}, func() any{ return RadiusPill }, func() any{ return FontFootnote }, func() any{ return panelOf() }, func() any{ return toneOf() }, scene.BranchGetter(func() int{if props.Dot() { return 0 }
return -1 }, func() *scene.Instance { return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"#frag",},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpAttr,Arg:"7",Key:"width",},scene.Op{Code:scene.OpAttr,Arg:"7",Key:"height",},scene.Op{Code:scene.OpAttr,Arg:"4",Key:"border-radius",},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:0,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:1,}, func() any{ return toneOf() }) }), func() any{ return props.Label() })
}

// Progress 预制进度条。props: value(0-100), width, tone, label。
type ProgressProps struct {
	Value Signal.Signal[int]
	Width Signal.Signal[string] 
	Tone Signal.Signal[string]
	Label Signal.Signal[string]
}

func Progress(props ProgressProps) *scene.Instance {
	w := props.Width()
	if w == "" {
		w = "300"
	}
	trackW, _ := strconv.Atoi(w)
	accentOf := tkTone(props.Tone())
	mutedOf := tkMuted()
	trackOf := tkInput()

	fillWidth := func() string {
		v := props.Value()
		if v < 0 {
			v = 0
		}
		if v > 100 {
			v = 100
		}
		return strconv.Itoa(trackW * v / 100)
	}
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"column",Key:"flex-direction",},scene.Op{Code:scene.OpAttr,Arg:"6",Key:"gap",},scene.Op{Code:scene.OpDynAttr,Key:"width",Slot:0,},scene.Op{Code:scene.OpElem,Arg:"span",},scene.Op{Code:scene.OpDynAttr,Key:"font-size",Slot:1,},scene.Op{Code:scene.OpAttr,Arg:"bold",Key:"weight",},scene.Op{Code:scene.OpDynAttr,Key:"color",Slot:2,},scene.Op{Code:scene.OpDynChild,Slot:3,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:4,},scene.Op{Code:scene.OpAttr,Arg:"6",Key:"height",},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:5,},scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"6",Key:"height",},scene.Op{Code:scene.OpDynAttr,Key:"border-radius",Slot:6,},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:7,},scene.Op{Code:scene.OpDynAttr,Key:"width",Slot:8,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},scene.Op{Code:scene.OpClose,},},N:9,}, func() any{ return w }, func() any{ return FontCallout }, func() any{ return mutedOf() }, func() any{ return props.Label() }, func() any{ return RadiusPill }, func() any{ return trackOf() }, func() any{ return RadiusPill }, func() any{ return accentOf() }, func() any{ return fillWidth() })
}

// Divider 预制分隔线。props: width（默认 100% 由父撑开）。
type DividerProps struct {
	Width Signal.Signal[string]
}

func Divider(props DividerProps) *scene.Instance {
	borderOf := tkBorder()
	return scene.Render(scene.Template{Ops:[]scene.Op{scene.Op{Code:scene.OpElem,Arg:"div",},scene.Op{Code:scene.OpAttr,Arg:"1",Key:"height",},scene.Op{Code:scene.OpDynAttr,Key:"bg",Slot:0,},scene.Op{Code:scene.OpOptAttr,Key:"width",Slot:1,},scene.Op{Code:scene.OpClose,},},N:2,}, func() any{ return borderOf() }, func() any{ return props.Width() })
}

// Row 预制横向 flex 容器。props: gap, align, justify, children。
func Row(props scene.Props) *scene.Instance {
	return flexBox(props, "row")
}

// Col 预制纵向 flex 容器。props: gap, align, justify, children。
func Col(props scene.Props) *scene.Instance {
	return flexBox(props, "column")
}

// flexStyleKeys 是 Col/Row 额外透传给后端的通用样式属性（静态值）。
// 这样预制容器也能用 bg / shadow / absolute / overflow 等新样式，
// 而不必为每个属性改组件 API——属性名与后端 style.go 约定一致。
var flexStyleKeys = []string{
	"bg", "background", "height", "padding", "border-radius", "border", "border-width",
	"color", "font-size", "weight", "opacity",
	"box-shadow", "transition", "transform",
	"position", "top", "right", "bottom", "left",
	"overflow", "scroll-top", "scroll-left", "flex-wrap", "align-content", "row-gap", "column-gap",
}

func flexBox(props scene.Props, dir string) *scene.Instance {
	gap := scene.Get[string](props, "gap")
	align := scene.Get[string](props, "align")
	justify := scene.Get[string](props, "justify")
	width := scene.Get[string](props, "width")
	children := scene.Child(props)

	ops := []scene.Op{el("div"), attr("flex-direction", dir)}
	if g := gap(); g != "" {
		ops = append(ops, attr("gap", g))
	}
	if a := align(); a != "" {
		ops = append(ops, attr("align-items", a))
	}
	if j := justify(); j != "" {
		ops = append(ops, attr("justify-content", j))
	}
	if w := width(); w != "" {
		ops = append(ops, attr("width", w))
	}
	// 透传其它静态样式属性（值转字符串；getter 在组件构建期求值一次）。
	for _, k := range flexStyleKeys {
		if v, ok := props[k]; ok {
			if s, ok := propToStyleString(v); ok && s != "" {
				ops = append(ops, attr(k, s))
			}
		}
	}
	ops = append(ops, dynChild(0), closeEl())
	return scene.Render(scene.Template{Ops: ops, N: 1},
		func() any { return children() },
	)
}

// propToStyleString 把静态标量转成样式字符串；getter/复合类型跳过。
func propToStyleString(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case int:
		return fmt.Sprintf("%d", x), true
	case int64:
		return fmt.Sprintf("%d", x), true
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64), true
	case float32:
		return strconv.FormatFloat(float64(x), 'g', -1, 32), true
	default:
		return "", false
	}
}
