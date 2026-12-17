// format.go —— GX 源码排版（Format）与 JSX 文本规范化（NormalizeText）。
//
// JSX 语法解析已统一到 jsx_parser.go 的 jsxParser，本文件只消费公共语法 AST
// （JSXNode 等）做空白重排，不承载语法规则。文本规范化是 scene 与格式化共用的
// 唯一权威；compiler 投影层亦复用 NormalizeText。
package syntaxapi

import (
	"strconv"
	"strings"
)

// ---------------- JSX 文本 / 字面量规范化（scene 与解析共用） ----------------

func normalizeStringLit(raw string) string {
	if raw == "" {
		return strconv.Quote("")
	}
	switch raw[0] {
	case '"':
		if v, err := strconv.Unquote(raw); err == nil {
			return strconv.Quote(v)
		}
	case '`':
		if len(raw) >= 2 {
			return strconv.Quote(raw[1 : len(raw)-1])
		}
	case '\'':
		if len(raw) >= 2 {
			return strconv.Quote(raw[1 : len(raw)-1])
		}
	}
	return strconv.Quote(raw)
}

// NormalizeText 是 JSX 文本规范化的唯一权威：多行纯空白丢弃、多行文本 TrimSpace、
// 单行文本原样保留。compiler 侧与格式化器（jsxFormatText）均复用本实现。
func NormalizeText(s string) string {
	multiline := strings.ContainsAny(s, "\n\r")
	if multiline && strings.TrimSpace(s) == "" {
		return ""
	}
	if multiline {
		return strings.TrimSpace(s)
	}
	return s
}

// normalizeText 保留为包内别名，避免改动历史调用点。
func normalizeText(s string) string { return NormalizeText(s) }

// ==== Format: GX 源码排版(从 pkg/syntax/format.go 迁入) ====

// Format 格式化 GX 源码：JSX 区域按统一规则重排，Go 片段做缩进与空白规范化。
//
// GX 源码 = Go 语法 + 内嵌 JSX 表达式。这里做两件事：
//
//  1. JSX token：用与编译器同一个 jsxParser 解析后按统一规则重排：
//     - 属性列表过长时逐行排列，闭合 '>' 独占一行；
//     - 子元素逐行缩进，短元素（仅一个文本/插值子节点且宽度允许）保持单行；
//     - if/else 条件分支按 Go 风格缩进；
//     - lambda 内的 JSX（For 的 `{(t) => <span>…</span>}`）递归格式化；
//     - 多行纯空白文本（排版缩进）丢弃，非空文本折叠规则与 normalizeText 一致。
//  2. Go 片段：按花括号层级规范化行首缩进，行内连续空白合并为单个空格。
//     缩进基准用层级而非 token 列号，避免 `return <div>` 把子节点推到列 12 之后。
//
// 格式化只重排空白，不改任何实质 token 的文本与顺序，也不增删换行，因此：
//   - 语义不变（格式化前后编译产物的有效 token 序列一致）；
//   - 幂等（同一源码格式化两次结果相同）；
//   - GX 语法糖（pub / sig / => / 对象字面量 / is 守卫等）原文保留。
//
// 注意：这里只做「保序的空白规范化」而非完整 gofmt——完整 gofmt 会解析 Go
// AST，而 GX 含 JSX/语法糖不是合法 Go，无法直接套用。纯 Go 源码请用 gxcore.FormatGo。
func Format(src string) string {
	toks := New(src).AllTokens()

	// 对齐 go 格式化（gofmt）：Go 片段用源码偏移原样拷贝，一个字符都不改——
	// 行首缩进、tab、struct 字段列对齐、switch/case、注释、续行全部交给 gofmt。
	// formatter 只做一件事：把内嵌的 JSX token 替换成按统一规则重排的 JSX。
	// 这样既拿到 Prettier 风格 JSX，又绝不动 Go 排版（历史实现用简单花括号
	// depth 重算 Go 缩进/合并行内空白，既违背 gofmt 又改坏注释对齐）。
	var b strings.Builder
	b.Grow(len(src))
	cursor := 0 // src 中已原样拷贝到的位置
	depth := 0  // 花括号块层级，仅用于 JSX 内部缩进基准（每级 4 空格）

	for _, t := range toks {
		if t.Kind == EOF {
			break
		}
		// 花括号进出只由独立 operator token 体现；JSX 内部的花括号属于 JSX
		// token 原文，不计入 depth，故这里统计的是 JSX 所在的 Go 块层级。
		if t.Kind == Operator {
			if t.Text == "{" {
				depth++
			} else if t.Text == "}" && depth > 0 {
				depth--
			}
		}
		if t.Kind != JSX {
			continue
		}
		start := t.Pos.Offset
		if start < cursor || start > len(src) {
			continue // 位置异常：跳过，保守保留原文
		}
		// JSX 之前的 Go 源码（含缩进/空白/对齐）原样拷贝。
		b.WriteString(src[cursor:start])

		// JSX 内部用 depth 作为缩进基准，保持既有的 Prettier 观感（每级 4 空格）。
		p := newJSXParser(t.Text, NoPos)
		n := p.parseElement()
		if n == nil {
			b.WriteString(t.Text)
		} else {
			writeJSXNode(&b, n, depth*jsxFormatStep)
		}
		cursor = start + len(t.Text)
	}
	// 末尾剩余 Go 源码原样拷贝。
	b.WriteString(src[cursor:])
	return b.String()
}

const (
	jsxFormatWidth = 100 // 单行最大宽度（含前导缩进）
	jsxFormatStep  = 4   // 每级缩进空格
)

func jsxSpaces(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat(" ", n)
}

// writeJSXNode 打印一个元素。调用方保证当前输出位置已位于该元素的起始列
// （行首缩进已写，或 `return ` 已写），因此第一行不额外补缩进；内部换行以
// indent 为基准。
func writeJSXNode(b *strings.Builder, n *JSXNode, indent int) {
	attrs := make([]string, len(n.Attrs))
	for i, a := range n.Attrs {
		attrs[i] = jsxFormatAttr(a, indent+jsxFormatStep)
	}
	openOne := "<" + n.Name
	for _, a := range attrs {
		openOne += " " + a
	}
	openOne += ">"

	// 空元素（含 <br/>）：自闭合，属性过长则逐行。
	if len(n.Children) == 0 {
		jsxWriteOpenTag(b, n.Name, attrs, indent, true, openOne)
		return
	}

	// 短元素：仅文本/插值子节点、无换行、总宽允许 → 单行。
	single := true
	width := indent + len(openOne) + len("</"+n.Name+">")
	for _, c := range n.Children {
		if c.Kind == JSXChildElement || c.Kind == JSXChildCond || strings.ContainsAny(c.Text, "\n\r") {
			single = false
			break
		}
		width += len(jsxFormatChildOneLine(c))
	}
	if width > jsxFormatWidth {
		single = false
	}
	if single {
		b.WriteString(openOne)
		for _, c := range n.Children {
			b.WriteString(jsxFormatChildOneLine(c))
		}
		b.WriteString("</" + n.Name + ">")
		return
	}

	jsxWriteOpenTag(b, n.Name, attrs, indent, false, openOne)
	for i := 0; i < len(n.Children); {
		c := n.Children[i]
		// 排版缩进产生的纯空白文本节点丢弃，避免留下只有空格的空行。
		if c.Kind == JSXChildText && jsxFormatText(c.Text) == "" {
			i++
			continue
		}
		b.WriteString("\n")
		if c.Kind == JSXChildText || c.Kind == JSXChildExpr {
			// 连续的文本/插值合并为一行（如 `Hello, {name}!`），
			// 既不改变语义，又避免每个词独占一行。
			j, line := i, ""
			for j < len(n.Children) {
				nc := n.Children[j]
				if nc.Kind != JSXChildText && nc.Kind != JSXChildExpr {
					break
				}
				piece := jsxFormatChildOneLine(nc)
				if strings.ContainsAny(piece, "\n\r") ||
					line != "" && indent+jsxFormatStep+len(line)+len(piece) > jsxFormatWidth {
					break
				}
				line += piece
				j++
			}
			if j > i {
				b.WriteString(jsxSpaces(indent + jsxFormatStep))
				b.WriteString(line)
				i = j
				continue
			}
			// j == i：首个子节点自身就无法并入一行（单行结果含换行，或
			// 超过 jsxFormatWidth）。此时 line 为空且 j 未推进；若直接
			// i = j 会原地打转，反复解析同一个插值表达式直到耗尽内存。
			// 落到下面走 jsxWriteChild 分支，由它输出该子节点并推进 i。
		}
		jsxWriteChild(b, c, indent+jsxFormatStep)
		i++
	}
	b.WriteString("\n")
	b.WriteString(jsxSpaces(indent))
	b.WriteString("</" + n.Name + ">")
}

// jsxWriteOpenTag 打印开始标签。对齐 Prettier JSX 自闭合风格：单行用 ` />`
// （斜杠前有空格），属性折行时 `>` / `/>` 独占一行（缩进已含，不再补前导空格）。
func jsxWriteOpenTag(b *strings.Builder, name string, attrs []string, indent int, selfClosing bool, openOne string) {
	if len(attrs) == 0 || indent+len(openOne) <= jsxFormatWidth {
		if selfClosing {
			// openOne 以 '>' 结尾，去掉它换成 ` />`。
			b.WriteString(openOne[:len(openOne)-1])
			b.WriteString(" />")
		} else {
			b.WriteString(openOne)
		}
		return
	}
	b.WriteString("<" + name)
	for _, a := range attrs {
		b.WriteString("\n")
		b.WriteString(jsxSpaces(indent + jsxFormatStep))
		b.WriteString(a)
	}
	b.WriteString("\n")
	b.WriteString(jsxSpaces(indent))
	if selfClosing {
		b.WriteString("/>")
	} else {
		b.WriteString(">")
	}
}

func jsxFormatAttr(a JSXAttr, indent int) string {
	// 可选属性 `name?={expr}`（OpOptAttr）：? 必须保留，否则降级成普通
	// OpDynAttr，空值也会写入属性，语义改变。格式化器早期版本漏写 ?，
	// 全仓重排时会静默改坏 12 个文件的可选属性语义。
	mark := ""
	if a.Optional {
		mark = "?"
	}
	switch a.Kind {
	case JSXAttrBool:
		return a.Name + mark
	case JSXAttrString:
		return a.Name + mark + "=" + a.Value
	case JSXAttrExpr:
		v := jsxFormatExpr(a.Value, indent)
		return a.Name + mark + "={" + jsxReindentExpr(v, indent) + "}"
	}
	return a.Name + mark
}

// jsxReindentExpr 把多行插值表达式（典型是 style={{...}} 对象字面量）的内部
// 缩进按属性的新列号重排：首行保持，后续行以 propIndent 为基准，保留相对层级。
// 单行表达式原样返回。这样属性被拆到新行后，对象内部不会沿用旧的缩进列。
func jsxReindentExpr(expr string, propIndent int) string {
	if !strings.ContainsAny(expr, "\n\r") {
		return expr
	}
	lines := strings.Split(strings.ReplaceAll(expr, "\r\n", "\n"), "\n")
	const big = 1 << 30
	minIndent := big
	for i := 1; i < len(lines); i++ {
		trimmed := strings.TrimLeft(lines[i], " \t")
		if trimmed == "" {
			continue
		}
		lead := len(lines[i]) - len(trimmed)
		if lead < minIndent {
			minIndent = lead
		}
	}
	if minIndent == big {
		minIndent = 0
	}
	var b strings.Builder
	b.WriteString(lines[0])
	for i := 1; i < len(lines); i++ {
		trimmed := strings.TrimLeft(lines[i], " \t")
		b.WriteString("\n")
		if trimmed == "" {
			continue
		}
		lead := len(lines[i]) - len(trimmed)
		rel := lead - minIndent
		if rel < 0 {
			rel = 0
		}
		b.WriteString(jsxSpaces(propIndent + rel))
		b.WriteString(trimmed)
	}
	return b.String()
}

func jsxFormatChildOneLine(c JSXChild) string {
	switch c.Kind {
	case JSXChildText:
		return jsxFormatText(c.Text)
	case JSXChildExpr:
		return "{" + jsxFormatExpr(c.Text, 0) + "}"
	}
	return ""
}

func jsxWriteChild(b *strings.Builder, c JSXChild, indent int) {
	b.WriteString(jsxSpaces(indent))
	switch c.Kind {
	case JSXChildElement:
		writeJSXNode(b, c.Node, indent)
	case JSXChildExpr:
		b.WriteString("{")
		b.WriteString(jsxFormatExpr(c.Text, indent))
		b.WriteString("}")
	case JSXChildText:
		b.WriteString(jsxFormatText(c.Text))
	case JSXChildCond:
		jsxWriteCond(b, c.Cond, indent)
	}
}

// jsxWriteCond 按 Go 风格打印 if / else if / else。首行缩进由调用方写好，
// 后续分支与首行 `if` 对齐（`} else {`）。
func jsxWriteCond(b *strings.Builder, c *JSXCond, indent int) {
	if c == nil {
		return
	}
	for i, br := range c.Branches {
		if i > 0 {
			b.WriteString(" ")
		}
		switch {
		case i == 0:
			b.WriteString("if " + br.Test + " {")
		case br.Test == "":
			b.WriteString("else {")
		default:
			b.WriteString("else if " + br.Test + " {")
		}
		for _, ch := range br.Children {
			b.WriteString("\n")
			jsxWriteChild(b, ch, indent+jsxFormatStep)
		}
		b.WriteString("\n")
		b.WriteString(jsxSpaces(indent))
		b.WriteString("}")
	}
}

// jsxFormatText 复用 NormalizeText 的折叠语义：多行纯空白丢弃，多行文本只
// 去首尾空白（内部换行与缩进原样保留，避免改变编译产物）。
func jsxFormatText(s string) string { return NormalizeText(s) }

// jsxFormatExpr 格式化插值表达式：整体是一个 JSX、或 lambda 的 `=>` 后是
// 一个 JSX 时递归排版；其余表达式走 jsxSpacedExpr 做 token 级空白规范化
// （箭头/对象字面量/逗号间距对齐 Prettier），不改任何 token 文本与顺序。
func jsxFormatExpr(expr string, indent int) string {
	s := strings.TrimSpace(expr)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "<") {
		if n, ok := jsxSingleExpr(s); ok {
			var b strings.Builder
			writeJSXNode(&b, n, indent)
			return b.String()
		}
	}
	if i := strings.Index(s, "=>"); i >= 0 {
		rest := strings.TrimSpace(s[i+2:])
		if strings.HasPrefix(rest, "<") {
			if n, ok := jsxSingleExpr(rest); ok {
				var b strings.Builder
				b.WriteString(jsxSpacedExpr(strings.TrimSpace(s[:i])))
				b.WriteString(" => ")
				writeJSXNode(&b, n, indent)
				return b.String()
			}
		}
	}
	// 多行表达式原样保留：token 级空白规范化只处理单行，避免改动多行 Go 代码的
	// 换行结构（真实 GX 源码里插值表达式均为单行）。
	if strings.ContainsAny(expr, "\n\r") {
		return expr
	}
	return jsxSpacedExpr(expr)
}

// jsxSpacedExpr 对单行 Go 插值表达式做 token 级空白规范化，对齐 Prettier JSX
// 表达式的观感，同时严格保持 token 文本与顺序不变（故语义不变）。只改以下模式，
// 其余 token 间的空白沿用源码（连续空白规范化为单个空格）：
//   - 箭头 `=>` / 短声明 `:=`：两侧各留一个空格——`()=>foo()` → `() => foo()`，`x:=1` → `x := 1`
//   - 逗号 `,`：前无空格、后一个空格——`foo(1,2)` → `foo(1, 2)`
//   - 复合字面量 `{k:v}`：`{` 后 / `}` 前留空格，键值冒号后留空格——
//     `{bg:"#fff",color:X}` → `{ bg: "#fff", color: X }`；空 `{}` 不加空格
//   - Go 函数/方法字面量：`)` 与 `{` 之间留一个空格——`func(){}` → `func() {}`
//
// 安全性：用与编译器同源的词法器切 token；字符串/模板/rune/注释/嵌套 JSX 都是
// 原子 token，内部（如 "a=>b"）不受影响。冒号是否属复合字面量靠花括号深度判断，
// 方括号内的切片冒号（`a[1:3]`）与 `:=` 均不触发。多行表达式由调用方原样保留。
func jsxSpacedExpr(expr string) string {
	toks := New(expr).AllTokens()
	// 切出有效 token，并记录每个 token 前源码里是否有空白（gap）。
	type item struct {
		t   Token
		gap bool
	}
	items := make([]item, 0, len(toks))
	gap := false
	for _, t := range toks {
		if t.Kind == EOF {
			break
		}
		if t.Kind == Space || t.Kind == Newline {
			gap = true
			continue
		}
		items = append(items, item{t, gap})
		gap = false
	}

	var b strings.Builder
	b.Grow(len(expr) + 8)
	brace, bracket := 0, 0

	for i, it := range items {
		txt := it.t.Text
		if i > 0 {
			prev := items[i-1].t
			inLit := brace > 0 && bracket == 0
			space := it.gap // 默认沿用源码空白
			switch {
			case txt == "=>" || prev.Text == "=>" || txt == ":=" || prev.Text == ":=":
				space = true
			case txt == ",":
				space = false
			case prev.Text == ",":
				space = true
			case txt == "}" && prev.Text == "{":
				space = false // 空字面量 {}
			case txt == "}":
				space = true
			case prev.Text == "{":
				space = true
			case txt == "{" && prev.Text == ")":
				space = true // func(...) {...}
			case inLit && txt == ":":
				space = false
			case inLit && prev.Text == ":":
				space = true
			}
			if space {
				b.WriteString(" ")
			}
		}
		b.WriteString(txt)
		switch txt {
		case "{":
			brace++
		case "}":
			if brace > 0 {
				brace--
			}
		case "[":
			bracket++
		case "]":
			if bracket > 0 {
				bracket--
			}
		}
	}
	return b.String()
}

// jsxSingleExpr 判断 s 是否是「恰好一个 JSX 元素」，是则返回解析树。
func jsxSingleExpr(s string) (*JSXNode, bool) {
	toks := New(s).AllTokens()
	if len(toks) == 2 && toks[0].Kind == JSX {
		return newJSXParser(toks[0].Text, NoPos).parseElement(), true
	}
	return nil, false
}
