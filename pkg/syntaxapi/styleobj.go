package syntaxapi

import (
	"strconv"
	"strings"
	"unicode"
)

// styleCtx 是 style 降级所需的最小上下文（诊断回投口）；LowerStyleObj 传 nil diags 静默。
type styleCtx struct{ diags *[]GXDiagnostic }

func (ctx *styleCtx) report(code string, pos Pos, msg string) {
	if ctx == nil || ctx.diags == nil {
		return
	}
	AppendDiag(ctx.diags, pos, code, msg)
}

func tokIdent(s string, p Pos) Token  { return Token{Kind: Ident, Text: s, Pos: p, IsGen: true} }
func tokOp(s string, p Pos) Token     { return Token{Kind: Operator, Text: s, Pos: p, IsGen: true} }
func tokString(s string, p Pos) Token { return Token{Kind: String, Text: s, Pos: p, IsGen: true} }

// styleobj.go — JSX `style={{...}}` 的强类型结构体编译。
//
// GX 写法（key 用驼峰，值是普通 GX 表达式，可静态可动态；伪状态用单词 key）：
//
//	<div style={{
//	    background: lineGutterColor(idx),
//	    color: "#858585",
//	    fontSize: 12,
//	    textAlign: "right",
//	    hover: { bg: "#eee" },
//	}}>
//
// 编译成 scene.Style 结构体字面量（字段固定，编译期校验；标量统一 StyleValue）：
//
//	scene.Style{
//	    Background: lineGutterColor(idx),
//	    Color: "#858585",
//	    FontSize: "12",
//	    TextAlign: "right",
//	    Hover: &scene.Style{Bg: "#eee"},
//	}
//
// 设计要点：
//   - 普通属性 key 按 kebab→PascalCase 映射到固定字段；不在白名单的 key 报诊断，
//     不再生成 map[string]any 让错字段静默通过。
//   - 伪状态用单词 key（hover/active/focus/disabled），映射到 Hover/Active/...
//     字段；源码不出现 "&:" 符号，不做任何前缀字符串解析，避免转译歧义。
//   - 数字字面量加引号成 StyleValue 字符串（与 CSS 值语义一致）。
//   - 带引号 key 的 JSON 写法同样支持，但伪状态 key 必须是单词（hover，不是 &:hover）。

// stylePseudoFields 把伪状态/伪元素单词 key 映射到 struct 字段名。
// selection 是伪元素（::selection），与 hover 等伪状态并列为独立子表。
var stylePseudoFields = map[string]string{
	"hover": "Hover", "active": "Active", "focus": "Focus", "disabled": "Disabled",
	"selection": "Selection",
}

// stylePropFields 是普通属性 kebab key → struct 字段名，与 runtime/scene/style.go
// 的 gx tag / PascalCase 一一对应。是字段名的唯一真相表。
var stylePropFields = map[string]string{
	"color": "Color", "bg": "Bg", "background": "Background",
	"background-image": "BackgroundImage", "background-size": "BackgroundSize",
	"background-position": "BackgroundPosition", "background-repeat": "BackgroundRepeat",
	"width": "Width", "height": "Height", "font-size": "FontSize",
	"font-family": "FontFamily", "weight": "Weight",
	// font-weight 是 weight 的 CSS 别名（gx tag 仍为 weight，后端按同一字段消费）。
	"font-weight": "Weight",
	"padding":     "Padding",
	// 逐边 padding 与 RN 横/纵简写（Style 字段与三端后端均已支持，仅缺编译器映射；
	// 缺映射会触发 style-unknown-prop 诊断并让整块 style 退化为匿名 struct 静默失效）。
	"padding-left": "PaddingLeft", "padding-right": "PaddingRight",
	"padding-top": "PaddingTop", "padding-bottom": "PaddingBottom",
	"padding-horizontal": "PaddingHorizontal", "padding-vertical": "PaddingVertical",
	"border-radius": "BorderRadius", "border": "Border",
	"border-width": "BorderWidth", "border-color": "BorderColor", "opacity": "Opacity",
	// 四角独立圆角（camel: borderTopLeftRadius 等 → kebab → Pascal 字段）。
	"border-top-left-radius":     "BorderTopLeftRadius",
	"border-top-right-radius":    "BorderTopRightRadius",
	"border-bottom-left-radius":  "BorderBottomLeftRadius",
	"border-bottom-right-radius": "BorderBottomRightRadius",
	// 单边边框（RN 列表分隔线：borderBottomWidth + borderColor）。
	"border-top-width": "BorderTopWidth", "border-right-width": "BorderRightWidth",
	"border-bottom-width": "BorderBottomWidth", "border-left-width": "BorderLeftWidth",
	"border-top-color": "BorderTopColor", "border-right-color": "BorderRightColor",
	"border-bottom-color": "BorderBottomColor", "border-left-color": "BorderLeftColor",
	"flex-direction": "FlexDirection", "flex-wrap": "FlexWrap",
	"justify-content": "JustifyContent", "align-items": "AlignItems",
	"align-content": "AlignContent",
	"flex":          "Flex", "flex-basis": "FlexBasis",
	"gap": "Gap", "row-gap": "RowGap",
	"column-gap": "ColumnGap", "position": "Position", "top": "Top",
	"right": "Right", "bottom": "Bottom", "left": "Left", "overflow": "Overflow",
	"scroll-top": "ScrollTop", "scroll-left": "ScrollLeft", "transform": "Transform",
	"transition": "Transition", "box-shadow": "BoxShadow", "white-space": "WhiteSpace",
	"text-decoration": "TextDecoration", "text-decoration-line": "TextDecorationLine",
	"flex-grow": "FlexGrow", "flex-shrink": "FlexShrink",
	"min-width": "MinWidth", "max-width": "MaxWidth",
	"min-height": "MinHeight", "max-height": "MaxHeight",
	"margin": "Margin", "margin-top": "MarginTop", "margin-bottom": "MarginBottom",
	"margin-left": "MarginLeft", "margin-right": "MarginRight",
	"margin-horizontal": "MarginHorizontal", "margin-vertical": "MarginVertical",
	"text-align": "TextAlign", "line-height": "LineHeight",
	"letter-spacing": "LetterSpacing", "z-index": "ZIndex", "cursor": "Cursor",
	"animation": "Animation", "pointer-events": "PointerEvents",
}

// styleKeyToField 把源码 key 解析成 (字段名, 是否伪状态)。
// 普通 key：camel→kebab 后查表；伪状态只认单词 key（hover/active/focus/disabled）。
// 不再解析 "&:" / "$:" / ":" 前缀——源码不写 & 符号，避免字符串转译歧义。
func styleKeyToField(raw string) (field string, pseudo bool, ok bool) {
	key := raw
	// 兼容引号形式（带引号 key 在 styleObjToTokens 里已去引号，这里仍兜底）。
	if u, err := strconv.Unquote(key); err == nil {
		key = u
	}
	key = strings.TrimSpace(key)
	// 伪状态：只认单词 key，无前缀转译。
	if f, isP := stylePseudoFields[strings.ToLower(key)]; isP {
		return f, true, true
	}
	// 普通属性：camel → kebab → 查字段表。
	kebab := styleKeyCamelToKebab(key)
	if f, exists := stylePropFields[kebab]; exists {
		return f, false, true
	}
	return "", false, false
}

// CamelToKebab 是驼峰属性名转后端短横线名的唯一权威（unicode 大小写）。
//   - fontSize → font-size, textAlign → text-align, borderRadius → border-radius
//   - 已是短横线的 key 或含 ':' 的 key（如 "&:hover"）原样保留，由调用方查表/报诊断。
//
// compiler 侧（原 jsxCamelToKebab）与 style key 解析（styleKeyCamelToKebab）均复用本实现。
func CamelToKebab(s string) string {
	if s == "" {
		return s
	}
	if strings.ContainsAny(s, "-:") {
		return s
	}
	var b strings.Builder
	runes := []rune(s)
	for i, r := range runes {
		if unicode.IsUpper(r) {
			if i > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(unicode.ToLower(r))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// styleKeyCamelToKebab 保留为包内别名，避免改动历史调用点。
func styleKeyCamelToKebab(s string) string { return CamelToKebab(s) }

// styleObjToTokens 把 style 属性的对象字面量文本（含两端花括号，如
// "{ fontSize: 12, bg: \"#fff\", hover: { bg: \"#eee\" } }"）翻译成
// scene.Style{...} 结构体字面量 token 序列。
//
// 返回 (tokens, true) 表示解析成功；ok=false 表示文本不是可识别的对象字面量，
// 调用方应回退到既有诊断路径。未知 key 通过 ctx.report 报诊断并整体放弃（避免
// 半翻译产物）。
func styleObjToTokens(raw string, pos Pos, ctx *styleCtx) ([]Token, bool) {
	t := strings.TrimSpace(raw)
	if len(t) < 2 || t[0] != '{' || t[len(t)-1] != '}' {
		return nil, false
	}
	inner := t[1 : len(t)-1]
	toks := New(inner).AllTokens()
	if len(toks) > 0 && toks[len(toks)-1].Kind == EOF {
		toks = toks[:len(toks)-1]
	}
	segs := splitTopLevelSegs(toks, 0, len(toks))

	type field struct {
		name string
		val  []Token
		ptr  bool // 伪状态字段用 &scene.Style{...}
	}
	var fields []field
	allOK := true
	for _, seg := range segs {
		// 跳过尾部逗号产生的空段。
		firstSig := -1
		for k := seg[0]; k < seg[1] && k < len(toks); k++ {
			if toks[k].Kind == Space || toks[k].Kind == Newline || toks[k].Kind == Comment || toks[k].Kind == EOF {
				continue
			}
			firstSig = k
			break
		}
		if firstSig < 0 {
			continue
		}
		colon := -1
		depth := 0
		for k := seg[0]; k < seg[1]; k++ {
			switch toks[k].Text {
			case "(", "[", "{":
				depth++
			case ")", "]", "}":
				if depth > 0 {
					depth--
				}
			case ":":
				if depth == 0 {
					colon = k
					break
				}
			}
		}
		if colon < 0 {
			allOK = false
			break
		}
		keyIdx := nextSigIn(toks, seg[0], colon)
		if keyIdx < 0 {
			allOK = false
			break
		}
		var keyRaw string
		switch toks[keyIdx].Kind {
		case Ident, String:
			keyRaw = toks[keyIdx].Text
		default:
			allOK = false
			break
		}
		fname, pseudo, ok := styleKeyToField(keyRaw)
		if !ok {
			// 未知属性：报明确诊断（列出正确写法提示），整体放弃。
			ctx.report("style-unknown-prop", toks[keyIdx].Pos,
				"style 未知属性 "+keyRaw+"：请用固定字段的驼峰名（如 fontSize / backgroundColor）或伪状态/伪元素单词（hover/active/focus/disabled/selection）")
			allOK = false
			break
		}
		valFrom := nextSigIn(toks, colon+1, seg[1])
		if valFrom < 0 || valFrom >= seg[1] {
			allOK = false
			break
		}
		valText := exprText(toks, valFrom, seg[1])
		if valText == "" {
			allOK = false
			break
		}
		var valToks []Token
		if pseudo {
			// 伪状态值必须是对象字面量 → 递归 scene.Style{...}，字段取地址。
			if isObjectLitText(valText) {
				if sub, ok := styleObjToTokens(valText, pos, ctx); ok {
					valToks = []Token{styleTokOp("&", pos)}
					valToks = append(valToks, sub...)
				}
			}
			if len(valToks) == 0 {
				ctx.report("style-pseudo-value", toks[keyIdx].Pos,
					"伪状态 "+keyRaw+" 的值必须是样式对象（如 hover: { bg: \"#eee\" }）")
				allOK = false
				break
			}
		} else if fname == "Transition" && isObjectLitText(valText) {
			// transition 对象形式：编译期 lower 成 CSS 简写字符串（如
			// "opacity 300ms ease, transform 200ms linear"），与手写字符串
			// 写法字节一致，后端/协议零改动。只接受已支持的属性与缓动。
			lowered, ok := transitionObjLower(valText, pos, ctx, toks[keyIdx].Pos)
			if !ok {
				allOK = false
				break
			}
			valToks = []Token{styleTokString(strconv.Quote(lowered), pos)}
		} else if fname == "Animation" {
			// animation 静态结构：对象形式（含内嵌 keyframes）与字符串简写形式
			// 都 lower 成 &scene.AnimationStyle{...} 静态字面量，字段编译期校验。
			var ok bool
			if isObjectLitText(valText) {
				valToks, ok = animationObjTokens(valText, pos, ctx, toks[keyIdx].Pos)
			} else {
				valToks, ok = animationStringTokens(valText, pos, ctx, toks[keyIdx].Pos)
			}
			if !ok {
				allOK = false
				break
			}
		} else {
			valToks = styleScalarTokens(valText, pos, ctx)
		}
		if len(valToks) == 0 {
			allOK = false
			break
		}
		fields = append(fields, field{name: fname, val: valToks, ptr: pseudo})
	}
	if !allOK {
		return nil, false
	}

	out := []Token{styleTokIdent("scene", pos), styleTokOp(".", pos),
		styleTokIdent("Style", pos), styleTokOp("{", pos)}
	for _, f := range fields {
		out = append(out, styleTokIdent(f.name, pos), styleTokOp(":", pos))
		out = append(out, f.val...)
		out = append(out, styleTokOp(",", pos))
	}
	out = append(out, styleTokOp("}", pos))
	return out, true
}

// styleScalarTokens 把单个普通属性的值表达式文本翻译成 token：
//   - 纯数字字面量 → 字符串字面量（StyleValue = string）
//   - 其余 → lexExprScene（补 sig 读 ()、For item 参数、嵌套 JSX）
func styleScalarTokens(valText string, pos Pos, ctx *styleCtx) []Token {
	v := strings.TrimSpace(valText)
	if isNumericLiteral(v) {
		return []Token{styleTokString(strconv.Quote(v), pos)}
	}
	return lexExprScene(valText, pos, ctx)
}

// isNumericLiteral 判断文本是否为 Go 数字字面量（含负号、小数、指数）。
func isNumericLiteral(s string) bool {
	if s == "" {
		return false
	}
	i := 0
	if s[0] == '+' || s[0] == '-' {
		i = 1
	}
	if i >= len(s) {
		return false
	}
	digits := 0
	for ; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' {
			digits++
		} else if c != '.' && c != 'e' && c != 'E' && c != '+' && c != '-' {
			return false
		}
	}
	return digits > 0
}

// ---------- token 构造 helper ----------
//
// styleTok* 历史上独立定义，与 token.go 的 tok* 逐字段等价（均 IsGen: true）。
// 现统一委托 tok*，消除重复实现；保留独立命名使 styleobj 层调用语义清晰。

func styleTokIdent(s string, p Pos) Token { return tokIdent(s, p) }
func styleTokOp(s string, p Pos) Token    { return tokOp(s, p) }
func styleTokString(s string, p Pos) Token {
	return tokString(s, p)
}

// ---------- transition 对象形式 → CSS 简写字符串的编译期 lower ----------
//
// GX 写法：
//
//	transition: {
//	    opacity:   { duration: 300, easing: "ease" },
//	    transform: { duration: "200ms", easing: "linear" },
//	}
//
// lower 成与手写字符串写法字节一致的产物：
//
//	Transition: "opacity 300ms ease, transform 200ms linear"
//
// 设计边界（只写当前已支持的，不扩展）：
//   - 属性名走 camel→kebab，只做合法性校验，不做白名单——后端支持的属性集合较宽
//     （数值/颜色，见 docs/STYLE.md §3），白名单易漏且与字符串写法不一致。
//   - "all" 明确不支持（后端 parse_transition 里 all 被跳过），报诊断。
//   - duration：数字字面量按毫秒（300 → "300ms"）；带引号字符串原样透传（"0.4s"）。
//   - easing：仅 linear/ease/ease-in/ease-out/ease-in-out 五档，缺省 ease。
//   - 非法/未知字段报诊断并整体放弃，不产出半成品（与 styleObjToTokens 同风格）。

// transitionEasings 是 transition 对象形式接受的缓动白名单，与后端 parse_transition 对齐。
var transitionEasings = map[string]bool{
	"linear": true, "ease": true, "ease-in": true, "ease-out": true, "ease-in-out": true,
}

// transitionTopColon 在 [start,limit) 内找第一个顶层 ':'（跳过括号/方括号/花括号内部）。
func transitionTopColon(toks []Token, start, limit int) int {
	depth := 0
	for k := start; k < limit && k < len(toks); k++ {
		switch toks[k].Text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			if depth > 0 {
				depth--
			}
		case ":":
			if depth == 0 {
				return k
			}
		}
	}
	return -1
}

// transitionObjLower 把 transition 对象字面量 lower 成 CSS transition 简写字符串。
func transitionObjLower(raw string, pos Pos, ctx *styleCtx, keyPos Pos) (string, bool) {
	t := strings.TrimSpace(raw)
	if len(t) < 2 || t[0] != '{' || t[len(t)-1] != '}' {
		ctx.report("style-transition-object", keyPos, "transition 对象形式须写成 { property: { duration, easing } }")
		return "", false
	}
	inner := t[1 : len(t)-1]
	toks := New(inner).AllTokens()
	if len(toks) > 0 && toks[len(toks)-1].Kind == EOF {
		toks = toks[:len(toks)-1]
	}
	segs := splitTopLevelSegs(toks, 0, len(toks))
	var parts []string
	for _, seg := range segs {
		if nextSigIn(toks, seg[0], seg[1]) < 0 {
			continue // 尾部逗号产生的空段
		}
		colon := transitionTopColon(toks, seg[0], seg[1])
		ki := nextSigIn(toks, seg[0], colon)
		if colon < 0 || ki < 0 || (toks[ki].Kind != Ident && toks[ki].Kind != String) {
			ctx.report("style-transition-object", keyPos, "transition 对象项须写成 property: { duration, easing }")
			return "", false
		}
		prop := toks[ki].Text
		if u, err := strconv.Unquote(prop); err == nil {
			prop = u
		}
		prop = styleKeyCamelToKebab(strings.TrimSpace(prop))
		if prop == "" {
			ctx.report("style-transition-object", keyPos, "transition 属性名不能为空")
			return "", false
		}
		if prop == "all" {
			ctx.report("style-transition-object", keyPos, "transition 暂不支持 all，请写出具体属性名")
			return "", false
		}
		valFrom := nextSigIn(toks, colon+1, seg[1])
		if valFrom < 0 {
			ctx.report("style-transition-object", keyPos, "transition 属性 "+prop+" 缺少配置对象")
			return "", false
		}
		dur, eas, ok := transitionSpecLower(exprText(toks, valFrom, seg[1]), prop, ctx, keyPos)
		if !ok {
			return "", false
		}
		parts = append(parts, prop+" "+dur+" "+eas)
	}
	if len(parts) == 0 {
		ctx.report("style-transition-object", keyPos, "transition 对象至少须有一个属性项")
		return "", false
	}
	return strings.Join(parts, ", "), true
}

// transitionSpecLower 解析单个属性的 { duration, easing } 配置对象，返回 (duration, easing)。
func transitionSpecLower(raw, prop string, ctx *styleCtx, keyPos Pos) (string, string, bool) {
	t := strings.TrimSpace(raw)
	if len(t) < 2 || t[0] != '{' || t[len(t)-1] != '}' {
		ctx.report("style-transition-object", keyPos, "transition."+prop+" 的配置须为 { duration, easing } 对象")
		return "", "", false
	}
	inner := t[1 : len(t)-1]
	toks := New(inner).AllTokens()
	if len(toks) > 0 && toks[len(toks)-1].Kind == EOF {
		toks = toks[:len(toks)-1]
	}
	segs := splitTopLevelSegs(toks, 0, len(toks))
	var dur, eas string
	for _, seg := range segs {
		if nextSigIn(toks, seg[0], seg[1]) < 0 {
			continue
		}
		colon := transitionTopColon(toks, seg[0], seg[1])
		ki, vi := nextSigIn(toks, seg[0], colon), nextSigIn(toks, colon+1, seg[1])
		if colon < 0 || ki < 0 || vi < 0 {
			ctx.report("style-transition-field", keyPos, "transition."+prop+" 配置项须写成 key: value")
			return "", "", false
		}
		key := toks[ki].Text
		if u, err := strconv.Unquote(key); err == nil {
			key = u
		}
		key = strings.ToLower(strings.TrimSpace(key))
		val := exprText(toks, vi, seg[1])
		switch key {
		case "duration":
			if dur == "" {
				d, ok := transitionDuration(val)
				if !ok {
					ctx.report("style-transition-field", keyPos, "transition."+prop+" 的 duration 须为正数（毫秒）或时长字符串（如 \"0.4s\"）")
					return "", "", false
				}
				dur = d
			}
		case "easing":
			if eas == "" {
				e, ok := transitionEasing(val)
				if !ok {
					ctx.report("style-transition-field", keyPos, "transition."+prop+" 的 easing 仅支持 linear/ease/ease-in/ease-out/ease-in-out")
					return "", "", false
				}
				eas = e
			}
		default:
			ctx.report("style-transition-field", keyPos, "transition."+prop+" 未知字段 "+key+"（仅支持 duration/easing）")
			return "", "", false
		}
	}
	if dur == "" {
		ctx.report("style-transition-field", keyPos, "transition."+prop+" 缺少 duration")
		return "", "", false
	}
	if eas == "" {
		eas = "ease" // 与 CSS transition 缺省一致
	}
	return dur, eas, true
}

// transitionDuration 把 duration 值转成 CSS 时长字符串：数字字面量按毫秒，字符串原样透传。
func transitionDuration(val string) (string, bool) {
	v := strings.TrimSpace(val)
	if isNumericLiteral(v) {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f <= 0 {
			return "", false
		}
		return strconv.FormatFloat(f, 'g', -1, 64) + "ms", true
	}
	if u, err := strconv.Unquote(v); err == nil {
		if strings.TrimSpace(u) != "" {
			return u, true
		}
	}
	return "", false
}

// transitionEasing 把 easing 值转成五档白名单之一。
func transitionEasing(val string) (string, bool) {
	v := strings.TrimSpace(val)
	if u, err := strconv.Unquote(v); err == nil {
		v = u
	}
	v = strings.ToLower(strings.TrimSpace(v))
	if transitionEasings[v] {
		return v, true
	}
	return "", false
}

// ---------- animation 静态结构 → &scene.AnimationStyle{...} 的编译期 lower ----------
//
// GX 写法（对象，含内嵌关键帧）：
//
//	animation: { duration: 1000, iterations: -1, keyframes: [
//	    { offset: 0, props: { opacity: 0, transform: "translateX(-100%)" } },
//	    { offset: 1, props: { opacity: 1 } },
//	] }
//
// 编译成静态字面量（字段编译期校验，拼错即报错）：
//
//	Animation: &scene.AnimationStyle{
//	    Duration: "1000ms", Iterations: "infinite",
//	    Keyframes: []scene.Keyframe{
//	        {Offset:"0", Props: scene.Style{Opacity:"0", Transform:"translateX(-100%)"}},
//	        ...
//	    },
//	}
//
// 字符串简写写法 "blink 1.06s infinite" 也 lower 成同结构（Name/Duration/Iterations），
// 两种写法产出等价。后端 Props() 展平成字符串协议，ABI 零改动。

// animationObjTokens 把 animation 对象字面量 lower 成 &scene.AnimationStyle{...} token 序列。
func animationObjTokens(raw string, pos Pos, ctx *styleCtx, keyPos Pos) ([]Token, bool) {
	t := strings.TrimSpace(raw)
	if len(t) < 2 || t[0] != '{' || t[len(t)-1] != '}' {
		ctx.report("style-animation-object", keyPos, "animation 须写成对象或简写字符串")
		return nil, false
	}
	inner := t[1 : len(t)-1]
	toks := New(inner).AllTokens()
	if len(toks) > 0 && toks[len(toks)-1].Kind == EOF {
		toks = toks[:len(toks)-1]
	}
	segs := splitTopLevelSegs(toks, 0, len(toks))
	var name, dur, iter string
	var keyframesToks []Token
	hasKeyframes := false
	for _, seg := range segs {
		if nextSigIn(toks, seg[0], seg[1]) < 0 {
			continue
		}
		colon := transitionTopColon(toks, seg[0], seg[1])
		ki, vi := nextSigIn(toks, seg[0], colon), nextSigIn(toks, colon+1, seg[1])
		if colon < 0 || ki < 0 || vi < 0 {
			ctx.report("style-animation-field", keyPos, "animation 配置项须写成 key: value")
			return nil, false
		}
		key := toks[ki].Text
		if u, err := strconv.Unquote(key); err == nil {
			key = u
		}
		key = strings.ToLower(strings.TrimSpace(key))
		val := exprText(toks, vi, seg[1])
		switch key {
		case "name":
			v, ok := unquoteIdent(val)
			if !ok {
				ctx.report("style-animation-field", keyPos, "animation 的 name 须为字符串")
				return nil, false
			}
			name = v
		case "duration":
			d, ok := transitionDuration(val)
			if !ok {
				ctx.report("style-animation-field", keyPos, "animation 的 duration 须为正时长（如 1000 或 \"1s\"）")
				return nil, false
			}
			dur = d
		case "iterations":
			i, ok := animationIterations(val)
			if !ok {
				ctx.report("style-animation-field", keyPos, "animation 的 iterations 须为 -1/infinite 或正整数")
				return nil, false
			}
			iter = i
		case "keyframes":
			kfs, ok := keyframeArrayTokens(val, pos, ctx, keyPos)
			if !ok {
				return nil, false
			}
			keyframesToks = kfs
			hasKeyframes = true
		default:
			ctx.report("style-animation-field", keyPos, "animation 未知字段 "+key+"（仅 name/duration/iterations/keyframes）")
			return nil, false
		}
	}
	if name == "" && !hasKeyframes {
		ctx.report("style-animation-field", keyPos, "animation 缺少 name（自定义关键帧动画可省略）")
		return nil, false
	}
	if dur == "" {
		ctx.report("style-animation-field", keyPos, "animation 缺少 duration")
		return nil, false
	}
	if iter == "" {
		iter = "infinite"
	}
	return buildAnimationStyleTokens(name, dur, iter, keyframesToks, pos), true
}

// animationStringTokens 把字符串简写 "blink 1.06s infinite" lower 成静态结构字面量。
func animationStringTokens(raw string, pos Pos, ctx *styleCtx, keyPos Pos) ([]Token, bool) {
	v := strings.TrimSpace(raw)
	if u, err := strconv.Unquote(v); err == nil {
		v = u
	}
	fields := strings.Fields(strings.ToLower(v))
	if len(fields) == 0 {
		ctx.report("style-animation-string", keyPos, "animation 简写串不能为空")
		return nil, false
	}
	name := fields[0]
	var dur, iter string
	var ints []string
	for _, tok := range fields[1:] {
		if tok == "infinite" {
			iter = "infinite"
			continue
		}
		// 带 s/ms 后缀的是时长（字符串已被整串 unquote）。
		if strings.HasSuffix(tok, "ms") || strings.HasSuffix(tok, "s") {
			unit := strings.TrimSuffix(strings.TrimSuffix(tok, "ms"), "s")
			if _, err := strconv.ParseFloat(unit, 64); err == nil {
				if dur == "" {
					dur = tok
				}
				continue
			}
		}
		// 纯整数先暂存：dur 已有则当迭代次数，否则兜底为时长。
		if _, err := strconv.Atoi(tok); err == nil {
			ints = append(ints, tok)
		}
	}
	for _, it := range ints {
		if dur == "" {
			dur = it
		} else if iter == "" {
			iter = it
		}
	}
	if dur == "" {
		ctx.report("style-animation-string", keyPos, "animation 简写串缺少时长")
		return nil, false
	}
	return buildAnimationStyleTokens(name, dur, iter, nil, pos), true
}

// buildAnimationStyleTokens 组装 &scene.AnimationStyle{...} token 序列。
func buildAnimationStyleTokens(name, dur, iter string, keyframesToks []Token, pos Pos) []Token {
	out := []Token{
		styleTokOp("&", pos), styleTokIdent("scene", pos), styleTokOp(".", pos),
		styleTokIdent("AnimationStyle", pos), styleTokOp("{", pos),
	}
	addField := func(field, val string) {
		out = append(out, styleTokIdent(field, pos), styleTokOp(":", pos), styleTokString(strconv.Quote(val), pos), styleTokOp(",", pos))
	}
	if name != "" {
		addField("Name", name)
	}
	addField("Duration", dur)
	addField("Iterations", iter)
	if len(keyframesToks) > 0 {
		out = append(out, styleTokIdent("Keyframes", pos), styleTokOp(":", pos))
		out = append(out, keyframesToks...)
		out = append(out, styleTokOp(",", pos))
	}
	out = append(out, styleTokOp("}", pos))
	return out
}

// keyframeArrayTokens 把 keyframes 数组字面量 lower 成 []scene.Keyframe{...}。
func keyframeArrayTokens(raw string, pos Pos, ctx *styleCtx, keyPos Pos) ([]Token, bool) {
	t := strings.TrimSpace(raw)
	if len(t) < 2 || t[0] != '[' || t[len(t)-1] != ']' {
		ctx.report("style-animation-keyframes", keyPos, "keyframes 须写成数组 [{ offset, props }, ...]")
		return nil, false
	}
	inner := t[1 : len(t)-1]
	toks := New(inner).AllTokens()
	if len(toks) > 0 && toks[len(toks)-1].Kind == EOF {
		toks = toks[:len(toks)-1]
	}
	segs := splitTopLevelSegs(toks, 0, len(toks))
	out := []Token{styleTokIdent("[]", pos), styleTokIdent("scene", pos), styleTokOp(".", pos),
		styleTokIdent("Keyframe", pos), styleTokOp("{", pos)}
	count := 0
	for _, seg := range segs {
		if nextSigIn(toks, seg[0], seg[1]) < 0 {
			continue
		}
		// 每个元素须是 { ... } 对象。
		objText := exprText(toks, seg[0], seg[1])
		objToks, ok := keyframeObjTokens(objText, pos, ctx, keyPos)
		if !ok {
			return nil, false
		}
		out = append(out, objToks...)
		out = append(out, styleTokOp(",", pos))
		count++
	}
	if count == 0 {
		ctx.report("style-animation-keyframes", keyPos, "keyframes 数组不能为空")
		return nil, false
	}
	out = append(out, styleTokOp("}", pos))
	return out, true
}

// keyframeObjTokens 把单个关键帧 { offset, props } lower 成 scene.Keyframe{...}。
func keyframeObjTokens(raw string, pos Pos, ctx *styleCtx, keyPos Pos) ([]Token, bool) {
	t := strings.TrimSpace(raw)
	if len(t) < 2 || t[0] != '{' || t[len(t)-1] != '}' {
		ctx.report("style-animation-keyframes", keyPos, "关键帧须写成 { offset, props } 对象")
		return nil, false
	}
	inner := t[1 : len(t)-1]
	toks := New(inner).AllTokens()
	if len(toks) > 0 && toks[len(toks)-1].Kind == EOF {
		toks = toks[:len(toks)-1]
	}
	segs := splitTopLevelSegs(toks, 0, len(toks))
	var offset string
	var propsToks []Token
	hasProps := false
	for _, seg := range segs {
		if nextSigIn(toks, seg[0], seg[1]) < 0 {
			continue
		}
		colon := transitionTopColon(toks, seg[0], seg[1])
		ki, vi := nextSigIn(toks, seg[0], colon), nextSigIn(toks, colon+1, seg[1])
		if colon < 0 || ki < 0 || vi < 0 {
			ctx.report("style-animation-keyframes", keyPos, "关键帧配置项须写成 key: value")
			return nil, false
		}
		key := toks[ki].Text
		if u, err := strconv.Unquote(key); err == nil {
			key = u
		}
		key = strings.ToLower(strings.TrimSpace(key))
		valText := exprText(toks, vi, seg[1])
		switch key {
		case "offset":
			v := strings.TrimSpace(valText)
			if u, err := strconv.Unquote(v); err == nil {
				v = u
			}
			if isNumericLiteral(v) {
				offset = v
			} else {
				ctx.report("style-animation-keyframes", keyPos, "offset 须为 0..1 数字或 \"0%\" 形式字符串")
				return nil, false
			}
		case "props":
			if !isObjectLitText(valText) {
				ctx.report("style-animation-keyframes", keyPos, "props 须是样式对象")
				return nil, false
			}
			sub, ok := styleObjToTokens(valText, pos, ctx)
			if !ok {
				return nil, false
			}
			propsToks = sub
			hasProps = true
		default:
			ctx.report("style-animation-keyframes", keyPos, "关键帧未知字段 "+key+"（仅 offset/props）")
			return nil, false
		}
	}
	if offset == "" {
		ctx.report("style-animation-keyframes", keyPos, "关键帧缺少 offset")
		return nil, false
	}
	out := []Token{styleTokIdent("scene", pos), styleTokOp(".", pos), styleTokIdent("Keyframe", pos), styleTokOp("{", pos),
		styleTokIdent("Offset", pos), styleTokOp(":", pos), styleTokString(strconv.Quote(offset), pos), styleTokOp(",", pos)}
	if hasProps {
		out = append(out, styleTokIdent("Props", pos), styleTokOp(":", pos))
		out = append(out, propsToks...)
		out = append(out, styleTokOp(",", pos))
	}
	out = append(out, styleTokOp("}", pos))
	return out, true
}

// unquoteIdent 取标识符/字符串字面量的纯文本。
func unquoteIdent(val string) (string, bool) {
	v := strings.TrimSpace(val)
	if u, err := strconv.Unquote(v); err == nil {
		v = u
	}
	v = strings.TrimSpace(v)
	return v, v != ""
}

// animationIterations 把迭代次数转成协议文本：-1/infinite → "infinite"，正整数 → 数字。
func animationIterations(val string) (string, bool) {
	v := strings.TrimSpace(val)
	if u, err := strconv.Unquote(v); err == nil {
		v = u
	}
	v = strings.ToLower(strings.TrimSpace(v))
	if v == "infinite" || v == "-1" {
		return "infinite", true
	}
	if isNumericLiteral(v) {
		f, err := strconv.ParseFloat(v, 64)
		if err == nil && f > 0 && f == float64(int64(f)) {
			return strconv.FormatInt(int64(f), 10), true
		}
	}
	return "", false
}

// LowerStyleObj 把 JSX style={{...}} 对象字面量文本降级成 <typeName>{...} 的 Go 表达式。
// typeName 为空用 scene.Style。ok=false 表示不是可识别对象字面量。
func LowerStyleObj(raw, typeName string) (text string, ok bool) {
	ctx := &styleCtx{}
	toks, ok := styleObjToTokens(raw, Pos{}, ctx)
	if !ok {
		return "", false
	}
	var b []byte
	for _, t := range toks {
		if t.Kind == EOF {
			continue
		}
		b = append(b, t.Text...)
	}
	out := string(b)
	if typeName != "" && typeName != "scene.Style" {
		out = strings.ReplaceAll(out, "scene.Style", typeName)
	}
	return out, true
}
