// jsx_tree.go —— JSX 原文 → 结构化旁挂树（只读，不改主 AST）。
//
// compiler 把整个 JSX 块词法成一个 compiler.JSX token；本文件在 frontast 侧把该
// token 的原文解析成 JsxNode 结构（元素/属性/子节点），旁挂到 NJsx.JsxInfo。
// 解析口径对齐 compiler.jsx.go 的 jsxParser（名称字符/引号/花括号/子节点），
// 但只保留 emit scene opcode 所需的语义，不承载诊断/格式化。
//
// 严格只读：JsxInfo 是旁挂视图，不进 Children、不改 Tok，故 Print(Parse(src))==src。
package frontast

import (
	"strings"
)

// JsxAttrKind 属性形态：布尔 / 字符串字面量 / {expr} 表达式。
type JsxAttrKind int

const (
	JsxAttrBool JsxAttrKind = iota
	JsxAttrString
	JsxAttrExpr
)

// JsxAttr 是一个 JSX 属性。Value 对 String 是含引号原文、对 Expr 是 { } 内源码。
type JsxAttr struct {
	Name     string
	Value    string
	Kind     JsxAttrKind
	Optional bool // name?={expr}：值为空/nil 时不写入
}

// JsxChildKind 子节点形态：文本 / {expr} / 子元素。
type JsxChildKind int

const (
	JsxChildText JsxChildKind = iota
	JsxChildExpr
	JsxChildElement
)

// JsxChild 是一个 JSX 子节点。Text 对 Text/Expr 是原文，Node 对 Element 是子元素。
type JsxChild struct {
	Kind JsxChildKind
	Text string
	Node *JsxNode
}

// JsxNode 是一个 JSX 元素（首标签 + 属性 + 子节点）。
type JsxNode struct {
	Name      string
	Attrs     []JsxAttr
	Children  []JsxChild
	Component bool // 大写开头或含 '.' 的复合组件名
	SelfClose bool
}

// jsxParser 是 frontast 侧精简的 JSX 原文解析器（对齐 compiler.jsxParser 口径）。
type jsxParser struct {
	src string
	i   int
}

func newJsxParser(src string) *jsxParser { return &jsxParser{src: src} }
func (p *jsxParser) eof() bool           { return p.i >= len(p.src) }
func (p *jsxParser) cur() byte {
	if p.eof() {
		return 0
	}
	return p.src[p.i]
}
func (p *jsxParser) next() byte {
	if p.i+1 >= len(p.src) {
		return 0
	}
	return p.src[p.i+1]
}
func (p *jsxParser) advance() byte {
	if p.eof() {
		return 0
	}
	c := p.src[p.i]
	p.i++
	return c
}

func jsxIsIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}
func jsxIsIdentPart(c byte) bool {
	return jsxIsIdentStart(c) || (c >= '0' && c <= '9')
}
func jsxIsNameChar(c byte) bool {
	return jsxIsIdentPart(c) || c == '-' || c == '.' || c == ':'
}
func jsxIsHSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }

func (p *jsxParser) ws() {
	for !p.eof() && jsxIsHSpace(p.cur()) {
		p.advance()
	}
}

// atLineComment 对齐 compiler.atJSXLineComment：仅当 '/' 前一个字符是行首或横向空白
// 时才算行注释，避免把文本中的 URL（http://x）或紧跟标签的 `//` 误当注释吞掉。
func (p *jsxParser) atLineComment() bool {
	if p.cur() != '/' || p.next() != '/' {
		return false
	}
	if p.i == 0 {
		return true
	}
	prev := p.src[p.i-1]
	return jsxIsHSpace(prev) || prev == '\n' || prev == '\r'
}
func (p *jsxParser) atBlockComment() bool {
	return p.cur() == '/' && p.next() == '*'
}
func (p *jsxParser) skipLineComment() {
	for !p.eof() && p.cur() != '\n' && p.cur() != '\r' {
		p.advance()
	}
}
func (p *jsxParser) skipBlockComment() {
	p.advance()
	p.advance()
	for !p.eof() {
		if p.cur() == '*' && p.next() == '/' {
			p.advance()
			p.advance()
			return
		}
		p.advance()
	}
}

// readName 读 JSX 名称（对齐 compiler.jsxParser.readName）。
func (p *jsxParser) readName() string {
	start := p.i
	for !p.eof() && jsxIsNameChar(p.cur()) {
		p.advance()
	}
	return p.src[start:p.i]
}

// readQuoted 读引号串（含引号，处理反斜杠转义）。
func (p *jsxParser) readQuoted() string {
	q := p.cur()
	start := p.i
	if !p.eof() {
		p.advance()
	}
	for !p.eof() {
		c := p.cur()
		if c == '\\' {
			p.advance()
			if !p.eof() {
				p.advance()
			}
			continue
		}
		p.advance()
		if c == q {
			return p.src[start:p.i]
		}
	}
	return p.src[start:p.i]
}

// readBraced 读 { ... } 内源码（不含两端花括号），处理字符串/注释/嵌套花括号/嵌套 JSX。
func (p *jsxParser) readBraced() string {
	if p.cur() != '{' {
		return ""
	}
	p.advance()
	depth := 1
	start := p.i
	for !p.eof() && depth > 0 {
		c := p.cur()
		if c == '"' || c == '\'' || c == '`' {
			p.readQuoted()
			continue
		}
		if c == '/' && p.next() == '/' {
			p.skipLineComment()
			continue
		}
		if c == '/' && p.next() == '*' {
			p.skipBlockComment()
			continue
		}
		p.advance()
		if c == '{' {
			depth++
		}
		if c == '}' {
			depth--
		}
	}
	end := p.i
	if end > start && p.src[end-1] == '}' {
		end--
	}
	return p.src[start:end]
}

func jsxIsComponentName(name string) bool {
	if name == "" {
		return false
	}
	r := []rune(name)
	if r[0] >= 'A' && r[0] <= 'Z' {
		return true
	}
	return strings.Contains(name, ".")
}

// parseElement 解析一个 JSX 元素（对齐 compiler.jsxParser.parseElement）。
func (p *jsxParser) parseElement() *JsxNode {
	p.advance() // '<'
	name := p.readName()
	n := &JsxNode{Name: name, Component: jsxIsComponentName(name)}
	for !p.eof() {
		p.ws()
		if p.atLineComment() {
			p.skipLineComment()
			continue
		}
		if p.atBlockComment() {
			p.skipBlockComment()
			continue
		}
		if p.eof() {
			break
		}
		if p.cur() == '/' && p.next() == '>' {
			p.advance()
			p.advance()
			n.SelfClose = true
			return n
		}
		if p.cur() == '>' {
			p.advance()
			p.parseChildren(n)
			return n
		}
		if jsxIsNameChar(p.cur()) {
			aname := p.readName()
			p.ws()
			optional := false
			if p.cur() == '?' && p.next() == '=' {
				optional = true
				p.advance()
			}
			if p.cur() == '=' {
				p.advance()
				p.ws()
				switch p.cur() {
				case '"', '\'', '`':
					n.Attrs = append(n.Attrs, JsxAttr{Name: aname, Value: p.readQuoted(), Kind: JsxAttrString, Optional: optional})
				case '{':
					n.Attrs = append(n.Attrs, JsxAttr{Name: aname, Value: p.readBraced(), Kind: JsxAttrExpr, Optional: optional})
				default:
					n.Attrs = append(n.Attrs, JsxAttr{Name: aname, Value: p.readName(), Kind: JsxAttrExpr, Optional: optional})
				}
			} else {
				n.Attrs = append(n.Attrs, JsxAttr{Name: aname, Kind: JsxAttrBool, Optional: optional})
			}
			continue
		}
		p.advance()
	}
	return n
}

// parseChildren 解析元素子节点（对齐 compiler.jsxParser.parseChildren 的基础形态）。
func (p *jsxParser) parseChildren(n *JsxNode) {
	for !p.eof() {
		if p.atLineComment() {
			p.skipLineComment()
			continue
		}
		if p.atBlockComment() {
			p.skipBlockComment()
			continue
		}
		if p.cur() == '<' && p.next() == '/' {
			p.advance()
			p.advance()
			p.readName()
			p.ws()
			if p.cur() == '>' {
				p.advance()
			}
			return
		}
		if p.cur() == '<' && jsxIsIdentStart(p.next()) {
			child := p.parseElement()
			n.Children = append(n.Children, JsxChild{Kind: JsxChildElement, Node: child})
			continue
		}
		if p.cur() == '<' {
			for !p.eof() && p.cur() != '>' {
				p.advance()
			}
			if !p.eof() {
				p.advance()
			}
			continue
		}
		if p.cur() == '{' {
			expr := p.readBraced()
			// 对齐 compiler.isBlockCommentExpr：以 /* 开头的 { /* ... */ } 整块丢弃。
			// 仅含 // 行注释的 {...} 保留为 childExpr（compiler 照常生成 getter）。
			if jsxIsBlockCommentExpr(expr) {
				continue
			}
			n.Children = append(n.Children, JsxChild{Kind: JsxChildExpr, Text: expr})
			continue
		}
		var b strings.Builder
		for !p.eof() && p.cur() != '<' && p.cur() != '{' {
			if p.atLineComment() {
				break
			}
			b.WriteByte(p.advance())
		}
		txt := normalizeJsxText(b.String())
		if txt != "" {
			n.Children = append(n.Children, JsxChild{Kind: JsxChildText, Text: txt})
		}
	}
}

// normalizeJsxText 对齐 compiler.normalizeText：多行文本 trim，纯空白多行丢弃，单行保留。
func normalizeJsxText(s string) string {
	multiline := strings.ContainsAny(s, "\n\r")
	if multiline && strings.TrimSpace(s) == "" {
		return ""
	}
	if multiline {
		return strings.TrimSpace(s)
	}
	return s
}

// jsxIsBlockCommentExpr 对齐 compiler.isBlockCommentExpr：{...} 内以 /* 开头
// （JSX 不支持 React 风格块注释）时整块丢弃；仅含 // 行注释则保留为普通 childExpr。
func jsxIsBlockCommentExpr(expr string) bool {
	return strings.HasPrefix(strings.TrimSpace(expr), "/*")
}

// parseJsxTree 从 JSX token 原文解析出结构化树。失败（空/非 < 开头）返回 nil。
func parseJsxTree(raw string) *JsxNode {
	if raw == "" || raw[0] != '<' {
		return nil
	}
	p := newJsxParser(raw)
	n := p.parseElement()
	if n == nil || n.Name == "" {
		return nil
	}
	return n
}
