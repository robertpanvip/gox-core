// Package syntaxapi 的词法器实现。
//
// 本文件从 pkg/syntax 迁入：Lexer / New / AllTokens / scanUnterminated，
// 以及 Lexer 侧的全部 JSX 原文扫描方法（原 pkg/syntax/jsx.go 前半段）。
// 词法器只依赖本包的 Pos / Token / Kind / GXDiagnostic / AppendDiag，
// 是自包含的数据流生产者，不依赖 token 管线的任何 desugar 逻辑。
//
// 阶段 C 迁入后，compiler / gxcore 的生产调用点改指本包；pkg/syntax 保留
// 同名副本直到阶段 F 物理删除，期间两版逐字节等价（对拍测试锁定）。
package syntaxapi

import "strings"

// Lexer 把 GX 源码切成 token 流。空白/换行/注释保留为 token，
// 使未被转换层改写的部分能原样出现在输出中（可读 + 精确 sourcemap）。
type Lexer struct {
	src  string
	i    int
	line int
	col  int

	// prev 记录上一个「有意义」token 的文本，用于区分 JSX 的 '<' 与小于号。
	prev string
}

func New(src string) *Lexer {
	return &Lexer{src: src, line: 1, col: 1}
}

func (l *Lexer) eof() bool { return l.i >= len(l.src) }

func (l *Lexer) peek() byte {
	if l.eof() {
		return 0
	}
	return l.src[l.i]
}

func (l *Lexer) peekAt(n int) byte {
	j := l.i + n
	if j >= len(l.src) {
		return 0
	}
	return l.src[j]
}

func isIdentStart(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || c >= '0' && c <= '9'
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isHSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\v' || c == '\f' }

// advance 消费一个字节并维护 1 基行/列。\r\n 视为一个换行。
func (l *Lexer) advance() byte {
	c := l.src[l.i]
	if c == '\r' {
		l.i++
		if l.i < len(l.src) && l.src[l.i] == '\n' {
			l.i++
		}
		l.line++
		l.col = 1
		return '\n'
	}
	l.i++
	if c == '\n' {
		l.line++
		l.col = 1
	} else {
		l.col++
	}
	return c
}

func (l *Lexer) pos() Pos { return Pos{Offset: l.i, Line: l.line, Col: l.col} }

// prevCanEndExpr 判断上一个 token 是否为一个表达式的结尾（用于 '<' 消歧）。
func (l *Lexer) prevCanEndExpr() bool {
	if l.prev == "" {
		return false
	}
	// 这些前缀后面期待表达式，允许 '<' 作为 JSX 起始
	switch l.prev {
	case "return", "=", "(", ",", ":", "{", ";", "=>", "!":
		return false
	}
	switch l.prev {
	case ")", "]", "}":
		return true
	}
	c := l.prev[0]
	return isIdentStart(c) || isDigit(c) || c == '"' || c == '`' || c == '\''
}

// 多字符运算符，按长度降序匹配。
var multiOps = []string{
	"&^=", "<<=", ">>=", "...",
	":=", "==", "!=", "<=", ">=", "&&", "||", "=>", "<-", "++", "--",
	"+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "<<", ">>", "&^",
}

// AllTokens 返回完整 token 流（末尾含 EOF）。
func (l *Lexer) AllTokens() []Token {
	var out []Token
	for !l.eof() {
		out = append(out, l.next())
	}
	out = append(out, Token{Kind: EOF, Text: "", Pos: l.pos()})
	return out
}

// ScanUnterminated 在词法层预扫描源码，报告未闭合的块注释与字符串字面量。
//
// 背景：Lexer.AllTokens 遇到未闭合的 `/*` 或 `"` 会静默吞到 EOF，产物因此
// 丢失后续代码且不带任何诊断——这是典型的"静默错误"。本函数在不改动 Lexer
// API（AllTokens 签名被全仓大量调用）的前提下，用独立轻量扫描补齐诊断。
//
// 只做确定形态判定，避免误报：
//   - `/*` 未遇 `*/`（Go 块注释不嵌套）；
//   - `"..."` / `'...'` 遇行尾或 EOF 仍未闭合（含转义处理）；
//   - 反引号 raw string 可跨行，仅 EOF 未闭合时报告。
func ScanUnterminated(src string) []GXDiagnostic {
	var out []GXDiagnostic
	line, col := 1, 1
	i := 0
	advance := func() byte {
		c := src[i]
		i++
		if c == '\r' {
			if i < len(src) && src[i] == '\n' {
				i++
			}
			line++
			col = 1
			return '\n'
		}
		if c == '\n' {
			line++
			col = 1
		} else {
			col++
		}
		return c
	}
	at := func(n int) byte {
		if i+n >= len(src) {
			return 0
		}
		return src[i+n]
	}
	for i < len(src) {
		c := src[i]
		// 行注释：吞到行尾，不检查闭合。
		if c == '/' && at(1) == '/' {
			for i < len(src) && src[i] != '\n' && src[i] != '\r' {
				advance()
			}
			continue
		}
		// 块注释。
		if c == '/' && at(1) == '*' {
			start := Pos{Offset: i, Line: line, Col: col}
			advance()
			advance()
			closed := false
			for i < len(src) {
				if src[i] == '*' && at(1) == '/' {
					advance()
					advance()
					closed = true
					break
				}
				advance()
			}
			if !closed {
				AppendDiag(&out, start, "unterminated-comment", "块注释 /* 未闭合，已到文件结尾")
			}
			continue
		}
		// 解释型字符串 / rune：不能跨行。
		if c == '"' || c == '\'' {
			q := c
			start := Pos{Offset: i, Line: line, Col: col}
			advance()
			closed := false
			for i < len(src) {
				ch := src[i]
				if ch == '\n' || ch == '\r' {
					break
				}
				if ch == '\\' {
					advance()
					if i < len(src) && src[i] != '\n' && src[i] != '\r' {
						advance()
					}
					continue
				}
				advance()
				if ch == q {
					closed = true
					break
				}
			}
			if !closed {
				AppendDiag(&out, start, "unterminated-string", "字符串字面量未闭合（到行尾或文件结尾）")
			}
			continue
		}
		// 反引号 raw string：可跨行，仅 EOF 未闭合。
		if c == '`' {
			start := Pos{Offset: i, Line: line, Col: col}
			advance()
			closed := false
			for i < len(src) {
				ch := advance()
				if ch == '`' {
					closed = true
					break
				}
			}
			if !closed {
				AppendDiag(&out, start, "unterminated-string", "原始字符串字面量未闭合，已到文件结尾")
			}
			continue
		}
		advance()
	}
	return out
}

func (l *Lexer) next() Token {
	p := l.pos()
	c := l.peek()

	// 空白
	if isHSpace(c) {
		var b strings.Builder
		for !l.eof() && isHSpace(l.peek()) {
			b.WriteByte(l.advance())
		}
		return Token{Kind: Space, Text: b.String(), Pos: p}
	}

	// 换行
	if c == '\n' || c == '\r' {
		l.advance() // \r\n 由 advance 合并为一次
		return Token{Kind: Newline, Text: "\n", Pos: p}
	}

	// 行注释
	if c == '/' && l.peekAt(1) == '/' {
		var b strings.Builder
		for !l.eof() && l.peek() != '\n' && l.peek() != '\r' {
			b.WriteByte(l.advance())
		}
		t := Token{Kind: Comment, Text: b.String(), Pos: p}
		return t
	}

	// 块注释
	if c == '/' && l.peekAt(1) == '*' {
		var b strings.Builder
		b.WriteByte(l.advance())
		b.WriteByte(l.advance())
		for !l.eof() {
			if l.peek() == '*' && l.peekAt(1) == '/' {
				b.WriteByte(l.advance())
				b.WriteByte(l.advance())
				break
			}
			b.WriteByte(l.advance())
		}
		return Token{Kind: Comment, Text: b.String(), Pos: p}
	}

	// 字符串 / rune / 原始字符串
	if c == '"' || c == '\'' {
		q := c
		var b strings.Builder
		b.WriteByte(l.advance())
		for !l.eof() {
			ch := l.peek()
			if ch == '\\' {
				b.WriteByte(l.advance())
				if !l.eof() {
					b.WriteByte(l.advance())
				}
				continue
			}
			b.WriteByte(l.advance())
			if ch == q {
				break
			}
		}
		kind := String
		if q == '\'' {
			kind = Rune
		}
		// 字符串/rune 字面量可结束表达式：更新 prev，供后续 '<' 做 JSX/比较消歧。
		// 此前遗漏导致 `"a" < b` / `'Z' < x` 的 '<' 被误判为 JSX 起点。
		l.prev = string(q)
		return Token{Kind: kind, Text: b.String(), Pos: p}
	}
	if c == '`' {
		var b strings.Builder
		b.WriteByte(l.advance())
		for !l.eof() {
			b.WriteByte(l.advance())
			if l.src[l.i-1] == '`' {
				break
			}
		}
		kind := String
		if strings.Contains(b.String(), "${") {
			kind = Template
		}
		t := Token{Kind: kind, Text: b.String(), Pos: p}
		l.prev = "`" // 模板/raw string 可作为表达式结尾，供后续 '<' 消歧
		return t
	}

	// JSX：'<' 紧跟字母（元素）或紧跟 '>'（空名 Fragment <>），且上下文不像比较表达式。
	// 注意 '<>' 在 Go 里不构成合法表达式，识别为 Fragment 不会产生歧义。
	// 另外支持「空名 Fragment 带指令属性」形态 `< if={cond}>...</>`：'<' 后是水平
	// 空白、跳过空白后是属性名（字母）或 '>'。比较运算 `a < b` 的 '<' 前必是能
	// 结束表达式的 token，已被 !prevCanEndExpr() 挡下，故不产生歧义。
	if c == '<' && !l.prevCanEndExpr() {
		jsxStart := isIdentStart(l.peekAt(1)) || l.peekAt(1) == '>'
		if !jsxStart && isHSpace(l.peekAt(1)) {
			k := 1
			for k < len(l.src) && isHSpace(l.src[k]) {
				k++
			}
			if k < len(l.src) && (isIdentStart(l.src[k]) || l.src[k] == '>' || l.src[k] == '/') {
				jsxStart = true
			}
		}
		if jsxStart {
			raw, _ := l.scanJSX()
			l.prev = ";" // 让后续 '<' 仍可判为 JSX 起始
			return Token{Kind: JSX, Text: raw, Pos: p}
		}
	}

	// 标识符 / 关键字
	if isIdentStart(c) {
		var b strings.Builder
		for !l.eof() && isIdentPart(l.peek()) {
			b.WriteByte(l.advance())
		}
		t := Token{Kind: Ident, Text: b.String(), Pos: p}
		l.prev = t.Text
		return t
	}

	// 数字
	if isDigit(c) || c == '.' && isDigit(l.peekAt(1)) {
		var b strings.Builder
		for !l.eof() {
			ch := l.peek()
			if isIdentPart(ch) || ch == '.' {
				b.WriteByte(l.advance())
				continue
			}
			if (ch == '+' || ch == '-') && b.Len() > 0 {
				last := b.String()[b.Len()-1]
				if last == 'e' || last == 'E' || last == 'p' || last == 'P' {
					b.WriteByte(l.advance())
					continue
				}
			}
			break
		}
		t := Token{Kind: Number, Text: b.String(), Pos: p}
		l.prev = t.Text
		return t
	}

	// 运算符 / 标点
	for _, op := range multiOps {
		if strings.HasPrefix(l.src[l.i:], op) {
			for range op {
				l.advance()
			}
			t := Token{Kind: Operator, Text: op, Pos: p}
			l.prev = op
			return t
		}
	}
	l.advance()
	t := Token{Kind: Operator, Text: string(c), Pos: p}
	l.prev = t.Text
	return t
}

// ---------------- Lexer 侧的 JSX 原文扫描 ----------------

func isJSXNameChar(c byte) bool {
	return isIdentPart(c) || c == '-' || c == '.' || c == ':'
}

// scanJSX 从当前 '<' 起扫描一个完整 JSX 元素，返回原文与结束位置。
func (l *Lexer) scanJSX() (string, Pos) {
	start := l.i
	l.skipElement()
	return l.src[start:l.i], l.pos()
}

func (l *Lexer) skipWS() {
	for !l.eof() && (isHSpace(l.peek()) || l.peek() == '\n' || l.peek() == '\r') {
		l.advance()
	}
}

// atJSXLineComment 判断当前位置是否为行注释起始（'//'）。
// 只在前一个字符是行首或横向空白时成立，避免把文本/属性值里的 URL（http://x）
// 或 a//b 误当注释——与 jsxParser.atLineComment 的口径一致。
func (l *Lexer) atJSXLineComment() bool {
	if l.peek() != '/' || l.peekAt(1) != '/' {
		return false
	}
	if l.i == 0 {
		return true
	}
	prev := l.src[l.i-1]
	return isHSpace(prev) || prev == '\n' || prev == '\r'
}

// skipJSXLineCommentRaw 吞掉当前 '//' 到行尾（不含换行）。
func (l *Lexer) skipJSXLineCommentRaw() {
	for !l.eof() && l.peek() != '\n' && l.peek() != '\r' {
		l.advance()
	}
}

// skipJSXBlockCommentRaw 吞掉当前 '/* ... */'（不嵌套）。
func (l *Lexer) skipJSXBlockCommentRaw() {
	l.advance() // '/'
	l.advance() // '*'
	for !l.eof() {
		if l.peek() == '*' && l.peekAt(1) == '/' {
			l.advance()
			l.advance()
			return
		}
		l.advance()
	}
}

func (l *Lexer) skipElement() {
	if l.peek() != '<' {
		return
	}
	l.advance()
	nameStart := l.i
	for !l.eof() && isJSXNameChar(l.peek()) {
		l.advance()
	}
	name := l.src[nameStart:l.i]
	for !l.eof() {
		l.skipWS()
		if l.eof() {
			return
		}
		// 属性区的行/块注释：注释里的伪标签（如 // <img>）不能被当成嵌套元素，
		// 否则 skipElement 会把它们当开标签、吞到 EOF，产物缺闭合报 parse EOF。
		if l.atJSXLineComment() {
			l.skipJSXLineCommentRaw()
			continue
		}
		if l.peek() == '/' && l.peekAt(1) == '*' {
			l.skipJSXBlockCommentRaw()
			continue
		}
		if l.peek() == '/' && l.peekAt(1) == '>' {
			l.advance()
			l.advance()
			return
		}
		if l.peek() == '>' {
			l.advance()
			l.skipChildren(name)
			return
		}
		// 嵌套空名 Fragment `< if={...}>...</>`：'<' 后是水平空白，跳过空白后
		// 是属性名（字母）或 '>'。递归 skipElement 整体消费它，避免其 '</>'
		// 被外层 skipChildren 误认成外层的闭合标签。
		if l.peek() == '<' && isHSpace(l.peekAt(1)) {
			k := l.i + 1
			for k < len(l.src) && isHSpace(l.src[k]) {
				k++
			}
			if k < len(l.src) && (isIdentStart(l.src[k]) || l.src[k] == '>' || l.src[k] == '/') {
				l.skipElement()
				continue
			}
		}
		if l.peek() == '<' && isIdentStart(l.peekAt(1)) {
			l.skipElement()
			continue
		}
		if isJSXNameChar(l.peek()) {
			for !l.eof() && isJSXNameChar(l.peek()) {
				l.advance()
			}
			l.skipWS()
			if l.peek() == '=' {
				l.advance()
				l.skipWS()
				l.skipJSXValue()
			}
			continue
		}
		l.advance()
	}
}

func (l *Lexer) skipChildren(name string) {
	for !l.eof() {
		// 子节点区的行/块注释：注释里的伪标签（如 // <img>）不能被当成嵌套元素，
		// 否则 skipElement 会为其找 '</img>' 找不到而吞到 EOF，产物缺闭合报 parse EOF。
		if l.atJSXLineComment() {
			l.skipJSXLineCommentRaw()
			continue
		}
		if l.peek() == '/' && l.peekAt(1) == '*' {
			l.skipJSXBlockCommentRaw()
			continue
		}
		if l.peek() == '<' && l.peekAt(1) == '/' {
			// 闭标签：读名字并与父元素名比较，只有匹配才是自己的闭合。
			// 空名 Fragment '</>' 不能闭合有名字的元素（反之亦然），否则
			// 嵌套 `<><X if={..}>..</></>` 的内层 '</>' 会提前闭合外层元素。
			save := l.i
			l.advance()
			l.advance()
			closeStart := l.i
			for !l.eof() && isJSXNameChar(l.peek()) {
				l.advance()
			}
			closeName := l.src[closeStart:l.i]
			l.skipWS()
			if l.peek() == '>' && closeName == name {
				l.advance()
				return
			}
			// 名字不匹配（含空名 Fragment 的 '</>'）：作为嵌套闭合跳过，继续扫描。
			l.i = save
			l.advance() // 只前进 '<'，继续识别下一个 token
			continue
		}
		if l.peek() == '<' && isIdentStart(l.peekAt(1)) {
			l.skipElement()
			continue
		}
		// 嵌套空名 Fragment `< if={...}>...</>` 的开标签：'<' 后水平空白。
		if l.peek() == '<' && isHSpace(l.peekAt(1)) {
			k := l.i + 1
			for k < len(l.src) && isHSpace(l.src[k]) {
				k++
			}
			if k < len(l.src) && (isIdentStart(l.src[k]) || l.src[k] == '>' || l.src[k] == '/') {
				l.skipElement()
				continue
			}
		}
		if l.peek() == '<' {
			for !l.eof() && l.peek() != '>' {
				l.advance()
			}
			if !l.eof() {
				l.advance()
			}
			continue
		}
		if l.peek() == '{' {
			l.skipBalanced('{', '}')
			continue
		}
		l.advance()
	}
}

func (l *Lexer) skipJSXValue() {
	if l.eof() {
		return
	}
	switch l.peek() {
	case '"', '\'', '`':
		q := l.peek()
		l.advance()
		for !l.eof() {
			c := l.peek()
			if c == '\\' {
				l.advance()
				if !l.eof() {
					l.advance()
				}
				continue
			}
			l.advance()
			if c == q {
				return
			}
		}
	case '{':
		l.skipBalanced('{', '}')
	default:
		for !l.eof() && isJSXNameChar(l.peek()) {
			l.advance()
		}
	}
}

func (l *Lexer) skipBalanced(open, close byte) {
	if l.peek() != open {
		return
	}
	depth := 0
	for !l.eof() {
		c := l.peek()
		if c == '"' || c == '\'' || c == '`' {
			l.skipJSXValue()
			continue
		}
		if c == '/' && l.peekAt(1) == '/' {
			for !l.eof() && l.peek() != '\n' && l.peek() != '\r' {
				l.advance()
			}
			continue
		}
		if c == '/' && l.peekAt(1) == '*' {
			l.advance()
			l.advance()
			for !l.eof() {
				if l.peek() == '*' && l.peekAt(1) == '/' {
					l.advance()
					l.advance()
					break
				}
				l.advance()
			}
			continue
		}
		if c == '<' && isIdentStart(l.peekAt(1)) {
			l.skipElement()
			continue
		}
		if c == open {
			depth++
		}
		l.advance()
		if c == close {
			depth--
			if depth == 0 {
				return
			}
		}
	}
}
