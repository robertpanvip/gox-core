// jsx_tree.go —— JSX 原文 → 结构化旁挂树（只读，不改主 AST）。
//
// compiler 把整个 JSX 块词法成一个 syntaxapi.JSX token；本文件在 compiler 侧把该
// token 的原文解析成 JsxNode 结构（元素/属性/子节点），旁挂到 NJsx.JsxInfo。
// 解析口径对齐 syntax.jsx.go 的 jsxParser（名称字符/引号/花括号/子节点），
// 但只保留 emit scene opcode 所需的语义，不承载诊断/格式化。
//
// 严格只读：JsxInfo 是旁挂视图，不进 Children、不改 Tok，故 Print(Parse(src))==src。
package compiler

import (
	"strconv"
	"strings"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
	"github.com/robertpanvip/gox-core/runtime/scene"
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

	// ValueType 是建树时从元素 Props 契约声明读出的属性期望类型（如
	// style→"scene.Style"、fill→"string"、onClick→"func(scene.EventContext)"）。
	// 空串表示该属性未在契约声明，按弱类型透传。类型真相在 runtime/scene 的
	// *Props 结构体声明里，不在 compiler 手写。
	ValueType string

	// StyleObj 是 style={{...}} 建树时解析出的结构化字段序列（旁挂，不进打印）。
	// 非 style 对象属性为 nil。字段映射/值转换的真相不在这里——emit 复用
	// syntax.LowerStyleObj，本字段只承担"节点已结构化识别"与门控。
	StyleObj *JsxStyleObj
}

// JsxStyleObj 是 style 属性对象字面量的结构化视图（只读旁挂）。
type JsxStyleObj struct {
	Fields []JsxStyleField // 顶层字段序列，按源码顺序
}

// JsxStyleField 是 style 对象的一个 key:value 字段。
type JsxStyleField struct {
	Key   string // 源码 key（camel/kebab/单词伪状态，可能含引号）
	Value string // 值表达式原文（去两端空白）
}

// parseJsxStyleObj 把 style={{...}} 的对象源码解析成结构化字段序列（旁挂，只读）。
// 解析口径对齐 syntax.styleObjToTokens：用 syntax.Lexer token 化，顶层逗号分段、
// 每段找顶层冒号切 key/value；只保留 Key/Value 原文，字段映射交给 emit 复用 syntax。
// 非对象字面量（表达式/未知形态）返回 nil，调用方按普通动态属性处理。
func parseJsxStyleObj(raw string) *JsxStyleObj {
	t := strings.TrimSpace(raw)
	if len(t) < 2 || t[0] != '{' || t[len(t)-1] != '}' {
		return nil
	}
	inner := t[1 : len(t)-1]
	toks := syntaxapi.New(inner).AllTokens()
	if len(toks) > 0 && toks[len(toks)-1].Kind == syntaxapi.EOF {
		toks = toks[:len(toks)-1]
	}
	segs := jsxSplitTopLevel(toks, 0, len(toks))
	obj := &JsxStyleObj{}
	for _, seg := range segs {
		// 跳过尾逗号产生的空段（对齐 syntax.styleObjToTokens 的 firstSig < 0）。
		// 否则 style={{ a: 1, }} 会因末尾空段 colon<0 整体解析失败、旁挂不到
		// StyleObj，emitter 退回原文吐出 `return { ... }`（非法 Go）。
		if jsxNextSig(toks, seg[0], seg[1]) < 0 {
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
			return nil
		}
		keyIdx := jsxNextSig(toks, seg[0], colon)
		if keyIdx < 0 {
			return nil
		}
		key := toks[keyIdx].Text
		if toks[keyIdx].Kind == syntaxapi.String {
			if u, err := strconv.Unquote(key); err == nil {
				key = u
			}
		}
		valFrom := jsxNextSig(toks, colon+1, seg[1])
		if valFrom < 0 || valFrom >= seg[1] {
			return nil
		}
		var vb strings.Builder
		for k := valFrom; k < seg[1]; k++ {
			vb.WriteString(toks[k].Text)
		}
		val := strings.TrimSpace(vb.String())
		if val == "" {
			return nil
		}
		obj.Fields = append(obj.Fields, JsxStyleField{Key: key, Value: val})
	}
	return obj
}

// jsxSplitTopLevel 对齐 syntax.splitTopLevelSegs：按顶层逗号切段。
func jsxSplitTopLevel(toks []syntaxapi.Token, start, limit int) [][2]int {
	var segs [][2]int
	depth := 0
	segStart := start
	any := false
	for k := start; k < limit; k++ {
		switch toks[k].Text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			if depth > 0 {
				depth--
			}
		case ",":
			if depth == 0 {
				segs = append(segs, [2]int{segStart, k})
				segStart = k + 1
				any = false
			}
		default:
			if toks[k].Kind != syntaxapi.Space && toks[k].Kind != syntaxapi.Newline && toks[k].Kind != syntaxapi.Comment {
				any = true
			}
		}
	}
	if segStart < limit || any {
		segs = append(segs, [2]int{segStart, limit})
	}
	return segs
}

// jsxNextSig 返回 [start,limit) 内第一个有效（非空白/注释）token 下标。
func jsxNextSig(toks []syntaxapi.Token, start, limit int) int {
	for k := start; k < limit && k < len(toks); k++ {
		if toks[k].Kind != syntaxapi.Space && toks[k].Kind != syntaxapi.Newline && toks[k].Kind != syntaxapi.Comment {
			return k
		}
	}
	return -1
}

// JsxChildKind 子节点形态：文本 / {expr} / 子元素。
type JsxChildKind int

const (
	JsxChildText JsxChildKind = iota
	JsxChildExpr
	JsxChildElement
	JsxChildCond // if/else-if/else 属性指令聚合出的条件分支（旁挂，不进打印）
)

// JsxChild 是一个 JSX 子节点。Text 对 Text/Expr 是原文，Node 对 Element 是子元素。
// Cond 仅对 JsxChildCond 有效，承载条件分支结构。
type JsxChild struct {
	Kind JsxChildKind
	Text string
	Node JsxNodeI
	Cond *JsxCond
}

// JsxCondBranch 是条件分支的一支：test 为空表示 else 兜底；Children 是该支子树。
type JsxCondBranch struct {
	Test     string
	Children []JsxChild
}

// JsxCond 是 if/else-if/else 属性指令聚合出的条件结构（只读旁挂）。
type JsxCond struct {
	Branches []JsxCondBranch
}

// JsxNode 是一个 JSX 元素（首标签 + 属性 + 子节点）。
type JsxNode struct {
	Name      string
	Attrs     []JsxAttr
	Children  []JsxChild
	Component bool // 大写开头或含 '.' 的复合组件名
	SelfClose bool

	// ContractType 是建树时识别出的元素属性契约类型名（如 "DivProps"、
	// "PathProps"）；空串表示无声明契约的自定义 tag。类型真相在 runtime/scene。
	ContractType string

	// Issues 是建树期就地捕获的形态诊断候选（只读旁挂，不进 Children/打印）。
	// 判定只依赖节点自身信息（属性名/值、子节点文本），与 compiler 的 token 流
	// 诊断同口径；收集时由 Diagnose 补 NJsx token 坐标（块内无独立 Pos）。
	Issues []DiagSeed
}

// jsxParser 是 compiler 侧精简的 JSX 原文解析器（对齐 syntax.jsxParser 口径）。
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

func jsxIsNameChar(c byte) bool {
	return isIdentPartByte(c) || c == '-' || c == '.' || c == ':'
}
func jsxIsHSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }

func (p *jsxParser) ws() {
	for !p.eof() && jsxIsHSpace(p.cur()) {
		p.advance()
	}
}

// atLineComment 对齐 syntax.atJSXLineComment：仅当 '/' 前一个字符是行首或横向空白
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

// readName 读 JSX 名称（对齐 syntax.jsxParser.readName）。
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

// parseElement 解析一个 JSX 元素（对齐 syntax.jsxParser.parseElement）。
// newAttr 构造属性并在建树期旁挂精确类型：从元素契约读 ValueType；style 对象
// 字面量额外解析成 JsxStyleObj。全部只读旁挂，不进打印。
func (p *jsxParser) newAttr(n *JsxNode, name, value string, kind JsxAttrKind, optional bool) JsxAttr {
	a := JsxAttr{Name: name, Value: value, Kind: kind, Optional: optional}
	if n.ContractType != "" {
		a.ValueType = scene.ElemAttrType(n.Name, name)
	}
	if name == "style" && kind == JsxAttrExpr {
		if obj := parseJsxStyleObj(value); obj != nil {
			a.StyleObj = obj
		}
	}
	// 建树期就地捕获属性形态诊断（对齐 syntax.walkScene 的 A5/A2/A3/B10/BUG-3）。
	n.Issues = append(n.Issues, attrIssues(name, value, kind)...)
	return a
}

func (p *jsxParser) parseElement() JsxNodeI {
	p.advance() // '<'
	name := p.readName()
	n := &JsxNode{Name: name, Component: jsxIsComponentName(name)}
	// 建树期识别元素属性契约类型：原生 tag 查 runtime/scene 的 *Props 声明，
	// 复合组件（大写/含'.'）无契约，留空。类型真相在声明，不在本文件手写。
	if !n.Component {
		n.ContractType = scene.ElemContractName(name)
	}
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
			// 建树期直接构造具体节点类型（div→*DivNode …）。
			return newElemNode(n)
		}
		if p.cur() == '>' {
			p.advance()
			p.parseChildren(n)
			// 建树期聚合 if/else-if/else 属性指令（对齐 syntax.parseElement
			// 在 parseChildren 后调 foldAttrConds）。必须在 parseChildren 之后：
			// parseChildren 遇闭合标签即 return，无法在其内部末尾可靠聚合。
			n.Children = foldJsxConds(n.Children)
			return newElemNode(n)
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
					n.Attrs = append(n.Attrs, p.newAttr(n, aname, p.readQuoted(), JsxAttrString, optional))
				case '{':
					n.Attrs = append(n.Attrs, p.newAttr(n, aname, p.readBraced(), JsxAttrExpr, optional))
				default:
					n.Attrs = append(n.Attrs, p.newAttr(n, aname, p.readName(), JsxAttrExpr, optional))
				}
			} else {
				n.Attrs = append(n.Attrs, p.newAttr(n, aname, "", JsxAttrBool, optional))
			}
			continue
		}
		p.advance()
	}
	return newElemNode(n)
}

// parseChildren 解析元素子节点（对齐 syntax.jsxParser.parseChildren 的基础形态）。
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
		// 子元素开标签：普通 <tag ...> 或 Fragment <>（空名，对齐 compiler 的
		// readName 遇 '>' 得空串）。Fragment 内置为 name=="" 的普通元素节点。
		// 还支持「空名 Fragment 带指令属性」`< if={cond}>...</>`：'<' 后是水平
		// 空白、跳过后是属性名（字母）或 '>'/'/'，交给 parseElement 读空名并解析属性。
		childOpen := (p.cur() == '<' && isIdentStartByte(p.next())) || (p.cur() == '<' && p.next() == '>')
		if p.cur() == '<' && jsxIsHSpace(p.next()) {
			k := p.i + 1
			for k < len(p.src) && jsxIsHSpace(p.src[k]) {
				k++
			}
			if k < len(p.src) && (isIdentStartByte(p.src[k]) || p.src[k] == '>' || p.src[k] == '/') {
				childOpen = true
			}
		}
		if childOpen {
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
			// 对齐 syntax.isBlockCommentExpr：以 /* 开头的 { /* ... */ } 整块丢弃。
			// 仅含 // 行注释的 {...} 保留为 childExpr（compiler 照常生成 getter）。
			if jsxIsBlockCommentExpr(expr) {
				// 建树期就地捕获块注释诊断（compiler walkSceneChildren 同口径）。
				n.Issues = append(n.Issues, jsxBlockCommentIssue())
				continue
			}
			n.Children = append(n.Children, JsxChild{Kind: JsxChildExpr, Text: expr})
			continue
		}
		// 条件分支块语法：if <expr> { <children> } [else if ...]* [else { ... }]。
		// 对齐 syntax.parseChildren 的 atIfKeyword 分支，聚合为 JsxChildCond
		// （复用 emit 侧 OpBranch/BranchGetter 管线）。
		if p.atIfKeyword() {
			if cond := p.parseCond(); cond != nil {
				n.Children = append(n.Children, JsxChild{Kind: JsxChildCond, Cond: cond})
				continue
			}
		}
		var b strings.Builder
		for !p.eof() && p.cur() != '<' && p.cur() != '{' {
			if p.atLineComment() {
				break
			}
			// 当前文本还是纯空白且遇到 `if `：停下交给下一轮按条件块解析
			// （对齐 syntax.parseChildren 的边界处理）。
			if strings.TrimSpace(b.String()) == "" && p.atIfKeyword() {
				break
			}
			b.WriteByte(p.advance())
		}
		txt := normalizeJsxText(b.String())
		if txt != "" {
			// 建树期就地捕获文本节点里的 Go 控制语句（for/switch）。
			if s := jsxControlStmtIssue(txt); s.Code != "" {
				n.Issues = append(n.Issues, s)
			}
			n.Children = append(n.Children, JsxChild{Kind: JsxChildText, Text: txt})
		}
	}
	// 建树期聚合 if/else-if/else 属性指令（对齐 syntax.foldAttrConds）：
	// 连续的指令兄弟转成一个 JsxChildCond 旁挂，指令属性从各分支元素剔除。
	// 严格只读旁挂，不进主 AST、不影响 Print 无损。
	n.Children = foldJsxConds(n.Children)
}

// jsxCondDirective 返回元素上的条件指令名（if/else-if/else）；无则返回空串。
// 对齐 syntax.condDirectiveKind：一个元素多个指令只取第一个。
func jsxCondDirective(node JsxNodeI) string {
	if node == nil {
		return ""
	}
	for _, a := range node.ElemAttrs() {
		switch a.Name {
		case "if", "else-if", "else":
			return a.Name
		}
	}
	return ""
}

// jsxCondBranchFromElem 把一个带指令属性的元素转成条件分支，并剔除指令属性。
// 对齐 syntax.attrDirBranch：if/else-if 取表达式，else 的 test 为空（兜底）。
// 注意 JsxAttr 是值类型切片，剔除指令需重建 Attrs 切片；通过 ElemBase() 修改。
func jsxCondBranchFromElem(node JsxNodeI) JsxCondBranch {
	test := ""
	base := node.ElemBase()
	kept := make([]JsxAttr, 0, len(base.Attrs))
	for _, a := range base.Attrs {
		switch a.Name {
		case "if", "else-if":
			test = a.Value
		case "else":
			test = ""
		default:
			kept = append(kept, a)
		}
	}
	base.Attrs = kept // 指令属性绝不作为普通属性/Props 传递
	return JsxCondBranch{
		Test:     test,
		Children: []JsxChild{{Kind: JsxChildElement, Node: node}},
	}
}

// foldJsxConds 扫描一层 children，把带条件指令的连续兄弟元素聚合成一个 JsxChildCond。
// 对齐 syntax.foldAttrConds：链中间的纯空白被丢弃；遇非条件兄弟则链结束。
func foldJsxConds(children []JsxChild) []JsxChild {
	var out []JsxChild
	for i := 0; i < len(children); {
		c := children[i]
		if c.Kind != JsxChildElement || jsxCondDirective(c.Node) == "" {
			out = append(out, c)
			i++
			continue
		}
		cond := &JsxCond{}
		cond.Branches = append(cond.Branches, jsxCondBranchFromElem(c.Node))
		i++
		for i < len(children) {
			// 窥视：跳过分支间的纯空白排版残留，只有确认下一兄弟是指令才消费。
			k := i
			for k < len(children) && children[k].Kind == JsxChildText && strings.TrimSpace(children[k].Text) == "" {
				k++
			}
			if k >= len(children) || children[k].Kind != JsxChildElement ||
				jsxCondDirective(children[k].Node) == "" {
				break
			}
			dir := jsxCondDirective(children[k].Node)
			cond.Branches = append(cond.Branches, jsxCondBranchFromElem(children[k].Node))
			i = k + 1
			if dir == "else" {
				break
			}
		}
		out = append(out, JsxChild{Kind: JsxChildCond, Cond: cond})
	}
	return out
}

// normalizeJsxText 对齐 syntax.normalizeText：多行文本 trim，纯空白多行丢弃，单行保留。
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

// jsxIsBlockCommentExpr 对齐 syntax.isBlockCommentExpr：{...} 内以 /* 开头
// （JSX 不支持 React 风格块注释）时整块丢弃；仅含 // 行注释则保留为普通 childExpr。
func jsxIsBlockCommentExpr(expr string) bool {
	return strings.HasPrefix(strings.TrimSpace(expr), "/*")
}

// atIfKeyword 判断当前位置是否是条件分支的 `if` 起始：`if` 后必须跟空白，
// 避免误判标识符 iffy（对齐 syntax.jsxParser.atIfKeyword）。
func (p *jsxParser) atIfKeyword() bool {
	if p.i+2 > len(p.src) || p.src[p.i:p.i+2] != "if" {
		return false
	}
	return p.i+2 < len(p.src) && jsxIsHSpace(p.src[p.i+2])
}

// atElseKeyword 识别 `else` 后跟 `{` 或 `if`（对齐 syntax.jsxParser.atElseKeyword）。
func (p *jsxParser) atElseKeyword() bool {
	if p.i+4 > len(p.src) || p.src[p.i:p.i+4] != "else" {
		return false
	}
	if p.i+4 >= len(p.src) || !jsxIsHSpace(p.src[p.i+4]) {
		return false
	}
	j := p.i + 4
	for j < len(p.src) && jsxIsHSpace(p.src[j]) {
		j++
	}
	if j >= len(p.src) {
		return false
	}
	return p.src[j] == '{' || (j+2 <= len(p.src) && p.src[j:j+2] == "if")
}

// parseCond 解析 JSX body 级 if/else if/else 条件块（对齐 syntax.jsxParser.parseCond）。
// 调用时 p.cur() 指向 "if"。
func (p *jsxParser) parseCond() *JsxCond {
	c := &JsxCond{}
	for {
		if !p.atIfKeyword() {
			return nil
		}
		p.advance() // 'i'
		p.advance() // 'f'
		p.ws()
		// 条件表达式：读到顶层 '{' 为止。
		exprStart := p.i
		depth := 0
		for !p.eof() {
			ch := p.cur()
			if ch == '(' || ch == '[' {
				depth++
			} else if ch == ')' || ch == ']' {
				depth--
			} else if ch == '{' && depth == 0 {
				break
			}
			p.advance()
		}
		test := strings.TrimSpace(p.src[exprStart:p.i])
		var kids []JsxChild
		if p.cur() == '{' {
			kids = foldJsxConds(p.parseCondBlock())
		}
		c.Branches = append(c.Branches, JsxCondBranch{Test: test, Children: kids})

		// 跳过块间空白，检测 else。
		save := p.i
		p.ws()
		if p.atElseKeyword() {
			p.advance() // 'e'
			p.advance() // 'l'
			p.advance() // 's'
			p.advance() // 'e'
			p.ws()
			if p.atIfKeyword() {
				continue // else if：下一轮
			}
			if p.cur() == '{' {
				elseKids := foldJsxConds(p.parseCondBlock())
				c.Branches = append(c.Branches, JsxCondBranch{Children: elseKids})
			}
			break
		}
		p.i = save // 无 else：回退空白，交回外层
		break
	}
	return c
}

// parseCondBlock 解析 { ... } 块内的 JSX children（对齐 syntax.jsxParser.parseCondBlock）。
func (p *jsxParser) parseCondBlock() []JsxChild {
	p.advance() // '{'
	var kids []JsxChild
	for !p.eof() {
		if p.cur() == '}' {
			p.advance()
			return kids
		}
		if p.cur() == '<' && p.next() == '/' {
			// 块内不应出现闭合标签，消费掉避免死循环。
			for !p.eof() && p.cur() != '}' {
				p.advance()
			}
			continue
		}
		childOpen := (p.cur() == '<' && isIdentStartByte(p.next())) || (p.cur() == '<' && p.next() == '>')
		if childOpen {
			kids = append(kids, JsxChild{Kind: JsxChildElement, Node: p.parseElement()})
			continue
		}
		if p.cur() == '{' {
			kids = append(kids, JsxChild{Kind: JsxChildExpr, Text: p.readBraced()})
			continue
		}
		if p.atIfKeyword() {
			if cond := p.parseCond(); cond != nil {
				kids = append(kids, JsxChild{Kind: JsxChildCond, Cond: cond})
				continue
			}
		}
		var b strings.Builder
		for !p.eof() && p.cur() != '<' && p.cur() != '{' && p.cur() != '}' {
			if strings.TrimSpace(b.String()) == "" && p.atIfKeyword() {
				break
			}
			b.WriteByte(p.advance())
		}
		if b.Len() > 0 && strings.TrimSpace(b.String()) != "" {
			kids = append(kids, JsxChild{Kind: JsxChildText, Text: b.String()})
		}
	}
	return kids
}

// parseJsxTree 从 JSX token 原文解析出结构化树。失败（空/非 < 开头）返回 nil。
func parseJsxTree(raw string) JsxNodeI {
	if raw == "" || raw[0] != '<' {
		return nil
	}
	// 空名合法形态只有内置 Fragment `<>` / `</>`；其余非 < 开头已挡，空名且
	// 非 fragment 形态（如孤立 `</` 残片）视为解析失败。
	if len(raw) >= 2 && raw[1] == '/' && (len(raw) < 3 || raw[2] != '>') {
		return nil
	}
	p := newJsxParser(raw)
	n := p.parseElement()
	if n == nil {
		return nil
	}
	// 空名（Fragment）是合法节点；但完全无 children 且无自闭合标记的 `<>` 也算有效空片段。
	return n
}
