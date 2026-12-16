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
	 ThemeBg       = AppleWindowBg      // 页面底色
	 ThemeGrouped  = AppleGroupedBg     // 分组底
	 ThemePanel    = AppleElevated      // 卡片底
	 ThemeFill     = AppleFill          // 控件填充 / 次级底
	 ThemeSkeleton = AppleFill2         // 骨架屏占位块
	 ThemeBorder   = AppleSeparator     // 常规描边
	 ThemeBorder2  = AppleSeparator2    // 更亮描边 / 分隔线
	 ThemeHairline = AppleHairline      // 高光细描边（浮层）
	 ThemeMaterial = AppleMaterialThick // 半透明材质（浮层）
	 ThemeScrim    = AppleScrim         // 遮罩
	 ThemeText     = AppleLabel         // 主文字
	 ThemeMuted    = AppleLabel2        // 次要文字/占位符
	 ThemeFaint    = AppleLabel3        // 三级文字
	 ThemeOnAccent = "#ffffff"          // 强调色背景上的文字
	 ThemeAccent   = AppleBlue          // 主强调（系统蓝）
	 ThemeInputBg  = AppleInputBg       // 输入框底（光标靠同色隐藏）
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

var focusToken = Signal.New("")       // 当前聚焦输入框的 token；空串表示无焦点
var blinkOn = Signal.New(true)        // 光标是否可见
var preeditText = Signal.New("")      // 当前组字态文本（IME preedit，未上屏）；空串表示无组字
var caretCol = Signal.New(0)          // 当前聚焦输入框的光标列（rune 索引）
var caretPinned = Signal.New(false)   // 光标列是否被显式定位（点击/编辑）；未定位时跟随文本末尾
var inputNarrowW = Signal.New(7.15)   // FontBody 下窄字符（ASCII）平均 advance（px）
var inputWideW = Signal.New(13.0)     // FontBody 下宽字符（CJK）平均 advance（px）
var selAnchor = Signal.New(-1)        // 选区锚点列（rune）；-1 表示无选区，光标列即 head
var inputWindowCap = Signal.New(0)    // 窗口可容纳的 rune 数（装配层按框宽/字宽注入；<=0 表示不截断）
var inputRuneW = Signal.New(map[rune]float64{}) // 逐 rune 实测 advance(px)；nil 时回退 narrow/wide 估算
var inputBudgetPx = Signal.New(0.0)   // 内容区可用像素宽；>0 时窗口按真实累计 advance 截断（根治留白/溢出）
var inputScrollLeft = Signal.New(0.0) // 兼容保留（恒 0）；超长文本改用 rune 窗口截断，绕开 Rust scroll-left 裁剪缺陷
// inputWindowStartOverride 拖选到输入框边缘时锁定的窗口起始 rune 列。
// -1 表示不覆盖（窗口自动跟随光标）；>=0 时窗口固定从该列开始显示，
// 让选区 head 能越过当前窗口边界、持续向前/向后滚动查看超长文本。
var inputWindowStartOverride = Signal.New(-1)

// toggleBlink 经 UI Runtime 投递翻转光标状态。
//
// 它是 blinkOn 唯一的写入点。后台 ticker 只负责定时调用它，绝不直接读写
// 响应式 signal——读写会重建依赖图（clearDeps/track 改 map），与 UI 线程
// 并发写会触发 fatal error: concurrent map writes。UI 未就绪/已关闭时
// Signal.safe 安全跳过，不静默在后台线程执行。
func toggleBlink() {
	Signal.Safe(func() { blinkOn(!blinkOn()) })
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
	 Label   Signal.Signal[string]
	 Variant Signal.Signal[string]
	 Width   Signal.Signal[string]
	 Height  Signal.Signal[string]
	 Icon    Signal.Signal[string]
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
	return scene.Render(scene.Template{Ops: []scene.Op{scene.Op{Code: scene.OpElem, Arg: "button"}, scene.Op{Code: scene.OpAttr, Arg: "7", Key: "padding"}, scene.Op{Code: scene.OpDynAttr, Key: "border-radius", Slot: 0}, scene.Op{Code: scene.OpAttr, Arg: "continuous", Key: "corner-style"}, scene.Op{Code: scene.OpDynAttr, Key: "border-width", Slot: 1}, scene.Op{Code: scene.OpDynAttr, Key: "font-size", Slot: 2}, scene.Op{Code: scene.OpAttr, Arg: "bold", Key: "weight"}, scene.Op{Code: scene.OpAttr, Arg: "row", Key: "flex-direction"}, scene.Op{Code: scene.OpAttr, Arg: "5", Key: "gap"}, scene.Op{Code: scene.OpAttr, Arg: "center", Key: "align-items"}, scene.Op{Code: scene.OpAttr, Arg: "center", Key: "justify-content"}, scene.Op{Code: scene.OpDynAttr, Key: "height", Slot: 3}, scene.Op{Code: scene.OpAttr, Arg: "pointer", Key: "cursor"}, scene.Op{Code: scene.OpOptAttr, Key: "width", Slot: 4}, scene.Op{Code: scene.OpDynAttr, Key: "bg", Slot: 5}, scene.Op{Code: scene.OpDynAttr, Key: "color", Slot: 6}, scene.Op{Code: scene.OpDynAttr, Key: "border", Slot: 7}, scene.Op{Code: scene.OpAttr, Arg: "bg 160ms ease, border 160ms ease", Key: "transition"}, scene.Op{Code: scene.OpDynAttr, Key: "style", Slot: 8}, scene.Op{Code: scene.OpEvent, Key: "onClick", Slot: 9}, scene.Op{Code: scene.OpBranch, Slot: 10}, scene.Op{Code: scene.OpDynChild, Slot: 11}, scene.Op{Code: scene.OpClose}}, N: 12}, func() any { return RadiusSmall }, func() any { return HairlineWidth }, func() any { return FontBody }, func() any { return heightVal() }, func() any { return props.Width() }, func() any { return bgGetter() }, func() any { return colorGetter() }, func() any { return borderGetter() }, func() any {
		return scene.Style{Hover: &scene.Style{Bg: pseudoStateColor(bgGetter(), false), Border: pseudoStateColor(bgGetter(), false)}, Active: &scene.Style{Bg: pseudoStateColor(bgGetter(), true), Border: pseudoStateColor(bgGetter(), true)}}
	}, func() any { return props.OnClick }, scene.BranchGetter(func() int {
		if hasIcon {
			return 0
		}
		return -1
	}, func() *scene.Instance {
		return scene.Render(scene.Template{Ops: []scene.Op{scene.Op{Code: scene.OpElem, Arg: "#frag"}, scene.Op{Code: scene.OpComp, Arg: "ButtonIcon", Slot: 0}, scene.Op{Code: scene.OpClose}}, N: 1}, func() any { return ButtonIcon(scene.Props{}) })
	}), func() any { return props.Label() })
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
	 Id          Signal.Signal[string]
	 Value       Signal.Signal[string]
	 Placeholder Signal.Signal[string]
	 Width       Signal.Signal[string]
	 Tone        Signal.Signal[string]
	 Icon        Signal.Signal[string]
	 OnInput     scene.Handler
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
	// 光标绝对定位 left：6px padding + 可选图标(15+间距) + 前缀文本宽度。
	caretLeft := func() string {
		off := 6.0
		if hasIcon {
			off += 19 // 图标 15px + 与文本间距 4px
		}
		return fmt.Sprintf("%.2f", off+windowedCaretPx(props.Value()))
	}

	// 审计修复：overflow=hidden 是 Input 默认行为——超长文字裁剪在框内。
	// 三段式光标：before / caret-mid / after + 首尾 caret 兼容旧位置语义。
	inPreedit := func() bool { return focused() && preeditText() != "" }
	col := func() int { return effectiveCaret(props.Value()) }
	colLen := func() int { return len([]rune(props.Value())) }
	caretWidthStart := func() string {
		if focused() && col() == 0 && !inPreedit() {
			return "2"
		}
		return "0"
	}
	caretWidthMid := func() string {
		if focused() && col() > 0 && col() < colLen() {
			return "2"
		}
		return "0"
	}
	caretWidthEnd := func() string {
		if focused() && ((col() >= colLen() && colLen() > 0) || (inPreedit() && col() == 0)) {
			return "2"
		}
		return "0"
	}
	// 单文本 span 显示完整内容：不拆 before/after 两段，彻底消除双 span 接缝处
	// 因字体测量误差累积出的间隙（长前缀时误差按字符数放大，肉眼可见"假空格"）。
	displayText := func() string {
		if inPreedit() {
			return windowedText(props.Value())
		}
		if v := props.Value(); v != "" {
			return windowedText(v)
		}
		return props.Placeholder()
	}
	return scene.Render(
		scene.Template{
			Ops: []scene.Op{
				el("input"),
				dynAttr("gx-input-id", 0),
				dynAttr("border-radius", 1),
				dynAttr("corner-style", 2),
				dynAttr("border-width", 3),
				attr("padding", "6"),
				dynAttr("height", 4),
				attr("flex-direction", "row"),
				attr("align-items", "center"),
				attr("position", "relative"),
				dynAttr("width", 5),
				attr("overflow", "hidden"),
				dynAttr("scroll-left", 6),
				dynAttr("bg", 7),
				dynAttr("border", 8),
				dynAttr("value", 9),
				dynAttr("gx-input-icon", 10),
				event("onInput", 11),
				scene.Op{Code: scene.OpBranch, Slot: 12},
				// 光标绝对定位叠加，不占文本流宽度——消除"光标即空格"的假象。
				// 保留 gx-role/width 兼容既有测试契约。
				el("span"),
				attr("gx-role", "caret-start"),
				attr("position", "absolute"),
				dynAttr("left", 13),
				attr("top", "6"),
				dynAttr("width", 14),
				attr("height", "13"),
				dynAttr("bg", 15),
				attr("pointer-events", "none"),
				attr("z-index", "3"),
				closeEl(),
				// 完整文本 span + 全局选区高亮
				el("span"),
				dynAttr("font-size", 16),
				dynAttr("color", 17),
				dynAttr("selection-range", 18),
				dynAttr("style", 19),
				dynChild(20),
				closeEl(),
				el("span"),
				attr("gx-role", "caret-mid"),
				attr("position", "absolute"),
				dynAttr("left", 21),
				attr("top", "6"),
				dynAttr("width", 22),
				attr("height", "13"),
				dynAttr("bg", 23),
				attr("pointer-events", "none"),
				attr("z-index", "3"),
				closeEl(),
				// IME 组字预览
				el("span"),
				dynAttr("font-size", 24),
				attr("text-decoration-line", "underline"),
				dynAttr("color", 25),
				dynChild(26),
				closeEl(),
				el("span"),
				attr("gx-role", "caret-end"),
				attr("position", "absolute"),
				dynAttr("left", 27),
				attr("top", "6"),
				dynAttr("width", 28),
				attr("height", "13"),
				dynAttr("bg", 29),
				attr("pointer-events", "none"),
				attr("z-index", "3"),
				closeEl(),
				closeEl(),
			},
			N: 30,
		},
		func() any { return focusID },
		func() any { return RadiusSmall },
		func() any { return CornerStyleContinuous },
		// 1x DPI 下 0.5px hairline 落在亚像素位置会被 4× 超采样抗锯齿成约 40% 覆盖
		// （顶边半透明、底边恰好对齐才实色，视觉上"上边框更薄/像被挡"）。输入框用
		// 整像素边框，四边都是实色、清晰一致；其余控件仍沿用 HairlineWidth 发丝设计。
		func() any { return "1" },
		func() any { return ControlHeight },
		func() any { return w },
		func() any { return "0.00" }, // scroll-left 恒 0：超长文本改用 rune 窗口截断，避免 Rust 绘制期平移裁掉文本
		func() any { return inputBgOf() },
		func() any { return border() },
		func() any { return props.Value() },
		func() any { return props.Icon() },
		func() any { return onInputHandler },
		scene.BranchGetter(func() int {
			if hasIcon {
				return 0
			}
			return -1
		}, func() *scene.Instance {
			return scene.Render(scene.Template{Ops: []scene.Op{
				el("#frag"),
				scene.Op{Code: scene.OpComp, Arg: "InputIcon", Slot: 0},
				closeEl(),
			}, N: 1}, func() any { return InputIcon(scene.Props{}) })
		}),
		// caret-start left / width / bg
		func() any { return caretLeft() },
		func() any { return caretWidthStart() },
		func() any { return cursorBg() },
		// 完整文本 span
		func() any { return FontBody },
		func() any { return textColor() },
		func() any { return windowedSelRange(props.Value()) },
		func() any { return inputSelStyle() },
		func() any { return displayText() },
		// caret-mid left / width / bg
		func() any { return caretLeft() },
		func() any { return caretWidthMid() },
		func() any { return cursorBg() },
		// preedit text
		func() any { return FontBody },
		func() any { return textColor() },
		func() any { return preedit() },
		// caret-end left / width / bg
		func() any { return caretLeft() },
		func() any { return caretWidthEnd() },
		func() any { return cursorBg() },
	)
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
		preeditText("") // 失焦即结束组字，避免残留串被下一个输入框读到
		return
	}
	id := fmt.Sprint(n.Props["gx-input-id"])
	// 切换到不同输入框时清掉旧组字串；同一输入框重设焦点则保留（IME 组字中重绘不丢串）。
	if id != focusToken() {
		preeditText("")
		caretPinned(false) // 切换输入框：解除光标显式定位
		selAnchor(-1)      // 切换输入框：取消选区
		inputScrollLeft(0)
	}
	focusToken(id)
}

// Blur 清空焦点并结束组字。
 func Blur() { focusToken(""); preeditText(""); caretPinned(false); selAnchor(-1) }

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
 func ClearPreedit() { preeditText("") }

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
	 Tone  Signal.Signal[string]
	 Dot   Signal.Signal[bool]
}

 func Badge(props BadgeProps) *scene.Instance {
	toneOf := tkTone(props.Tone())
	panelOf := tkPanel()

	return scene.Render(scene.Template{Ops: []scene.Op{scene.Op{Code: scene.OpElem, Arg: "span"}, scene.Op{Code: scene.OpDynAttr, Key: "border-radius", Slot: 0}, scene.Op{Code: scene.OpAttr, Arg: "5", Key: "padding"}, scene.Op{Code: scene.OpDynAttr, Key: "font-size", Slot: 1}, scene.Op{Code: scene.OpAttr, Arg: "bold", Key: "weight"}, scene.Op{Code: scene.OpAttr, Arg: "row", Key: "flex-direction"}, scene.Op{Code: scene.OpAttr, Arg: "center", Key: "align-items"}, scene.Op{Code: scene.OpAttr, Arg: "5", Key: "gap"}, scene.Op{Code: scene.OpDynAttr, Key: "bg", Slot: 2}, scene.Op{Code: scene.OpDynAttr, Key: "color", Slot: 3}, scene.Op{Code: scene.OpBranch, Slot: 4}, scene.Op{Code: scene.OpDynChild, Slot: 5}, scene.Op{Code: scene.OpClose}}, N: 6}, func() any { return RadiusPill }, func() any { return FontFootnote }, func() any { return panelOf() }, func() any { return toneOf() }, scene.BranchGetter(func() int {
		if props.Dot() {
			return 0
		}
		return -1
	}, func() *scene.Instance {
		return scene.Render(scene.Template{Ops: []scene.Op{scene.Op{Code: scene.OpElem, Arg: "#frag"}, scene.Op{Code: scene.OpElem, Arg: "span"}, scene.Op{Code: scene.OpAttr, Arg: "7", Key: "width"}, scene.Op{Code: scene.OpAttr, Arg: "7", Key: "height"}, scene.Op{Code: scene.OpAttr, Arg: "4", Key: "border-radius"}, scene.Op{Code: scene.OpDynAttr, Key: "bg", Slot: 0}, scene.Op{Code: scene.OpClose}, scene.Op{Code: scene.OpClose}}, N: 1}, func() any { return toneOf() })
	}), func() any { return props.Label() })
}

// Progress 预制进度条。props: value(0-100), width, tone, label。
 type ProgressProps struct {
	 Value Signal.Signal[int]
	 Width Signal.Signal[string]
	 Tone  Signal.Signal[string]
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
	return scene.Render(scene.Template{Ops: []scene.Op{scene.Op{Code: scene.OpElem, Arg: "div"}, scene.Op{Code: scene.OpAttr, Arg: "column", Key: "flex-direction"}, scene.Op{Code: scene.OpAttr, Arg: "6", Key: "gap"}, scene.Op{Code: scene.OpDynAttr, Key: "width", Slot: 0}, scene.Op{Code: scene.OpElem, Arg: "span"}, scene.Op{Code: scene.OpDynAttr, Key: "font-size", Slot: 1}, scene.Op{Code: scene.OpAttr, Arg: "bold", Key: "weight"}, scene.Op{Code: scene.OpDynAttr, Key: "color", Slot: 2}, scene.Op{Code: scene.OpDynChild, Slot: 3}, scene.Op{Code: scene.OpClose}, scene.Op{Code: scene.OpElem, Arg: "div"}, scene.Op{Code: scene.OpDynAttr, Key: "border-radius", Slot: 4}, scene.Op{Code: scene.OpAttr, Arg: "6", Key: "height"}, scene.Op{Code: scene.OpDynAttr, Key: "bg", Slot: 5}, scene.Op{Code: scene.OpElem, Arg: "div"}, scene.Op{Code: scene.OpAttr, Arg: "6", Key: "height"}, scene.Op{Code: scene.OpDynAttr, Key: "border-radius", Slot: 6}, scene.Op{Code: scene.OpDynAttr, Key: "bg", Slot: 7}, scene.Op{Code: scene.OpDynAttr, Key: "width", Slot: 8}, scene.Op{Code: scene.OpClose}, scene.Op{Code: scene.OpClose}, scene.Op{Code: scene.OpClose}}, N: 9}, func() any { return w }, func() any { return FontCallout }, func() any { return mutedOf() }, func() any { return props.Label() }, func() any { return RadiusPill }, func() any { return trackOf() }, func() any { return RadiusPill }, func() any { return accentOf() }, func() any { return fillWidth() })
}

// Divider 预制分隔线。props: width（默认 100% 由父撑开）。
 type DividerProps struct {
	 Width Signal.Signal[string]
}

 func Divider(props DividerProps) *scene.Instance {
	borderOf := tkBorder()
	return scene.Render(scene.Template{Ops: []scene.Op{scene.Op{Code: scene.OpElem, Arg: "div"}, scene.Op{Code: scene.OpAttr, Arg: "1", Key: "height"}, scene.Op{Code: scene.OpDynAttr, Key: "bg", Slot: 0}, scene.Op{Code: scene.OpOptAttr, Key: "width", Slot: 1}, scene.Op{Code: scene.OpClose}}, N: 2}, func() any { return borderOf() }, func() any { return props.Width() })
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

// ---------- 字符级光标定位（gx 唯一来源）----------

// SetInputMetrics 注入 FontBody 下窄/宽字符的平均 advance（px）。
// 装配层在启动时调用一次（实测值来自后端文本测量），使点击命中与实际渲染
// 字形宽度一致；不调用则用默认值（≈Consolas 13px / CJK 13px）。
 func SetInputMetrics(narrow, wide float64) {
	if narrow > 0 {
		inputNarrowW(narrow)
	}
	if wide > 0 {
		inputWideW(wide)
	}
}

// InputNarrowWidth 返回当前注入的窄字符 advance（px）。
// 装配层用它按「框内容宽 / 实测字宽」计算 rune 窗口容量——必须与实际绘制同源，
// 否则会像旧实现那样用硬编码 7.15px 低估真实字宽（Segoe UI 13px 实测 ≈6.17px），
// 导致窗口偏窄、文本提前截断、右侧留白。
 func InputNarrowWidth() float64 { return inputNarrowW() }

// CaretColumn 返回当前光标列（rune 索引）。
 func CaretColumn() int { return caretCol() }

// EffectiveCaretOf 导出 effectiveCaret：装配层做滚动锚定计算用。
 func EffectiveCaretOf(text string) int { return effectiveCaret(text) }

// SetCaretColumn 设置光标列（显式定位），自动 clamp 到 [0, len(text)]。
 func SetCaretColumn(text string, col int) {
	caretCol(clampCaret(text, col))
	selAnchor(-1) // 显式定位光标即收起选区
	caretPinned(true)
	fireInputSync(text)
}

// UnpinCaret 解除显式定位，让光标回到「跟随文本末尾」的默认语义。
// 装配层在整体替换文本（setInputText：粘贴整段/剪切）后调用。
 func UnpinCaret() { caretPinned(false) }

// caretCell 返回单个 rune 占用的「格数」：CJK/全角 2 格，其余 1 格。
// 与 widgets/editor.go 的 runeCells 同口径；这里独立实现避免 editor 的内部
// 符号耦合（editor.gx 产物可能随版本变化）。
func caretCell(r rune) int {
	if r >= 0x1100 && (r <= 0x115f || // Hangul Jamo
		r == 0x2329 || r == 0x232a ||
		(r >= 0x2e80 && r <= 0xa4cf && r != 0x303f) ||
		(r >= 0xac00 && r <= 0xd7a3) ||
		(r >= 0xf900 && r <= 0xfaff) ||
		(r >= 0xfe10 && r <= 0xfe19) ||
		(r >= 0xfe30 && r <= 0xfe6f) ||
		(r >= 0xff00 && r <= 0xff60) ||
		(r >= 0xffe0 && r <= 0xffe6)) {
		return 2
	}
	return 1
}

func caretRunePx(r rune) float64 {
	// 装配层实测的逐 rune advance 优先（与渲染同源）。未命中（如未测字符）回退
	// 按格数估算，保证任何字符都有正宽度。
	if w, ok := inputRuneW()[r]; ok && w > 0 {
		return w
	}
	if caretCell(r) == 2 {
		return inputWideW()
	}
	return inputNarrowW()
}

// caretPrefixWidth 返回 text 前 col 个 rune 的像素宽度。
func caretPrefixWidth(text string, col int) float64 {
	rs := []rune(text)
	if col > len(rs) {
		col = len(rs)
	}
	acc := 0.0
	for i := 0; i < col; i += 1 {
		acc += caretRunePx(rs[i])
	}
	return acc
}

// caretPickColumn 是 caretPrefixWidth 的逆：给定行内 x 像素，返回最近的 rune 边界。
func caretPickColumn(text string, x float64) int {
	if x <= 0 {
		return 0
	}
	acc := 0.0
	rs := []rune(text)
	for i, r := range rs {
		w := caretRunePx(r)
		if x < acc+w/2 {
			return i
		}
		acc += w
	}
	return len(rs)
}

func clampCaret(text string, col int) int {
	n := len([]rune(text))
	if col < 0 {
		return 0
	}
	if col > n {
		return n
	}
	return col
}

// effectiveCaret 返回当前生效的光标列：未显式定位时跟随文本末尾（旧语义），
// 已定位（点击/编辑）时返回 clamp 后的 caretCol。
func effectiveCaret(text string) int {
	if !caretPinned() {
		return len([]rune(text))
	}
	return clampCaret(text, caretCol())
}

// ---------- 选区（selection）模型：anchor/head 单行的 anchor 列，head 即光标列 ----------

// HasSelection 报告当前是否有非空选区。
 func HasSelection() bool {
	return selAnchor() >= 0
}

// SelectionRange 返回当前选区的 [start,end) rune 区间（左小右大）。
// 无选区时返回 head==start==end。
 func SelectionRange(text string) (start, end int) {
	head := effectiveCaret(text)
	a := selAnchor()
	if a < 0 {
		return head, head
	}
	a = clampCaret(text, a)
	if a <= head {
		return a, head
	}
	return head, a
}

// SelectionRangeProp 返回供后端 selection-range 协议的 "start:end" 串；无选区返回空串。
 func SelectionRangeProp(text string) string {
	s, e := SelectionRange(text)
	if e <= s {
		return ""
	}
	return fmt.Sprintf("%d:%d", s, e)
}

// SelectedText 返回当前选中的文本（Ctrl+C / Ctrl+X 用）。
 func SelectedText(text string) string {
	s, e := SelectionRange(text)
	if e <= s {
		return ""
	}
	rs := []rune(text)
	return string(rs[s:e])
}

// SetSelection 设置选区锚点与光标列（拖选/Shift+方向键用）。
 func SetSelection(text string, anchor, head int) {
	caretCol(clampCaret(text, head))
	selAnchor(clampCaret(text, anchor))
	caretPinned(true)
	fireInputSync(text)
}

// SelectAllInput 全选整个文本框内容。
 func SelectAllInput(text string) {
	Signal.Batch(func() {
		selAnchor(0)
		caretCol(len([]rune(text)))
		caretPinned(true)
	})
	fireInputSync(text)
}

// ClearSelection 取消选区，保留光标列。
 func ClearSelection() { selAnchor(-1) }

// caretVisibleOn(value) 判断光标是否落在该段文本——供三段式光标决定显示位置。
func caretAtStart(value string) bool { return effectiveCaret(value) == 0 }
func caretAtEnd(value string) bool   { return effectiveCaret(value) >= len([]rune(value)) }

// caretLeftPx 返回光标相对文本起点的文档像素偏移（绝对定位光标用）。
// 容器统一施加 scroll-left 平移整棵子树，故这里用文档坐标、不再单独减滚动。
func caretLeftPx(value string) float64 {
	n := effectiveCaret(value)
	return caretPrefixWidth(value, n)
}

// InputCaretPx 导出光标相对文本起点的像素偏移（装配层算滚动/窗口用）。
 func InputCaretPx(value string) float64 { return caretLeftPx(value) }

// inputWindowBounds 计算当前 rune 窗口 [start,end)：保证光标列落在窗口内，
// 窗口容量由装配层按框宽/字宽注入。cap<=0（未注入/短框）返回全串。
// 光标靠近尾部时窗口右移，让输入超长 URL 时尾部与光标始终可见。
func inputWindowBounds(value string) (start, end int) {
	rs := []rune(value)
	n := len(rs)
	// 拖选覆盖：窗口起始被 ScrollSelectionWindow 锁定，窗口从该列向后填满预算，
	// 不再跟随光标——这样选区 head 能越过当前窗口边界、实现边缘自动滚动。
	if ov := inputWindowStartOverride(); ov >= 0 {
		return windowBoundsFromStart(rs, ov)
	}
	// 像素预算路径：按真实累计 advance 截断，窗口显示宽度 <= 预算，
	// 光标必在窗口内。根治固定字宽估算导致的「留白/溢出」反复。
	if budget := inputBudgetPx(); budget > 0 {
		return windowBoundsByBudget(rs, effectiveCaret(value), budget)
	}
	capN := inputWindowCap()
	if capN <= 0 || n <= capN {
		return 0, n
	}
	caret := effectiveCaret(value)
	// 让光标落在窗口内且尽量靠右（保留左侧少量上下文）。
	start = caret - capN + 3 // 光标左侧保留 3 字符
	if start < 0 {
		start = 0
	}
	if start > n-capN {
		start = n - capN
	}
	end = start + capN
	if end > n {
		end = n
	}
	return start, end
}

// windowBoundsByBudget 按真实逐 rune advance 计算窗口 [start,end)：
// 以光标为锚，向左尽量多带上下文、向右尽量填满预算，使显示子串总宽 <= budget。
// 光标在末尾时窗口贴住文本末尾（不留白也不溢出），光标在中间时光标左侧始终可见。
func windowBoundsByBudget(rs []rune, caret int, budget float64) (start, end int) {
	n := len(rs)
	if n == 0 {
		return 0, 0
	}
	if caret < 0 {
		caret = 0
	}
	if caret > n {
		caret = n
	}
	prefix := make([]float64, n+1)
	for i, r := range rs {
		prefix[i+1] = prefix[i] + caretRunePx(r)
	}
	// 默认窗口贴住文本末尾（输入超长 URL 时看到尾部），左端最早使宽度 <= budget。
	end = n
	start = 0
	for start < end && prefix[end]-prefix[start] > budget {
		start += 1
	}
	// 光标在窗口左侧之外（光标位于文本中部靠前）：改以光标为左端，向右填满预算，
	// 保证光标始终可见、且窗口内是从光标开始能放下的最多字符。
	if caret < start {
		start = caret
		end = caret
		for end < n && prefix[end+1]-prefix[start] <= budget {
			end += 1
		}
	}
	return start, end
}

// windowBoundsFromStart 从锁定的起始 rune 列 start 开始，按真实累计 advance
// 向后填满预算，返回窗口 [start,end)。用于拖选边缘滚动：窗口不再跟随光标，
// 而是由 ScrollSelectionWindow 主动平移。回退到 capN 路径时按 rune 数填满。
func windowBoundsFromStart(rs []rune, start int) (int, int) {
	n := len(rs)
	if n == 0 {
		return 0, 0
	}
	if start < 0 {
		start = 0
	}
	if start > n-1 {
		start = n - 1
	}
	if budget := inputBudgetPx(); budget > 0 {
		prefix := make([]float64, n+1)
		for i, r := range rs {
			prefix[i+1] = prefix[i] + caretRunePx(r)
		}
		end := start + 1
		for end < n && prefix[end+1]-prefix[start] <= budget {
			end += 1
		}
		return start, end
	}
	capN := inputWindowCap()
	if capN <= 0 {
		return start, n
	}
	end := start + capN
	if end > n {
		end = n
	}
	return start, end
}

// windowTailStart 返回窗口贴住文本末尾（显示最后一段）时的起始 rune 列。
// 它是向后滚动的上限：超过后窗口只剩尾部不足一个满屏的字符、会收缩成窄条。
func windowTailStart(rs []rune) int {
	n := len(rs)
	if n == 0 {
		return 0
	}
	if budget := inputBudgetPx(); budget > 0 {
		prefix := make([]float64, n+1)
		for i, r := range rs {
			prefix[i+1] = prefix[i] + caretRunePx(r)
		}
		start := n
		for start > 0 && prefix[n]-prefix[start-1] <= budget {
			start -= 1
		}
		return start
	}
	capN := inputWindowCap()
	if capN > 0 && n > capN {
		return n - capN
	}
	return 0
}

// ScrollSelectionWindow 在拖选过程中按 dir 平移窗口（dir<0 向前/左，dir>0 向后/右），
// step 为 rune 步长。窗口起始由 inputWindowStartOverride 锁定，不再跟随光标；
// 选区 head 延伸到新窗口的末端（dir>0）或起点（dir<0），anchor 保持不变，
// 从而让拖选能选中原本被截断在窗口外的内容。返回窗口是否发生移动。
// 仅供装配层在 UI 线程经 signal.Safe 调用。
 func ScrollSelectionWindow(text string, dir, step int) bool {
	rs := []rune(text)
	n := len(rs)
	if n == 0 || step <= 0 {
		return false
	}
	oldStart := InputWindowStart(text)
	start := oldStart
	if dir < 0 {
		start -= step
		if start < 0 {
			start = 0
		}
	} else {
		start += step
		// 向后滚的上限是"贴尾窗口的起始列"：超过它窗口只剩尾部少量字符、
		// 会肉眼可见地收缩成窄条。到该列即停，窗口始终贴尾保持满宽。
		maxStart := windowTailStart(rs)
		if start > maxStart {
			start = maxStart
		}
	}
	if start == oldStart {
		return false
	}
	inputWindowStartOverride(start)
	newStart, newEnd := windowBoundsFromStart(rs, start)
	// head 延伸到窗口新暴露的那一端；anchor 保持拖选起点不变。
	a := selAnchor()
	if a < 0 {
		a = oldStart
	}
	head := newEnd - 1
	if dir < 0 {
		head = newStart
	}
	caretCol(clampCaret(text, head))
	selAnchor(clampCaret(text, a))
	caretPinned(true)
	fireInputSync(text)
	return true
}

// ClearInputWindowOverride 解除拖选锁定的窗口起始，恢复窗口自动跟随光标。
 func ClearInputWindowOverride() { inputWindowStartOverride(-1) }

// windowedText 返回窗口内的显示子串（光标超长时只渲染可见部分）。
func windowedText(value string) string {
	s, e := inputWindowBounds(value)
	return string([]rune(value)[s:e])
}

// windowedCaretPx 返回光标相对窗口起点（显示子串首字符）的像素偏移，供绝对定位光标使用。
func windowedCaretPx(value string) float64 {
	s, _ := inputWindowBounds(value)
	return caretPrefixWidth(value, effectiveCaret(value)) - caretPrefixWidth(value, s)
}

// windowedSelRange 把全局选区 [gs,ge) 换算到显示子串内的 rune 区间。
func windowedSelRange(value string) string {
	gs, ge := SelectionRange(value)
	if ge <= gs {
		return ""
	}
	s, e := inputWindowBounds(value)
	a, b := gs-s, ge-s
	if a < 0 {
		a = 0
	}
	if b > e-s {
		b = e - s
	}
	if b <= a {
		return ""
	}
	return fmt.Sprintf("%d:%d", a, b)
}

// SetInputWindowCap 装配层按「框内容宽 / 窄字符宽」注入窗口容量（rune 数）。
 func SetInputWindowCap(n int) {
	if n > 0 {
		inputWindowCap(n)
	}
}

// SetInputRuneWidths 装配层注入与渲染同源的逐 rune 实测 advance（px）。
// nil/空表回退到 narrow/wide 估算；光标 prefix 宽度与窗口预算共用此表。
 func SetInputRuneWidths(m map[rune]float64) {
	if len(m) == 0 {
		inputRuneW(nil)
		return
	}
	cp := make(map[rune]float64, len(m))
	for k, v := range m {
		cp[k] = v
	}
	inputRuneW(cp)
}

// SetInputBudgetPx 装配层注入输入框内容区可用像素宽（已扣 padding/border）。
// <=0 关闭像素预算路径、回退到 SetInputWindowCap 的 rune 数截断。
 func SetInputBudgetPx(px float64) { inputBudgetPx(px) }

// InputWindowBoundsOf 导出窗口边界供装配层核对（返回显示子串 [start,end)）。
 func InputWindowBoundsOf(text string) (int, int) { return inputWindowBounds(text) }

// InputWindowStart 返回指定文本当前显示窗口的起始 rune 列（装配层点击定位补偿用）。
 func InputWindowStart(value string) int {
	s, _ := inputWindowBounds(value)
	return s
}

// inputSyncHook 由装配层（bridge）注册：任何文本/光标变更后同步回调，
// 让装配层拿到"新值+新光标像素"即时计算 scroll-left，避免读节点旧 props
// 导致的滚动量偏差（signal 尚未传播到节点时 props 是旧值）。
var inputSyncHook func(value string, caretPx float64)

// SetInputSyncHook 注册文本/光标变更同步回调（装配层启动时调用一次）。
 func SetInputSyncHook(fn func(value string, caretPx float64)) { inputSyncHook = fn }

// fireInputSync 触发装配层滚动同步；caret 为 -1 时表示光标未变。
func fireInputSync(value string) {
	if inputSyncHook != nil {
		inputSyncHook(value, caretLeftPx(value))
	}
}

// beforeSelRange / afterSelRange 把全局选区 [s,e) 换算到 before/after 两段
// 文本各自的 rune 区间（selection-range 是相对本节点文本的索引）。
func beforeSelRange(value string) string {
	s, e := SelectionRange(value)
	if e <= s {
		return ""
	}
	col := effectiveCaret(value)
	b := e
	if b > col {
		b = col
	}
	if b <= s {
		return ""
	}
	return fmt.Sprintf("%d:%d", s, b)
}

func afterSelRange(value string) string {
	s, e := SelectionRange(value)
	if e <= s {
		return ""
	}
	col := effectiveCaret(value)
	a := s
	if a < col {
		a = col
	}
	if e <= a {
		return ""
	}
	return fmt.Sprintf("%d:%d", a-col, e-col)
}

// inputSelStyle 返回选区配色的 style 子表（&::selection），供文本 span 声明。
func inputSelStyle() scene.Style {
	return scene.Style{Selection: &scene.Style{Bg: "#264f78", Color: "#ffffff"}}
}

// fullSelRange 返回选区在完整文本上的 rune 区间（单文本 span 渲染用）。
// 单 span 方案下文本不再拆 before/after 两段，selection-range 直接用全局区间。
// 无选区返回空串（后端不画高亮）。
func fullSelRange(value string) string {
	s, e := SelectionRange(value)
	if e <= s {
		return ""
	}
	n := len([]rune(value))
	if s < 0 {
		s = 0
	}
	if e > n {
		e = n
	}
	if e <= s {
		return ""
	}
	return fmt.Sprintf("%d:%d", s, e)
}

// caretPickGlobal 把「相对可见窗口起点」的 x 像素换算为全文 rune 列。
// 点击落在显示子串上，先在该子串上定位列，再加窗口起始列。
func caretPickGlobal(text string, localX float64) int {
	s, _ := inputWindowBounds(text)
	sub := string([]rune(text)[s:])
	return clampCaret(text, s+caretPickColumn(sub, localX))
}

// FocusAt 聚焦输入框并把光标定位到点击处。
//
// 参数：
//   - n：点击命中的输入框节点（须通过 IsInput）。
//   - localX：点击点相对「文本内容起点」的 x 像素（减去输入框左边缘、padding、
//     左侧图标宽度后的值）。装配层用 DebugAllBoxes 的 box.x + padding + iconW
//     换算得到；GPUI 后端同理传其布局盒换算值。
//
// 返回是否命中输入框。光标列按当前字符宽度实测/估算换算，并 clamp 到文本长度。
 func FocusAt(n *scene.Node, localX float64) bool {
	if !IsInput(n) {
		return false
	}
	Focus(n)
	inputWindowStartOverride(-1) // 新点击定位：解除上次拖选锁定的窗口
	text := inputValue(n)
	col := caretPickGlobal(text, localX)
	caretCol(col)
	selAnchor(-1) // 普通点击落光标即取消选区；拖选起点由 SelectAtPoint 负责
	caretPinned(true)
	fireInputSync(text)
	return true
}

// SelectAtPoint 在点击落点处设置选区锚点（拖选起点）。 Shift 扩展由 ExtendSelectionToPoint 负责。
 func SelectAtPoint(n *scene.Node, localX float64) bool {
	if !IsInput(n) {
		return false
	}
	Focus(n)
	inputWindowStartOverride(-1) // 新拖选起点：解除上次锁定的窗口
	text := inputValue(n)
	col := caretPickGlobal(text, localX)
	SetSelection(text, col, col)
	return true
}

// ExtendSelectionToPoint 把选区 head 扩展到点击处，anchor 不变（拖选过程）。
 func ExtendSelectionToPoint(n *scene.Node, localX float64) bool {
	if !IsInput(n) {
		return false
	}
	text := inputValue(n)
	col := caretPickGlobal(text, localX)
	a := selAnchor()
	if a < 0 {
		a = effectiveCaret(text)
	}
	SetSelection(text, a, col)
	return true
}

// InputCharAt 在当前光标列插入一个可打印字符，光标后移一位。
// 空光标列（0）等价于头部插入；末尾列等价于原有的尾部追加。
 func InputCharAt(n *scene.Node, ch rune) bool {
	if !IsInput(n) {
		return false
	}
	rs := []rune(inputValue(n))
	s, e := SelectionRange(string(rs))
	next := string(rs[:s]) + string(ch) + string(rs[e:])
	if !dispatchText(n, next) {
		return false
	}
	caretCol(s + 1)
	selAnchor(-1)
	caretPinned(true)
	fireInputSync(next)
	return true
}

// InputBackspaceAt 删除光标左侧一个字符（按 rune），光标左移一位。
// 列 0 时无动作（与原生单行输入框一致）。
 func InputBackspaceAt(n *scene.Node) bool {
	if !IsInput(n) {
		return false
	}
	rs := []rune(inputValue(n))
	if s, e := SelectionRange(string(rs)); e > s {
		// 有选区：退格删掉整个选区
		next := string(rs[:s]) + string(rs[e:])
		if !dispatchText(n, next) {
			return false
		}
		caretCol(s)
		selAnchor(-1)
		caretPinned(true)
		fireInputSync(next)
		return true
	}
	col := effectiveCaret(string(rs))
	if col == 0 {
		return false
	}
	next := string(rs[:col-1]) + string(rs[col:])
	if !dispatchText(n, next) {
		return false
	}
	caretCol(col - 1)
	caretPinned(true)
	fireInputSync(next)
	return true
}

// InputDeleteAt 删除光标右侧一个字符（Delete 键），光标列不变。
 func InputDeleteAt(n *scene.Node) bool {
	if !IsInput(n) {
		return false
	}
	rs := []rune(inputValue(n))
	if s, e := SelectionRange(string(rs)); e > s {
		// 有选区：Delete 删掉整个选区
		next := string(rs[:s]) + string(rs[e:])
		if !dispatchText(n, next) {
			return false
		}
		caretCol(s)
		selAnchor(-1)
		caretPinned(true)
		fireInputSync(next)
		return true
	}
	col := effectiveCaret(string(rs))
	if col >= len(rs) {
		return false
	}
	next := string(rs[:col]) + string(rs[col+1:])
	if !dispatchText(n, next) {
		return false
	}
	selAnchor(-1)
	caretPinned(true)
	fireInputSync(next)
	return true
}

// DeleteSelection 删除当前选区（Ctrl+X 的"剪"半边 / 显式删除键）。
 func DeleteSelection(n *scene.Node) bool {
	if !IsInput(n) || !HasSelection() {
		return false
	}
	return InputDeleteAt(n)
}

// InputPasteAt 在光标列插入任意文本（Ctrl+V），光标移到插入串末尾。
 func InputPasteAt(n *scene.Node, text string) bool {
	if !IsInput(n) || text == "" {
		return false
	}
	rs := []rune(inputValue(n))
	s, e := SelectionRange(string(rs))
	ins := []rune(text)
	next := string(rs[:s]) + string(ins) + string(rs[e:])
	if !dispatchText(n, next) {
		return false
	}
	caretCol(s + len(ins))
	selAnchor(-1)
	caretPinned(true)
	fireInputSync(next)
	return true
}

// ---- 光标移动（方向键 / Home / End）----

// MoveCaret 把光标移动 delta 个 rune（负左正右），extend=true 时扩展选区而非折叠。
 func MoveCaret(n *scene.Node, delta int, extend bool) bool {
	if !IsInput(n) {
		return false
	}
	text := inputValue(n)
	head := effectiveCaret(text)
	col := clampCaret(text, head+delta)
	if extend {
		a := selAnchor()
		if a < 0 {
			a = head
		}
		SetSelection(text, a, col)
	} else {
		caretCol(col)
		selAnchor(-1)
		caretPinned(true)
		fireInputSync(text)
	}
	return true
}

// MoveCaretTo 把光标设置到指定 rune 列（Home=0 / End=len），extend=true 扩展选区。
 func MoveCaretTo(n *scene.Node, col int, extend bool) bool {
	if !IsInput(n) {
		return false
	}
	text := inputValue(n)
	head := effectiveCaret(text)
	col = clampCaret(text, col)
	if extend {
		a := selAnchor()
		if a < 0 {
			a = head
		}
		SetSelection(text, a, col)
	} else {
		caretCol(col)
		selAnchor(-1)
		caretPinned(true)
		fireInputSync(text)
	}
	return true
}

// SetScrollLeft 写入输入框水平滚动偏移（装配层滚动跟随调用）。
 func SetScrollLeft(px float64) { inputScrollLeft(px) }

// InputScrollLeft 读取当前水平滚动偏移。
 func InputScrollLeft() float64 { return inputScrollLeft() }

// caretSplitText 把 value 按光标列拆成光标前/后两段，供 Input 模板三段式渲染。
// 若 value 为空则 before 为空、after 返回占位符（保持「空值显示占位符」语义）。
func caretSplitText(value, placeholder string) (before, after string) {
	if value == "" {
		return "", placeholder
	}
	rs := []rune(value)
	col := effectiveCaret(value)
	return string(rs[:col]), string(rs[col:])
}

// caretVisible 报告光标是否应显示（聚焦 + 闪烁亮 + 状态有效）。
func caretVisible() bool { return Focused() && blinkOn() }

// caretOffset 返回光标相对文本起点的像素偏移（供可选绝对定位渲染路径）。
func caretOffset(value string) float64 {
	return caretPrefixWidth(value, effectiveCaret(value))
}

// InputHasIcon 报告输入框是否带前置矢量图标（Icon props 非空）。
// 装配层用它把点击 x 换算成「文本起点」局部坐标时扣除图标宽度。
 func InputHasIcon(n *scene.Node) bool {
	if n == nil || n.Props == nil {
		return false
	}
	icon, ok := n.Props["gx-input-icon"]
	if !ok {
		return false
	}
	s, _ := icon.(string)
	return s != ""
}
