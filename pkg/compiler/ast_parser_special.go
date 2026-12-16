// ast_parser_special.go —— is 守卫/解构/enum/复合字面量/lambda 解析。
// 从原 parser.go 按职能边界机械切分，函数体逐字不变。

package compiler

import (
	"strings"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

func (p *parser) tryParseGuardCond() *Node {
	start := p.pos
	toks := p.toks
	// 收集到顶层 '{' 为止的显著 token 下标，并记录 brace。
	sigs := make([]int, 0, 8)
	brace := -1
	depth := 0
	for k := start; k < len(toks); k++ {
		t := toks[k]
		if t.Kind == syntaxapi.EOF {
			return nil
		}
		if isTrivia(t) {
			continue
		}
		switch t.Text {
		case "(", "[":
			depth++
		case ")", "]":
			depth--
		case "{":
			if depth == 0 {
				brace = k
			}
		}
		if brace >= 0 {
			break
		}
		sigs = append(sigs, k)
	}
	if brace < 0 || len(sigs) == 0 {
		return nil
	}
	// || 守卫不转换。
	for _, si := range sigs {
		if toks[si].Text == "||" {
			return nil
		}
	}
	// 定位 is（其后紧跟类型起始 token）。
	isPos := -1
	for i, si := range sigs {
		if toks[si].Kind == syntaxapi.Ident && toks[si].Text == "is" &&
			i+1 < len(sigs) && isTypeStartTok(toks[sigs[i+1]]) {
			isPos = i
			break
		}
	}
	if isPos < 0 {
		return nil
	}

	negated := false
	lead := ""
	recvFrom := 0
	first := toks[sigs[0]].Text
	switch {
	case first == "!":
		negated = true
		if len(sigs) < 3 || toks[sigs[1]].Text != "(" {
			return nil
		}
		recvFrom = 2
	case first == "(":
		recvFrom = 1
	default:
		// bare：可能有前置 &&，取最后一个 && 之后为 recv。
		lastAnd := -1
		for i := 0; i < isPos; i++ {
			if toks[sigs[i]].Text == "&&" {
				lastAnd = i
			}
		}
		if lastAnd >= 0 {
			lead = strings.TrimRight(rawText(toks, sigs[0], sigs[lastAnd]), " \n\t")
			recvFrom = lastAnd + 1
		}
	}
	// recv：从 recvFrom 到 isPos 的标识符（selector 链取每段 ident）。
	var recvToks []string
	for i := recvFrom; i < isPos; i++ {
		if toks[sigs[i]].Kind == syntaxapi.Ident {
			recvToks = append(recvToks, toks[sigs[i]].Text)
		}
	}
	if len(recvToks) == 0 {
		return nil
	}
	// 目标类型：isPos+1 起，到 && 或 ) 为止。
	typeFrom := isPos + 1
	typeTo := typeFrom
	for typeTo < len(sigs) {
		tx := toks[sigs[typeTo]].Text
		if tx == "&&" || tx == ")" {
			break
		}
		typeTo++
	}
	if typeTo <= typeFrom {
		return nil
	}
	// 类型文本结束位置：遇到 &&/) 时用其下标，否则延续到 brace。
	typeEndIdx := brace
	if typeTo < len(sigs) {
		typeEndIdx = sigs[typeTo]
	}
	guardType := rawText(toks, sigs[typeFrom], typeEndIdx)
	// 尾部条件：type 之后的 && 起，到 brace 前的原始 token（保留排版）。
	tail := ""
	if typeTo < len(sigs) && toks[sigs[typeTo]].Text == "&&" {
		tail = rawText(toks, sigs[typeTo], brace)
	}
	// 括号/取反形态：type 之后应紧接 ')'。
	if negated || first == "(" {
		if typeTo >= len(sigs) || toks[sigs[typeTo]].Text != ")" {
			return nil
		}
	}

	// 构造节点：把条件区间 [start,brace) 的全部 token 作为叶子挂进去（无损）。
	n := &Node{Kind: NTypeGuard}
	for k := start; k < brace; k++ {
		n.Add(Leaf(classifyLeaf(toks[k]), toks[k], k))
	}
	n.Name = strings.Join(recvToks, ".")
	n.RecvToks = recvToks
	n.GuardType = guardType
	n.GuardNegated = negated
	n.GuardLead = lead
	n.GuardTail = tail
	// 变量名后缀取 if token 的行列（对齐 syntax.Guard.Pos = toks[ifIdx].Pos）。
	// start 是条件起点（if 后第一个 token），往前跳过 trivia 找 'if'。
	for k := start - 1; k >= 0; k-- {
		if isTrivia(toks[k]) {
			continue
		}
		if toks[k].Text == "if" {
			ip := toks[k].Pos
			n.GuardPosLine, n.GuardPosCol = ip.Line, ip.Col
		}
		break
	}
	p.pos = brace
	return n
}

// tryParseDestructure 尝试把当前位置解析为对象解构语句：
//
//	{ name, age } := rhs       （短声明）
//	var { name, age } = rhs    （var 声明）
//
// 命中时构造 NDestructure 节点（把 [start,end) 全部 token 作为叶子挂入，无损 round-trip），
// 填充字段名、是否 var、rhs 首 token 下标；p.pos 推进到语句结束（换行/`}` 前）。
// 未命中回退到 start 并返回 nil。
func (p *parser) tryParseDestructure() *Node {
	start := p.pos
	toks := p.toks
	// 显著 token（非 trivia）下标序列，直到语句边界（换行 / ';' / EOF）。
	sig := make([]int, 0, 12)
	k := start
	for k < len(toks) {
		t := toks[k]
		if t.Kind == syntaxapi.EOF {
			break
		}
		// 语句边界：换行/分号（含其 trivia 属性）先判，避免被 isTrivia 吞掉。
		if t.Text == "\n" || t.Text == ";" {
			break
		}
		if isTrivia(t) {
			k++
			continue
		}
		sig = append(sig, k)
		k++
	}
	if len(sig) < 5 {
		return nil
	}
	// 形态：可选 var，然后 '{'。
	i := 0
	useVar := false
	if toks[sig[i]].Kind == syntaxapi.Ident && toks[sig[i]].Text == "var" {
		useVar = true
		i++
	}
	if i >= len(sig) || toks[sig[i]].Text != "{" {
		return nil
	}
	i++ // 跳过 '{'
	// 字段名：ident (, ident)+，直到 '}'。
	names := []string{}
	for i < len(sig) {
		tt := toks[sig[i]]
		if tt.Text == "}" {
			break
		}
		if tt.Kind == syntaxapi.Ident && tt.Text != "" {
			// 排除关键字 var（字段名不会是 var）。
			names = append(names, tt.Text)
		} else if tt.Text != "," {
			return nil
		}
		i++
	}
	if i >= len(sig) || toks[sig[i]].Text != "}" || len(names) == 0 {
		return nil
	}
	i++ // 跳过 '}'
	// 赋值符：短声明 := 或 var 形态 =。
	if i >= len(sig) {
		return nil
	}
	op := toks[sig[i]].Text
	if (useVar && op != "=") || (!useVar && op != ":=" && op != "=") {
		return nil
	}
	i++ // 跳过赋值符
	if i >= len(sig) {
		return nil
	}
	rhsFrom := sig[i]

	// 语句结束位置：rhsFrom 之后到换行/`;`/EOF。
	// 注意 `}` 不能一律当边界：右值若是裸对象字面量 `= { name: "x" }`，
	// 其闭合 `}` 属于右值本身（按括号深度配对），提前截断会丢掉它导致产物非法。
	// 只有深度归零后遇到的闭合符（外层语句块结束）才是边界。
	end := k
	depth := 0
scanEnd:
	for end < len(toks) && toks[end].Kind != syntaxapi.EOF && toks[end].Text != "\n" && toks[end].Text != ";" {
		switch toks[end].Text {
		case "{", "(", "[":
			depth++
		case "}", ")", "]":
			if depth == 0 {
				break scanEnd // 外层块闭合，停在它之前
			}
			depth--
		}
		end++
	}

	n := &Node{Kind: NDestructure, From: start, To: end}
	for t := start; t < end; t++ {
		n.Add(Leaf(classifyLeaf(toks[t]), toks[t], t))
	}
	n.DsNames = names
	n.DsUseVar = useVar
	n.DsRhsFrom = rhsFrom
	p.pos = end
	return n
}

// parseEnum 解析 enum 声明：`enum name [underlying] { member, member = value, ... }`。
// 名字存入 Name，底层类型（默认 int）存入 EnumUnderlying，成员名/显式值存入 EnumMembers。
// 所有 token 作为叶子挂进节点，保证无损 round-trip。
func (p *parser) parseEnum() *Node {
	n := &Node{Kind: NEnum}
	p.eatText(n, "enum", NKeyword)
	p.eatTrivia(n)
	// 名字
	if !p.atEnd() && p.cur().Kind == syntaxapi.Ident {
		idx := p.pos
		id := Leaf(NIdent, p.cur(), idx)
		id.Name = p.cur().Text
		n.Add(id)
		n.Name = p.cur().Text
		p.pos++
	}
	p.eatTrivia(n)
	// 可选底层类型（int / string）
	if !p.atEnd() && p.cur().Kind == syntaxapi.Ident && (p.cur().Text == "int" || p.cur().Text == "string") {
		n.EnumUnderlying = p.cur().Text
		idx := p.pos
		n.Add(Leaf(NIdent, p.cur(), idx))
		p.pos++
		p.eatTrivia(n)
	}
	if n.EnumUnderlying == "" {
		n.EnumUnderlying = "int"
	}
	// '{' 成员 '}'
	if !p.atEnd() && p.cur().Text == "{" {
		p.eatText(n, "{", NPunct)
		for !p.atEnd() && p.cur().Text != "}" {
			if isTrivia(p.cur()) {
				idx := p.pos
				n.Add(Leaf(NTrivia, p.cur(), idx))
				p.pos++
				continue
			}
			if p.cur().Text == "," {
				idx := p.pos
				n.Add(Leaf(NPunct, p.cur(), idx))
				p.pos++
				continue
			}
			// 成员：ident [= value]
			if p.cur().Kind == syntaxapi.Ident {
				mem := &Node{Kind: NEnumMember}
				idx := p.pos
				mn := Leaf(NIdent, p.cur(), idx)
				mn.Name = p.cur().Text
				mem.Add(mn)
				mem.Name = p.cur().Text
				p.pos++
				info := EnumMemberInfo{Name: mem.Name}
				// 可选 = value（到 ',' 或 '}'）。先暂存 trivia，确认是 '=' 才纳入 mem。
				saved := p.pos
				var eqTrivia []*Node
				for !p.atEnd() && isTrivia(p.cur()) {
					ti := p.pos
					eqTrivia = append(eqTrivia, Leaf(NTrivia, p.cur(), ti))
					p.pos++
				}
				if !p.atEnd() && p.cur().Text == "=" {
					mem.Children = append(mem.Children, eqTrivia...)
					ei := p.pos
					mem.Add(Leaf(NPunct, p.cur(), ei))
					p.pos++
					p.eatTrivia(mem)
					var val strings.Builder
					for !p.atEnd() && p.cur().Text != "," && p.cur().Text != "}" {
						vi := p.pos
						mem.Add(Leaf(classifyLeaf(p.cur()), p.cur(), vi))
						val.WriteString(p.cur().Text)
						p.pos++
					}
					info.Value = strings.TrimSpace(val.String())
				} else {
					p.pos = saved
				}
				n.EnumMembers = append(n.EnumMembers, info)
				n.Add(mem)
				continue
			}
			// 其他 token 保守透传
			idx := p.pos
			n.Add(Leaf(classifyLeaf(p.cur()), p.cur(), idx))
			p.pos++
		}
		if !p.atEnd() && p.cur().Text == "}" {
			p.eatText(n, "}", NPunct)
		}
	}
	return n
}

// tryParseCompositeLit 尝试解析切片复合字面量 `[]T{ elem, ... }`。
// 命中时构造 NCompositeLit（首个子节点为 NSliceType，其余为 '{' 到匹配 '}' 的叶子），
// 保留全部 token 无损；否则回退 p.pos 并返回 nil。
func (p *parser) tryParseCompositeLit() *Node {
	start := p.pos
	toks := p.toks
	// '[' ']'（允许中间 trivia）
	if start >= len(toks) || toks[start].Text != "[" {
		return nil
	}
	k := start + 1
	for k < len(toks) && isTrivia(toks[k]) {
		k++
	}
	if k >= len(toks) || toks[k].Text != "]" {
		return nil
	}
	k++
	// 元素类型：用 parseType 解析（p.pos 指向类型起点）。
	typeStart := k
	p.pos = k
	typeNode := p.parseType()
	if typeNode == nil {
		p.pos = start
		return nil
	}
	k = p.pos
	// 跳过类型后 trivia，期待 '{'
	for k < len(toks) && isTrivia(toks[k]) {
		k++
	}
	if k >= len(toks) || toks[k].Text != "{" {
		p.pos = start
		return nil
	}
	// 构造节点：'[' .. ']'（到类型起点前）+ 类型节点 + '{' .. '}'。
	n := &Node{Kind: NCompositeLit}
	for t := start; t < typeStart; t++ {
		n.Add(Leaf(classifyLeaf(toks[t]), toks[t], t))
	}
	n.Add(typeNode)
	// 类型与 '{' 之间可能有 trivia，也要保留。
	for t := p.pos; t < k; t++ {
		n.Add(Leaf(NTrivia, toks[t], t))
	}
	// 【AST 4b】花括号体走统一元素结构化主体。
	next := p.parseCompositeElements(n, k)
	if next < 0 {
		p.pos = start
		return nil
	}
	p.pos = next
	return n
}

// finishCompositeFromType 在已解析出类型节点（p.pos 指向类型之后）时，
// 若其后紧跟 '{' 则把类型节点 + 花括号元素包成 NCompositeLit（叶子保序无损）。
// 用于匿名 struct/interface 复合字面量 `struct{...}{...}`。
func (p *parser) finishCompositeFromType(typeNode *Node) *Node {
	start := p.pos
	toks := p.toks
	k := start
	for k < len(toks) && isTrivia(toks[k]) {
		k++
	}
	if k >= len(toks) || toks[k].Text != "{" {
		return nil
	}
	n := &Node{Kind: NCompositeLit}
	n.Add(typeNode)
	for t := start; t < k; t++ {
		n.Add(Leaf(NTrivia, toks[t], t))
	}
	// 【AST 4b】花括号体走统一元素结构化主体。
	next := p.parseCompositeElements(n, k)
	if next < 0 {
		return nil
	}
	p.pos = next
	return n
}

// isCompositeLitBraceAt 判断 token 流中 brace 处的 '{' 是否为「复合字面量的体」
// （[]T{...} / map[K]V{...} / T{...} / pkg.T{...} / struct{...}{...}）。
// 这是词法辅助的宽松判据，供独立 token 片段使用；for/switch header 扫描必须
// 走 isCompositeLitBraceInControlHeader，避免把 selector/index 值表达式后的
// body '{' 误判成复合字面量体。
func isCompositeLitBraceAt(toks []syntaxapi.Token, from, brace int) bool {
	return isCompositeLitBraceAtMode(toks, from, brace, false)
}

// isCompositeLitBraceInControlHeader 是 for/switch 头部专用的严格判据。
// 与宽松版不同，它不把裸 `.` / `[` / `]` 当成字面量标志：这些 token 更常见于
// `range t.M`、`switch runtime.GOOS`、`switch s[i]` 这类值表达式，后面的 '{'
// 是循环体 / switch body。字面量体仅由赋值锚点或配对 '}' 后的 body '{' 确认。
func isCompositeLitBraceInControlHeader(toks []syntaxapi.Token, from, brace int) bool {
	return isCompositeLitBraceAtMode(toks, from, brace, true)
}

func isCompositeLitBraceAtMode(toks []syntaxapi.Token, from, brace int, controlHeader bool) bool {
	if brace <= from || brace >= len(toks) {
		return false
	}
	// brace 前最近的非 trivia token。
	prev := brace - 1
	for prev >= from && isTrivia(toks[prev]) {
		prev--
	}
	if prev < from {
		return false
	}
	pt := toks[prev]
	if pt.Text == "}" {
		// struct{X int}{...} / interface{...}{...}：配对 '{' 前是 struct/interface。
		return braceHasTypeKeywordBefore(toks, from, prev)
	}
	if pt.Kind != syntaxapi.Ident && !(!controlHeader && pt.Text == "]") {
		// 控制头里 ']' 结尾几乎必是索引值表达式（switch s[i] { ... }），不是类型尾。
		return false
	}
	// 取最近值位置锚点之后的片段，并记录锚点种类。
	seg, anchor := from, ""
	for i := from; i < brace; i++ {
		if isTrivia(toks[i]) {
			continue
		}
		switch toks[i].Text {
		case "range", ":=", "=", ",", ";":
			seg, anchor = i+1, toks[i].Text
		}
	}
	// 赋值/逗号锚点后的裸类型名紧贴 '{'：一定是字面量（如 `i := T{..}`、
	// `f(T{..})`），无需配对前瞻。
	if (anchor == ":=" || anchor == "=" || anchor == ",") && prev+1 == brace {
		return true
	}
	pureType := true
	// strongMark: []/map/struct 等明确复合类型标记，无需紧贴校验即判为字面量。
	// selectorMark: 仅含 '.'（selector），既可能是 pkg.T{..} 字面量，也可能是
	// range 遍历的表达式 `range t.C {`（此时 brace 是循环体起始）。
	strongMark, selectorMark := false, false
	for i := seg; i < brace; i++ {
		t := toks[i]
		if isTrivia(t) {
			continue
		}
		switch t.Text {
		case ".":
			// selector 也可能是值表达式（switch runtime.GOOS / range t.M），
			// 控制头模式下交给配对 '}' 后的 token 判定。
			if !controlHeader {
				selectorMark = true
			}
		case "[", "]", "map", "struct", "interface", "chan", "<-", "func", "~":
			// [ / ] 也可能是 index 值表达式（switch s[i]），控制头模式下
			// 不直接判为字面量，仍交给配对 '}' 后的 token 判定。
			if !controlHeader {
				strongMark = true
			}
		case "range", ":=", "=", ",", ";",
			"+", "-", "*", "/", "%", "<", ">", "<=", ">=", "==", "!=", "&&", "||", "!":
			pureType = false
		default:
			if t.Kind != syntaxapi.Ident && t.Kind != syntaxapi.Number {
				pureType = false
			}
		}
	}
	if !pureType {
		return false
	}
	if !controlHeader {
		if strongMark {
			return true
		}
		// selector 判别（宽松词法模式）：
		//   - 无锚点（独立表达式 pkg.T{..}）→ 复合字面量；
		//   - range 锚点后的 selector（range t.C）→ 遍历表达式，brace 为 body；
		//   - 赋值/逗号锚点已在上方 prev+1==brace 分支处理。
		if selectorMark {
			return anchor != "range"
		}
	}
	// 控制头 / 裸标识符片段：必须紧贴 brace，且配对 '}' 之后紧跟 '{'（body），
	// 或紧跟 '.'（形如 `switch T{}.Field { ... }` 的字面量选择器续接）。
	if prev+1 != brace {
		return false
	}
	close := matchDelim(toks, brace, "{", "}")
	if close < 0 {
		return false
	}
	j := close + 1
	for j < len(toks) && isTrivia(toks[j]) {
		j++
	}
	if j >= len(toks) {
		return false
	}
	if toks[j].Text == "{" {
		return true
	}
	return controlHeader && toks[j].Text == "."
}

// braceHasTypeKeywordBefore 判断 closeIdx 处的 '}' 是 struct/interface 类型体闭合：
// 向前找其配对 '{'，再向前（跳 trivia）应为 struct 或 interface 关键字。
func braceHasTypeKeywordBefore(toks []syntaxapi.Token, from, closeIdx int) bool {
	depth := 0
	open := -1
	for i := closeIdx; i >= from; i-- {
		switch toks[i].Text {
		case "}":
			depth++
		case "{":
			depth--
			if depth == 0 {
				open = i
			}
		}
		if open >= 0 {
			break
		}
	}
	if open <= from {
		return false
	}
	k := open - 1
	for k >= from && isTrivia(toks[k]) {
		k--
	}
	return k >= from && (toks[k].Text == "struct" || toks[k].Text == "interface")
}

// tryParseNamedCompositeLit 解析具名复合字面量 `T{...}` / `pkg.T{...}`，建成 NCompositeLit。
// 入口 p.pos 指向类型名标识符。仅当类型名（可含 '.' 链）之后紧跟 '{' 时成立；
// 把类型叶子与花括号元素整体收进 NCompositeLit（叶子保序、round-trip 无损），
// 使 `t := T{}` 的右值是 NCompositeLit、短声明能推断出类型 T。
func (p *parser) tryParseNamedCompositeLit() *Node {
	// if 条件解析期间，标识符后的 '{' 是 then-block 而非复合字面量。
	if p.noNamedComposite {
		return nil
	}
	start := p.pos
	toks := p.toks
	// 类型名：Ident ('.' Ident)*，允许其中 trivia。
	k := start
	expectIdent := true
	for k < len(toks) {
		t := toks[k]
		if isTrivia(t) {
			k++
			continue
		}
		if expectIdent && t.Kind == syntaxapi.Ident {
			expectIdent = false
			k++
			continue
		}
		if !expectIdent && t.Text == "." {
			expectIdent = true
			k++
			continue
		}
		// 泛型实例化 L[T] / pkg.L[T, U]：'[' 后配对到 ']'，整体作为类型名一部分。
		// 支持 `for _, x := range L[string]{...}` 等泛型复合字面量（cmd/link dwarf.go）。
		if !expectIdent && t.Text == "[" {
			close := p.matchDelimAt(k, "[", "]")
			if close < 0 {
				return nil
			}
			k = close + 1
			continue
		}
		break
	}
	if expectIdent || k >= len(toks) { // 必须以完整类型名结束
		return nil
	}
	// 类型名之后（跳过 trivia）必须是 '{'。
	// 换行会触发分号插入：若类型名与 '{' 之间有 Newline，则 '{' 是语句块起始
	// 而非字面量体（典型：`_ = x` 换行后的 `{ ... }` 是独立块，不能被吞成 `x{...}`，
	// 否则会丢掉块内的短声明遮蔽）。空格/注释不打断字面量，只有换行打断。
	// 注意：k 的类型名扫描循环已把 trivia（含换行）跳过，故换行可能已落在 [start,k)
	// 区间内并被当作类型名的一部分加入——必须在那里就拦截，见上方扫描循环。
	for t := start; t < k; t++ {
		if toks[t].Kind == syntaxapi.Newline {
			return nil
		}
	}
	b := k
	for b < len(toks) && isTrivia(toks[b]) {
		if toks[b].Kind == syntaxapi.Newline {
			return nil
		}
		b++
	}
	if b >= len(toks) || toks[b].Text != "{" {
		return nil
	}
	// 构造节点：类型名叶子（start..k）+ 类型与 '{' 间 trivia（k..b）+ '{'..'}'。
	n := &Node{Kind: NCompositeLit}
	for t := start; t < k; t++ {
		n.Add(Leaf(classifyLeaf(toks[t]), toks[t], t))
	}
	for t := k; t < b; t++ {
		n.Add(Leaf(NTrivia, toks[t], t))
	}
	// 【AST 第四轮 4b】花括号体走统一元素结构化主体（值建成子树、字段名/逗号/trivia 散叶）。
	next := p.parseCompositeElements(n, b)
	if next < 0 {
		return nil
	}
	p.pos = next
	return n
}

// tryParseMapCompositeLit 解析 map[K]V{...} 复合字面量，建成 NCompositeLit。
// 入口 p.pos 指向 'map'。先用 parseTypeAtom 解析 map 类型（NCompositeType），
// 若其后紧跟 '{' 则把类型叶 + 花括号元素整体收进 NCompositeLit（叶子保序、round-trip 无损）。
func (p *parser) tryParseMapCompositeLit() *Node {
	start := p.pos
	toks := p.toks
	typeNode := p.parseTypeAtom() // 消费 map[K]V，p.pos 指向 V 之后
	if typeNode == nil || typeNode.Kind != NCompositeType {
		p.pos = start
		return nil
	}
	typeEnd := p.pos // V 之后（不含后续 trivia）
	k := typeEnd
	for k < len(toks) && isTrivia(toks[k]) {
		k++
	}
	if k >= len(toks) || toks[k].Text != "{" {
		p.pos = start
		return nil
	}
	n := &Node{Kind: NCompositeLit}
	// map 类型的叶子（start..typeEnd，含其中 trivia）。
	for t := start; t < typeEnd; t++ {
		n.Add(Leaf(classifyLeaf(toks[t]), toks[t], t))
	}
	// 类型与 '{' 之间的 trivia。
	for t := typeEnd; t < k; t++ {
		n.Add(Leaf(NTrivia, toks[t], t))
	}
	// 【AST 4b】花括号体走统一元素结构化主体。
	next := p.parseCompositeElements(n, k)
	if next < 0 {
		p.pos = start
		return nil
	}
	p.pos = next
	return n
}

// tryParseObjectLit 解析表达式位置的匿名对象字面量 `{ field: value, ... }`，
// 建成 NCompositeLit 并打 IsAnonObjectLit 标记（无类型前缀，区别于 T{...}/[]T{...}/map{...}）。
// 从 '{' 到匹配 '}' 的全部 token 作为叶保序挂进节点，round-trip 无损；p.pos 推进到 '}' 之后。
// 期望类型不在解析期定（此时尚无 resolver），由 InferTypes 依据父上下文旁挂。
func (p *parser) tryParseObjectLit() *Node {
	n, end := p.buildObjectLitAt(p.pos)
	if n == nil {
		return nil
	}
	p.pos = end + 1
	return n
}

// parseCompositeElements 从 toks[open]=='{' 起扫描到匹配的 '}'，把花括号内的元素
// 结构化后 Add 进 n，返回闭合 '}' 之后的下标（失败返回 -1）。
//
// 【AST 第四轮 4b】元素结构化的统一主体：字段名（Ident/Lit）、':'、顶层逗号、
// 花括号与 trivia 全部保持散叶（保证各 emit consumer 的 `Ident ':'` 相邻模式不变、
// 以及 Print 无损）；只有每个元素的"值"用 parseExpr 建成完整子树
// （getName()→NCall、getAge()+1→NBinary、Inner{X:1}→NCompositeLit）。
// 这样参与语义的表达式是完整子树，而下游按字段名扫描的逻辑零改动。
//
// 六个复合字面量入口（切片/匿名struct/具名T{}/map/匿名对象/嵌套）共享本函数，
// 只保留各自"类型前缀如何建成 n"的差异。
func (p *parser) parseCompositeElements(n *Node, open int) int {
	toks := p.toks
	close := p.matchDelimAt(open, "{", "}")
	if close < 0 {
		return -1
	}
	// '{' 散叶。
	n.Add(Leaf(classifyLeaf(toks[open]), toks[open], open))
	i := open + 1
	for i < close {
		// 元素边界：本层级的下一个顶层 ','，或闭合 '}'。
		// 原手写 depth 循环与 findTopLevelToken 逐字等价（找不到时停在 close）。
		elemEnd := findTopLevelToken(toks, i, close, ",")
		if elemEnd < 0 {
			elemEnd = close
		}
		p.parseCompositeElement(n, i, elemEnd)
		// 顶层逗号散叶。
		if elemEnd < close && toks[elemEnd].Text == "," {
			n.Add(Leaf(classifyLeaf(toks[elemEnd]), toks[elemEnd], elemEnd))
			i = elemEnd + 1
		} else {
			i = elemEnd
		}
	}
	// '}' 散叶。
	n.Add(Leaf(classifyLeaf(toks[close]), toks[close], close))
	return close + 1
}

// parseCompositeElement 解析单个元素区间 [from,to)。若区间内存在顶层 ':'，
// 则 ':' 之前是键（散叶）、之后是值（子树）；否则整段是值（positional 元素）。
func (p *parser) parseCompositeElement(n *Node, from, to int) {
	toks := p.toks
	// 顶层冒号切分：原手写 depth 循环与 findTopLevelToken 语义逐字等价，
	// 收敛到通用能力（AST 第五轮 P3），三类括号统一计入深度。
	colon := findTopLevelToken(toks, from, to, ":")
	if colon < 0 {
		// positional 元素：整段作为值。
		p.parseCompositeValue(n, from, to)
		return
	}
	// 【AST P1】key 段：单 token（struct 字段名 / 标识符或字面量 key）保持散叶，
	// 复合表达式（多 token，如 map key `1+2` / `g()` / `a.b`）建结构化子树。
	// Go struct 字段名与 map key 语法不同——字段名必须是单个标识符，不能一刀切
	// 当表达式解析，否则会破坏 emit 的字段名大写/默认值补全与 infer 的字段识别。
	if compositeKeyNeedsTree(toks, from, colon) {
		p.parseCompositeValue(n, from, colon) // 复用值解析：前导/尾部 trivia 散叶 + parseExpr 子树
	} else {
		for i := from; i < colon; i++ {
			n.Add(Leaf(classifyLeaf(toks[i]), toks[i], i))
		}
	}
	n.Add(Leaf(classifyLeaf(toks[colon]), toks[colon], colon))
	// value 段结构化。
	p.parseCompositeValue(n, colon+1, to)
}

// compositeKeyNeedsTree 判断复合字面量的 key 区间 [from,to) 是否应建成结构化子树。
// 判据：非 trivia token 数 > 1 即复合表达式（1+2 / g() / a.b / 1<<2 等），
// 需建子树；单 token（标识符字段名、字面量 key）保持散叶，避免误伤 struct 字段名链路。
func compositeKeyNeedsTree(toks []syntaxapi.Token, from, to int) bool {
	n := 0
	for i := from; i < to; i++ {
		if isTrivia(toks[i]) || toks[i].Kind == syntaxapi.EOF {
			continue
		}
		n++
		if n > 1 {
			return true
		}
	}
	return false
}

// parseCompositeValue 把值区间 [from,to) 结构化：前导 trivia 散叶，
// 首个非 trivia token 起用 parseExpr(0) 建子树；子树未覆盖的尾部 trivia 补散叶。
// parseExpr 遇到元素边界（顶层 ',' / '}' / ':'）会自然停止，不会越界。
func (p *parser) parseCompositeValue(n *Node, from, to int) {
	// 统一走区间受限解析：parseExpr 越界/倒退（畸形输入或边界异常）时回退散叶，
	// 保证不越过当前元素边界、不重复消费/丢 token、Parent 正确（AST P2-2）。
	p.addParsedExprRange(n, from, to)
}

// buildObjectLitAt 从 toks[start]=='{' 建一个匿名对象字面量 NCompositeLit，
// 返回节点与闭合 '}' 的下标；未闭合返回 (nil, -1)。
//
// 字段值位置的嵌套 `{...}` 递归建成内层 NCompositeLit 子节点（而非散叶），
// 这样推断阶段能按「父期望类型 + 字段名」给内层旁挂类型，emit 只读旁挂。
// 所有 token 仍按原文顺序作为叶子/子树挂入，Print(Parse(src))==src 无损。
func (p *parser) buildObjectLitAt(start int) (*Node, int) {
	toks := p.toks
	if start >= len(toks) || toks[start].Text != "{" {
		return nil, -1
	}
	// 复用统一的括号匹配确认花括号闭合，避免半途失败污染调用方位置。
	end := p.matchDelimAt(start, "{", "}")
	if end < 0 {
		return nil, -1 // 未闭合，回退给调用方当普通标点
	}
	// 【AST 4b】花括号体走统一元素结构化主体。字段值位置的嵌套 `{...}` 由
	// parseExpr→parsePrimary→tryParseObjectLit 递归建成独立 NCompositeLit 子节点，
	// 与重构前的内层递归等价（infer 仍可按「父期望类型+字段名」旁挂内层类型）。
	n := &Node{Kind: NCompositeLit}
	next := p.parseCompositeElements(n, start)
	if next < 0 {
		return nil, -1
	}
	return n, next - 1 // 保持返回闭合 '}' 下标的既有语义
}

// parseLambdaTail 在 parseExpr 观察到 '=>' 时构造 NLambda 节点。
// left 是箭头左侧已解析的参数区（单 Ident 或 NParen 括号参数）。
// 从 '=>' 起扫描 body 到表达式边界（顶层逗号/右括号/分号/换行/EOF，跳过嵌套深度），
// 把 ['=>', bodyEnd) 全部 token 作为叶子挂进节点（无损 round-trip），填充语义字段。
func (p *parser) parseLambdaTail(left *Node, triviaFrom int) *Node {
	start := p.pos // '=>' 下标
	toks := p.toks
	arrowIdx := start

	// 参数语义：从 left 提取。
	params := lambdaParamsFromNode(left)
	if params == nil && left.Kind != NParen {
		return nil // 参数区不是标识符/括号，不识别为 lambda
	}

	// body 起点：'=> ' 之后第一个显著 token。
	bodyFrom := arrowIdx + 1
	for bodyFrom < len(toks) && isTrivia(toks[bodyFrom]) {
		bodyFrom++
	}
	if bodyFrom >= len(toks) || toks[bodyFrom].Kind == syntaxapi.EOF {
		return nil
	}
	// body 终点：深度扫描。
	bodyEnd := lambdaBodyEndIdx(toks, bodyFrom)

	n := &Node{Kind: NLambda, From: left.From, To: bodyEnd}
	// left 作为首个子节点（参数原文，无损）；left 与 '=>' 之间的 trivia（如空格）也要保留。
	left.Parent = n
	n.Add(left)
	for k := triviaFrom; k < arrowIdx; k++ {
		n.Add(Leaf(NTrivia, toks[k], k))
	}
	// 【AST 第三轮】body 只有一份权威表示：不再逐叶 Add body 散叶，而是把结构化
	// 子树作为真实子节点纳入 Children（其叶引用同一批 token，Print 仍无损）。
	// 保留 '=>' 及其后 trivia（[arrowIdx, bodyFrom)），body 由下方子树覆盖。
	for k := arrowIdx; k < bodyFrom && k < len(toks); k++ {
		n.Add(Leaf(classifyLeaf(toks[k]), toks[k], k))
	}
	n.LambdaParams = params
	p.attachLambdaBody(n, bodyFrom, bodyEnd)
	p.pos = bodyEnd
	return n
}

// attachLambdaBody 把 [bodyFrom, bodyEnd) 的 body 挂到已建好的 NLambda 上：
// 拼 n.LambdaBody 文本（推断用），并把 block/expr 的**结构化子树**作为真实子节点
// 纳入 Children（叶子引用同批 token，Print 无损），尾部未被子树消费的 trivia 补齐。
// 字段 LambdaBodyBlock/LambdaBodyExpr 仅作为指向该子节点的别名（同一对象，非第二棵树）。
//
// parseLambdaTail（左值箭头）与 parseParenLambda（括号参数箭头）的 body 处理完全同构，
// 抽此一份权威，避免两处逐字重复漂移。调用方各自负责参数解析、left/trivia 的 Add，
// 并在返回前设置 p.pos = bodyEnd。
func (p *parser) attachLambdaBody(n *Node, bodyFrom, bodyEnd int) {
	toks := p.toks
	// body 原文（显著 token 拼接，推断用）。
	var bodyText strings.Builder
	for k := bodyFrom; k < bodyEnd; k++ {
		if isTrivia(toks[k]) || toks[k].Kind == syntaxapi.EOF {
			continue
		}
		bodyText.WriteString(toks[k].Text)
	}
	n.LambdaBody = bodyText.String()

	// block body：body 首 token 是 '{' 且非对象字面量（{ x: a } 形态保留为返回值）。
	if toks[bodyFrom].Text == "{" && !lambdaIsObjectLiteralBody(toks, bodyFrom, bodyEnd) {
		n.LambdaBlock = true
		blk := p.parseLambdaBodyBlock(bodyFrom, bodyEnd)
		if blk != nil {
			blk.Parent = n
			n.Add(blk)
			// 补子树未覆盖的尾部 trivia（如 `{ } ` 后的空格），保证 Print 无损。
			for k := blk.To; k < bodyEnd && k < len(toks); k++ {
				n.Add(Leaf(NTrivia, toks[k], k))
			}
		}
		n.LambdaBodyBlock = blk
	} else {
		// 表达式体：结构化表达式子树纳入 Children（同一份权威表示）。
		expr := p.parseLambdaBodyExpr(bodyFrom, bodyEnd)
		if expr != nil {
			expr.Parent = n
			n.Add(expr)
			// parseExpr 在表达式末尾停止，尾部 trivia（如 `x+1 ` 后的空格）未被
			// 子树消费；补进 Children 保证 Print(Parse(src))==src。
			for k := expr.To; k < bodyEnd && k < len(toks); k++ {
				n.Add(Leaf(NTrivia, toks[k], k))
			}
		}
		n.LambdaBodyExpr = expr
	}
}

// parseLambdaBodyBlock 从 token 区间 [from,to) 复用 parseBlock 建一棵结构化 NBlock
// 子树（已纳入 NLambda.Children，与 LambdaBodyBlock 字段指向同一节点）。只在临时
// pos 上解析并恢复，叶子引用同批 token，故 Print 无损。解析后由调用方设置 Parent
// 并 Add 到 Children。
func (p *parser) parseLambdaBodyBlock(from, to int) *Node {
	saved := p.pos
	p.pos = from
	var blk *Node
	if !p.atEnd() && p.cur().Text == "{" {
		blk = p.parseBlock()
	}
	p.pos = saved
	if blk != nil {
		annotate(blk)
	}
	return blk
}

// parseLambdaBodyExpr 从 token 区间 [from,to) 复用 parseExpr 建一棵表达式子树
// （已纳入 NLambda.Children，与 LambdaBodyExpr 字段指向同一节点）。只在临时 pos
// 上解析，解析完恢复调用方的 pos（由调用方置回 bodyEnd）。子树叶子引用同批 token，
// 故 Print 无损。
func (p *parser) parseLambdaBodyExpr(from, to int) *Node {
	saved := p.pos
	p.pos = from
	var expr *Node
	if !p.atEnd() && !isTrivia(p.cur()) {
		expr = p.parseExpr(0)
	}
	p.pos = saved
	// 投影视图，使 body 子树带 BinaryView/CallView 等（供推断/emit 使用）；
	// 子树由调用方纳入 Children，这里只负责 View 投影。
	if expr != nil {
		annotate(expr)
	}
	return expr
}

// lambdaParamsFromNode 从参数区节点提取参数语义。单 Ident → 1 参数；
// NParen → 解析括号内的 `name [type] , ...`；失败返回 nil（空括号返回空 slice 非 nil）。
func lambdaParamsFromNode(n *Node) []LambdaParamInfo {
	if n.Kind == NIdent {
		return []LambdaParamInfo{{Name: n.Name}}
	}
	if n.Kind != NParen {
		return nil
	}
	// 按顶层逗号把 Children 分段，每段提取 name + 可选 type。
	// Children 形如 '(' [ident|NSliceType|NUnion] [, trivia ...] ... ')'。
	segments := make([][]*Node, 1)
	for _, c := range n.Children {
		if c.Kind == NPunct && c.Text() == "," {
			segments = append(segments, nil)
			continue
		}
		if c.Kind == NTrivia || (c.Kind == NPunct && (c.Text() == "(" || c.Text() == ")")) {
			continue
		}
		segments[len(segments)-1] = append(segments[len(segments)-1], c)
	}
	var out []LambdaParamInfo
	for _, seg := range segments {
		if len(seg) == 0 {
			continue
		}
		info := LambdaParamInfo{Name: seg[0].Name}
		if info.Name == "" {
			info.Name = seg[0].Text()
		}
		// 第二个及之后的子节点拼成类型文本。
		if len(seg) > 1 {
			var tb strings.Builder
			for _, c := range seg[1:] {
				tb.WriteString(nodeFlatText(c))
			}
			info.TypeText = tb.String()
		}
		out = append(out, info)
	}
	return out
}

// lambdaBodyEndIdx 从 body 起点按括号深度扫描，返回 body 结束下标（开区间）。
// 顶层分隔符：逗号/分号/右括号/右方括号/右花括号/换行(非续行)/EOF。
func lambdaBodyEndIdx(toks []syntaxapi.Token, start int) int {
	depth := 0
	lastSig := -1
	for i := start; i < len(toks); i++ {
		t := toks[i]
		switch t.Text {
		case "(", "[", "{":
			depth++
			lastSig = i
			continue
		case ")", "]", "}":
			if depth == 0 {
				return i
			}
			depth--
			lastSig = i
			continue
		case ",", ";":
			if depth == 0 {
				return i
			}
			lastSig = i
			continue
		}
		if t.Kind == syntaxapi.Space || t.Kind == syntaxapi.Comment {
			continue
		}
		if t.Kind == syntaxapi.Newline {
			if depth == 0 && !lambdaContinuesAfter(lastSig, toks) {
				return i
			}
			continue
		}
		if t.Kind == syntaxapi.EOF {
			return i
		}
		lastSig = i
	}
	return len(toks)
}

// lambdaContinuesAfter 判断换行前最后有效 token 是否表示表达式未完结（续行）。
func lambdaContinuesAfter(lastSig int, toks []syntaxapi.Token) bool {
	if lastSig < 0 {
		return false
	}
	switch toks[lastSig].Text {
	case "+", "-", "*", "/", "%", "<", ">", "<=", ">=", "==", "!=", "&&", "||",
		"=", ":=", "+=", "-=", "*=", "/=", "%=", "&", "|", "^", "<<", ">>", "&^", ".", "?", ":":
		return true
	}
	return false
}

// lambdaIsObjectLiteralBody 判断花括号 body 是否为对象字面量 `{ x: a, y: b }`（非语句块）。
func lambdaIsObjectLiteralBody(toks []syntaxapi.Token, from, to int) bool {
	if from >= to || toks[from].Text != "{" {
		return false
	}
	// 首个显著 token 应为 Ident 且后跟 ':'。
	i := from + 1
	for i < to && isTrivia(toks[i]) {
		i++
	}
	if i >= to || toks[i].Kind != syntaxapi.Ident {
		return false
	}
	j := i + 1
	for j < to && isTrivia(toks[j]) {
		j++
	}
	if j >= to || toks[j].Text != ":" {
		return false
	}
	return true
}

// parenHasTopArrow 从 from 起扫描到本层 ')'（depth 归零处），判断顶层是否有 '=>'。
func (p *parser) parenHasTopArrow(from int) bool {
	toks := p.toks
	depth := 0
	for i := from; i < len(toks); i++ {
		t := toks[i]
		switch t.Text {
		case "(", "[", "{":
			depth++
		case ")":
			if depth == 0 {
				return false
			}
			depth--
		case "]", "}":
			depth--
		case "=>":
			if depth == 0 && t.Kind == syntaxapi.Operator {
				return true
			}
		}
		if t.Kind == syntaxapi.EOF {
			return false
		}
	}
	return false
}

// parseParenLambda 解析括号内从当前位置起的箭头 lambda（参数区到 '=>'，body 到本层 ')'）。
// 构造 NLambda 节点并挂全部原文叶子（无损），p.pos 推进到 body 结束（')' 前）。
func (p *parser) parseParenLambda() *Node {
	toks := p.toks
	start := p.pos
	// 找顶层 '=>'。
	arrow := -1
	depth := 0
	for i := start; i < len(toks); i++ {
		t := toks[i]
		switch t.Text {
		case "(", "[", "{":
			depth++
		case ")":
			if depth == 0 {
				break
			}
			depth--
		case "]", "}":
			depth--
		case "=>":
			if depth == 0 && t.Kind == syntaxapi.Operator {
				arrow = i
			}
		}
		if arrow >= 0 || t.Kind == syntaxapi.EOF {
			break
		}
	}
	if arrow < 0 {
		return nil
	}
	// 参数区：start..arrow 的显著 token → 参数语义。
	params := lambdaParamsFromTokenRange(toks, start, arrow)
	// body 起点与终点。
	bodyFrom := arrow + 1
	for bodyFrom < len(toks) && isTrivia(toks[bodyFrom]) {
		bodyFrom++
	}
	if bodyFrom >= len(toks) || toks[bodyFrom].Kind == syntaxapi.EOF {
		return nil
	}
	bodyEnd := lambdaBodyEndIdx(toks, bodyFrom)

	n := &Node{Kind: NLambda, From: start, To: bodyEnd}
	// 【AST 第三轮】body 结构化子树纳入 Children（一份权威），此处只 Add 参数到 body
	// 起点（含 '=>' 及 trivia）；body 区间由下方子树覆盖，Print 仍无损。
	for k := start; k < bodyFrom && k < len(toks); k++ {
		n.Add(Leaf(classifyLeaf(toks[k]), toks[k], k))
	}
	n.LambdaParams = params
	p.attachLambdaBody(n, bodyFrom, bodyEnd)
	p.pos = bodyEnd
	return n
}

// lambdaParamsFromTokenRange 从 token 区间按逗号分段提取 lambda 参数语义。
func lambdaParamsFromTokenRange(toks []syntaxapi.Token, from, to int) []LambdaParamInfo {
	segments := make([][]*Node, 1)
	for i := from; i < to; i++ {
		t := toks[i]
		if isTrivia(t) {
			continue
		}
		// 跳过参数区包裹括号 `()`：parseParenLambda 从 '(' 起调用时，区间首/尾
		// 是参数区自己的括号，不是参数名（否则空参数 `()` 会解析出一个名为 '(' 的参数）。
		if t.Kind == syntaxapi.Operator && (t.Text == "(" || t.Text == ")") {
			continue
		}
		if t.Kind == syntaxapi.Operator && t.Text == "," {
			segments = append(segments, nil)
			continue
		}
		segments[len(segments)-1] = append(segments[len(segments)-1], Leaf(classifyLeaf(t), t, i))
	}
	var out []LambdaParamInfo
	for _, seg := range segments {
		if len(seg) == 0 {
			continue
		}
		name := seg[0].Name
		if name == "" {
			name = seg[0].Text()
		}
		info := LambdaParamInfo{Name: name}
		if len(seg) > 1 {
			var tb strings.Builder
			for _, c := range seg[1:] {
				tb.WriteString(c.Text())
			}
			info.TypeText = tb.String()
		}
		out = append(out, info)
	}
	return out
}
