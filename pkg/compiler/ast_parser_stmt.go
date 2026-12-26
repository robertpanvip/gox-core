// ast_parser_stmt.go —— 语句：块/if/for/switch/select/赋值/错误传播。
// 从原 parser.go 按职能边界机械切分，函数体逐字不变。

package compiler

import (
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

func (p *parser) isStmtStart(t syntaxapi.Token) bool {
	if t.Kind != syntaxapi.Ident && t.Text != ";" {
		return false
	}
	switch t.Text {
	case "return", "if", "for", "switch", "select", "defer", "go",
		"break", "continue", "goto", "fallthrough", "const", "type", ";":
		return true
	case "var", "sig", "let":
		return p.stmtIsVarDecl()
	}
	// 标签语句 `L:`（标识符后紧跟冒号）。
	if t.Kind == syntaxapi.Ident && p.pos+1 < len(p.toks) && p.toks[p.pos+1].Text == ":" {
		return true
	}
	return false
}

// parseBlock 解析 { ... } 语句块。内部语句按行/标点解析，trivia 无损挂接。
func (p *parser) parseBlock() *Node {
	n := &Node{Kind: NBlock}
	p.eatText(n, "{", NPunct)
	for !p.atEnd() {
		blockBefore := p.pos
		t := p.cur()
		idx := p.pos
		if t.Text == "{" {
			// destructure 探测优先于嵌套块：`{ a, b } := rhs`。
			if ds := p.tryParseDestructure(); ds != nil {
				n.Add(ds)
				if p.pos <= blockBefore {
					panic("tryParseDestructure 无进度")
				}
				continue
			}
			// 裸块语句 `{ ... }`：建成嵌套 NBlock，形成独立词法作用域。
			// 否则内层 `n := 1` 会散叶落在外层块，污染外层同名 sig 绑定。
			n.Add(p.parseBlock())
			if p.pos <= blockBefore {
				panic("parseBlock(nested) 无进度")
			}
			continue
		}
		if t.Text == "}" {
			// 嵌套 block 已由递归 parseBlock 消费其 '}'；此处只处理本块的闭合。
			p.eatText(n, "}", NPunct)
			break
		}
		if isTrivia(t) {
			n.Add(Leaf(NTrivia, t, idx))
			p.pos++
			continue
		}
		// var 形态 destructure：`var { a, b } = rhs`。
		if t.Kind == syntaxapi.Ident && t.Text == "var" {
			if ds := p.tryParseDestructure(); ds != nil {
				n.Add(ds)
				if p.pos <= blockBefore {
					panic("tryParseDestructure 无进度")
				}
				continue
			}
		}
		// 语句起始（含 Go 原生控制流/跳转/声明，交由 parseStmt 统一识别）。
		if p.isStmtStart(t) {
			n.Add(p.parseStmt())
			if p.pos <= blockBefore { // 保护
				panic("parseStmt 无进度 at " + p.toks[blockBefore].Text)
			}
			continue
		}
		// 表达式语句 / 赋值
		n.Add(p.parseExprStmt())
		if p.pos <= blockBefore { // 保护
			panic("parseBlock 无进度 at " + p.toks[blockBefore].Text)
		}
	}
	return n
}

// parseStmt 解析语句：return / if / for；其他关键字语句保守按表达式语句处理。
func (p *parser) parseStmt() *Node {
	if p.isIdentText("return") {
		n := &Node{Kind: NReturn}
		p.eatText(n, "return", NKeyword)
		// 多返回值 `return a, b`：把每个表达式解析成独立子节点，逗号与空白
		// 作为叶按原序挂进 NReturn——printer 只读 Children 故 round-trip 无损，
		// 语义层由 ReturnView.Values 投影出「返回值表达式列表」供递归推断消费。
		// parseExpr 在 ',' / ';' / ')' / '}' 处自然停止，循环逐个吃表达式。
		for !p.atEnd() {
			t := p.cur()
			if t.Text == "}" || t.Text == ")" || t.Text == ";" || t.Text == "\n" || t.Kind == syntaxapi.EOF {
				break
			}
			if t.Text == "," {
				n.Add(Leaf(NPunct, t, p.pos))
				p.pos++
				p.eatTrivia(n)
				continue
			}
			if isTrivia(t) {
				n.Add(Leaf(NTrivia, t, p.pos))
				p.pos++
				continue
			}
			before := p.pos
			n.Add(p.parseExpr(0))
			if p.pos <= before {
				break // 防死循环
			}
		}
		// 建树期就地判定 return 层的 JSX 形态诊断（对齐 compiler B9）：
		// return 后两个相邻 JSX 根 → jsx-multi-root；return 后直接跟 if → jsx-return-if。
		n.Issues = append(n.Issues, returnIssues(n)...)
		return n
	}
	if p.isIdentText("if") {
		return p.parseIfStmt()
	}
	if p.isIdentText("for") {
		return p.parseForStmt()
	}
	if p.isIdentText("switch") {
		return p.parseSwitchStmt()
	}
	if p.isIdentText("select") {
		return p.parseSelectStmt()
	}
	if p.isIdentText("defer") {
		return p.parseSimplePrefixStmt(NDefer, "defer")
	}
	if p.isIdentText("go") {
		return p.parseSimplePrefixStmt(NGo, "go")
	}
	if p.isIdentText("break") {
		return p.parseBranchStmt("break")
	}
	if p.isIdentText("continue") {
		return p.parseBranchStmt("continue")
	}
	if p.isIdentText("goto") {
		return p.parseBranchStmt("goto")
	}
	if p.isIdentText("fallthrough") {
		return p.parseBranchStmt("fallthrough")
	}
	if p.isIdentText("const") {
		return p.parseConst()
	}
	if p.isIdentText("type") {
		return p.parseTypeDecl()
	}
	// 标签语句 `L:`：标识符紧跟冒号（同行），且不是三目/其他。
	if !p.atEnd() && p.cur().Kind == syntaxapi.Ident && p.pos+1 < len(p.toks) && p.toks[p.pos+1].Text == ":" {
		return p.parseLabel()
	}
	if p.isIdentText("var") || p.isIdentText("sig") || p.isIdentText("let") {
		if p.stmtIsVarDecl() {
			return p.parseVar()
		}
	}
	// 空语句 `;` 单独成节点（空转不影响 lower）。
	if p.cur().Text == ";" {
		n := &Node{Kind: NEmptyStmt}
		p.eatText(n, ";", NPunct)
		return n
	}
	// 其他：当表达式语句
	return p.parseExprStmt()
}

// parseSwitchStmt 解析 switch 语句：
//
//	switch [init;] [tag] { case e1, e2: stmts; default: stmts }
//	switch x.(type) { case T: stmts; default: stmts }
//
// 头部（到 '{' 前）：三段式 `init; tag` 的 init 段建成 NAssign 子树（与 if/for
// 对齐，供 Resolver 的 collectShortVarDecl 读 AssignView 遮蔽变量，消除旧式散叶
// 扫描依赖）；tag 段与其余形态仍逐叶透传保序。body 按 case/default 切成 NCase 子节点。
func (p *parser) parseSwitchStmt() *Node {
	n := &Node{Kind: NSwitch}
	p.eatText(n, "switch", NKeyword)
	p.eatTrivia(n)

	// 先确定头部 token 区间 [hFrom, hTo)：到 body '{' 前，按 ()[] depth 跳过嵌套；
	// depth0 的 '{' 若是复合字面量体（switch x := T{}.K;）则连同配对 '}' 纳入头部。
	hFrom := p.pos
	depth := 0
	hTo := p.pos
	for !p.atEnd() {
		t := p.cur()
		if depth == 0 && t.Text == "{" && !isCompositeLitBraceInControlHeader(p.toks, hFrom, p.pos) {
			break
		}
		switch t.Text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		}
		// 探测 x.(type) 类型开关标记。
		if t.Text == "." && p.pos+1 < len(p.toks) && p.toks[p.pos+1].Text == "(" {
			for j := p.pos + 1; j < len(p.toks) && j < p.pos+4; j++ {
				if p.toks[j].Text == "type" {
					n.IsTypeSwitch = true
				}
			}
		}
		hTo = p.pos + 1
		p.pos++
	}

	// 顶层分号：三段式 `switch init; tag`。init 建成 NAssign，tag 仍散叶透传。
	// 无分号（tag-only / empty / type switch）：整段散叶透传（与旧行为逐字等价）。
	if semi := findTopLevelToken(p.toks, hFrom, hTo, ";"); semi >= 0 {
		init := &Node{Kind: NAssign, From: hFrom, To: semi}
		p.parseExprSeqInto(init, hFrom, semi)
		init.Parent = n
		n.Add(init)
		// 分号及其后 tag 段逐叶透传（保留 Print 无损与 collectStmtInit 回退口径）。
		for j := semi; j < hTo; j++ {
			t := p.toks[j]
			leaf := Leaf(classifyTok(t), t, j)
			if leaf.Kind == NIdent {
				leaf.Name = t.Text
			}
			n.Add(leaf)
		}
	} else {
		addLeavesInto(n, p.toks, hFrom, hTo)
	}
	if !p.atEnd() && p.cur().Text == "{" {
		n.Add(p.parseCaseBody())
	}
	return n
}

// parseSelectStmt 解析 select 语句 { case comm: stmts; default: stmts }。
func (p *parser) parseSelectStmt() *Node {
	n := &Node{Kind: NSelect}
	p.eatText(n, "select", NKeyword)
	p.eatTrivia(n)
	if !p.atEnd() && p.cur().Text == "{" {
		n.Add(p.parseCaseBody())
	}
	return n
}

// parseCaseBody 解析 `{ case ...: stmts; default: stmts }`，把每个 case/default
// 子句建成 NCase（default 标 IsDefault）。叶子（含 '{' '}' 与 trivia）全部保序。
func (p *parser) parseCaseBody() *Node {
	blk := &Node{Kind: NBlock}
	p.eatText(blk, "{", NPunct)
	depth := 1
	for !p.atEnd() && depth > 0 {
		t := p.cur()
		idx := p.pos
		if t.Text == "}" {
			p.eatText(blk, "}", NPunct)
			break
		}
		if isTrivia(t) {
			blk.Add(Leaf(NTrivia, t, idx))
			p.pos++
			continue
		}
		if depth == 1 && (t.Text == "case" || t.Text == "default") {
			blk.Add(p.parseCaseClause())
			continue
		}
		if t.Text == "{" {
			depth++
		} else if t.Text == "}" {
			depth--
		}
		blk.Add(p.parseStmt())
	}
	return blk
}

// parseCaseClause 解析单个 `case expr: stmts` / `default: stmts` 子句到下一个顶层
// case/default 或 '}' 为止。冒号前的表达式逐叶透传，冒号后按语句解析。
// parseCaseExprRange 把 case 冒号前的 token 区间 [from,to) 结构化：按顶层逗号
// 切成多段，每段用 parseExpr(0) 建子树；逗号与 trivia 保持散叶。若区间含 ':='，
// 整段散叶透传（保留 collectStmtInit 的散叶扫描口径）。叶子引用同批 token，Print 无损。
func (p *parser) parseCaseExprRange(n *Node, from, to int) {
	toks := p.toks
	// 保护：含 ':=' 时整段散叶（罕见 case init 形态）。
	for i := from; i < to; i++ {
		if toks[i].Text == ":=" {
			for j := from; j < to; j++ {
				n.Add(Leaf(classifyTok(toks[j]), toks[j], j))
			}
			return
		}
	}
	// 顶层逗号位置：原手写 depth 循环与 findAllTopLevelTokens 逐字等价，
	// 逐个切段并挂逗号散叶，末尾切最后一段（空段/尾逗号边界行为不变）。
	commas := findAllTopLevelTokens(toks, from, to, ",")
	seg := from
	for _, c := range commas {
		p.parseCaseExprSegment(n, seg, c)
		n.Add(Leaf(classifyTok(toks[c]), toks[c], c)) // 逗号散叶
		seg = c + 1
	}
	p.parseCaseExprSegment(n, seg, to)
}

// parseCaseExprSegment 把单个 case 表达式段 [from,to) 建成子树：前导 trivia 散叶，
// 首个非 trivia token 起 parseExpr(0)，尾部未覆盖部分补散叶。parseExpr 遇边界自然停止。
func (p *parser) parseCaseExprSegment(n *Node, from, to int) {
	p.addParsedExprRange(n, from, to)
}

func (p *parser) parseCaseClause() *Node {
	n := &Node{Kind: NCase}
	isDef := p.isIdentText("default")
	n.IsDefault = isDef
	p.eatText(n, p.cur().Text, NKeyword) // case / default
	p.eatTrivia(n)
	// 【AST P1-2】冒号前的 case 表达式（default 无）：按顶层逗号切成多段，
	// 每段用 parseExpr 建结构化子树（case a+b: → NBinary），逗号/trivia 散叶。
	// 保护：区间含 ':='（罕见 case init）时整段散叶透传，避免破坏 collectStmtInit。
	exprFrom := p.pos
	exprTo := exprFrom
	caseDepth := 0
	for exprTo < len(p.toks) {
		t := p.toks[exprTo]
		if t.Kind == syntaxapi.EOF {
			break
		}
		// 复合字面量 case 表达式（case T{}: / case map[K]V{k:v}:）的 '{' 与内部 ':'
		// 属于表达式，需用 depth 跳过，只在顶层冒号停（真正的 case 边界）。
		switch t.Text {
		case "(", "[", "{":
			caseDepth++
		case ")", "]", "}":
			caseDepth--
		case ":":
			if caseDepth == 0 {
				goto caseExprEnd
			}
		}
		exprTo++
	}
caseExprEnd:
	p.parseCaseExprRange(n, exprFrom, exprTo)
	p.pos = exprTo
	if !p.atEnd() && p.cur().Text == ":" {
		p.eatText(n, ":", NPunct)
	}
	p.eatTrivia(n)
	// 冒号后的语句，直到下一个顶层 case/default 或 '}'。
	for !p.atEnd() {
		t := p.cur()
		if t.Text == "}" || (t.Text == "case" || t.Text == "default") {
			break
		}
		if isTrivia(t) {
			n.Add(Leaf(NTrivia, t, p.pos))
			p.pos++
			continue
		}
		before := p.pos
		n.Add(p.parseStmt())
		if p.pos <= before {
			panic("parseCaseClause 无进度")
		}
	}
	return n
}

// parseSimplePrefixStmt 解析 `defer expr` / `go expr`：薄包装，关键字后表达式照常解析。
func (p *parser) parseSimplePrefixStmt(kind NodeKind, kw string) *Node {
	n := &Node{Kind: kind}
	p.eatText(n, kw, NKeyword)
	p.eatTrivia(n)
	if !p.atEnd() && p.cur().Text != "\n" && p.cur().Text != "}" && p.cur().Kind != syntaxapi.EOF {
		n.Add(p.parseExpr(0))
	}
	return n
}

// parseBranchStmt 解析 break/continue/goto/fallthrough，Name 存关键字，可选 label 子叶。
func (p *parser) parseBranchStmt(kw string) *Node {
	n := &Node{Kind: NBranch, Name: kw}
	p.eatText(n, kw, NKeyword)
	p.eatTrivia(n)
	if (kw == "goto" || kw == "break" || kw == "continue") && !p.atEnd() &&
		p.cur().Kind == syntaxapi.Ident && p.cur().Text != "\n" {
		id := Leaf(NIdent, p.cur(), p.pos)
		id.Name = p.cur().Text
		n.Add(id)
		p.pos++
	}
	return n
}

// parseLabel 解析标签语句 `L:`，名字存 Name。
func (p *parser) parseLabel() *Node {
	n := &Node{Kind: NLabel}
	id := Leaf(NIdent, p.cur(), p.pos)
	id.Name = p.cur().Text
	n.Name = p.cur().Text
	n.Add(id)
	p.pos++
	if !p.atEnd() && p.cur().Text == ":" {
		p.eatText(n, ":", NPunct)
	}
	return n
}

// parseConst 解析 `const name Type = expr`（薄包装，叶子保序）。
func (p *parser) parseConst() *Node {
	n := &Node{Kind: NConst}
	p.eatText(n, "const", NKeyword)
	p.eatTrivia(n)
	if !p.atEnd() && p.cur().Text == "(" {
		p.eatText(n, "(", NPunct)
		// 深度跟踪：分组内 `const ( A = f() )` 的 f() 的 ')'、复合字面量
		// `T{}` 的 '}' 都是嵌套边界，只有深度 0 的 ')' 才是分组结束。
		depth := 0
		for !p.atEnd() {
			t := p.cur()
			if depth == 0 && t.Text == ")" {
				break
			}
			if isTrivia(t) {
				n.Add(Leaf(NTrivia, t, p.pos))
				p.pos++
				continue
			}
			switch t.Text {
			case "(", "[", "{":
				depth++
			case ")", "]", "}":
				if depth > 0 {
					depth--
				}
			}
			// const 分组内的前导 pub 是导出修饰符，需建成 NKeyword 才能被
			// emit 层 leafEmitted 的 `NKeyword && "pub"` 规则剥离；若按
			// classifyTok 建成 NIdent 会原样输出，污染 Go 产物（历史 regression）。
			k := classifyTok(t)
			if k == NIdent && t.Text == "pub" {
				k = NKeyword
			}
			n.Add(Leaf(k, t, p.pos))
			p.pos++
		}
		if !p.atEnd() {
			p.eatText(n, ")", NPunct)
		}
		return n
	}
	// 单行 const：名字 + 可选类型 + '=' 表达式，逐叶保序（const 在切片里不做语义降级）。
	// 深度跟踪：值里的复合字面量 `T{}`/`map[K]V{}`/`[]T{}` 及其调用/索引括号必须
	// 完整纳入 NConst，只有深度 0 的 '}'（函数体闭合）或换行才是声明边界。
	// 此前遇任意 '}' 即停，`const n = len(B{}.arr)` 会在 B{ 后提前结束，
	// } 被 parseBlock 当函数体闭合，后续 for 的 ++ 散成游离叶 → 括号表达式误报。
	depth := 0
	for !p.atEnd() && p.cur().Kind != syntaxapi.EOF {
		t := p.cur()
		if depth == 0 && (t.Text == "\n" || t.Text == "}") {
			break
		}
		switch t.Text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			if depth > 0 {
				depth--
			}
		}
		k := classifyTok(t)
		leaf := Leaf(k, t, p.pos)
		if k == NIdent {
			leaf.Name = t.Text
			if n.Name == "" {
				n.Name = t.Text
			}
		}
		n.Add(leaf)
		p.pos++
	}
	return n
}

// stmtIsVarDecl 判断当前 `var`/`sig` 是否是声明形态：向后跳空格/注释（不跨换行），
// 下一个显著 token 是标识符即视为声明。
func (p *parser) stmtIsVarDecl() bool {
	for k := p.pos + 1; k < len(p.toks); k++ {
		t := p.toks[k]
		if t.Kind == syntaxapi.EOF || t.Text == "\n" || t.Text == ";" {
			return false
		}
		if t.Kind == syntaxapi.Space || t.Kind == syntaxapi.Comment {
			continue
		}
		return t.Kind == syntaxapi.Ident
	}
	return false
}

// parseIfStmt 解析 `if cond { ... } [else if cond { ... }]* [else { ... }]`。
// 条件用表达式解析成语义节点；then/else 块为 NBlock；`else if` 以嵌套 NIf 表示。
// 所有 trivia（含 `}` 与 else 之间的空白/换行）按源码顺序挂进节点，保证无损。
// hasTopSemiBeforeBrace 前瞻：从当前位置到 if body 的 '{' 之间是否存在顶层 ';'
// （不在 ()/[]/{} 内）。用于识别 `if init; cond` 三段式。
func (p *parser) hasTopSemiBeforeBrace() bool {
	depth := 0
	for k := p.pos; k < len(p.toks); k++ {
		t := p.toks[k]
		if t.Kind == syntaxapi.EOF {
			return false
		}
		switch t.Text {
		case "(", "[":
			depth++
		case ")", "]":
			if depth > 0 {
				depth--
			}
		case "{":
			if depth == 0 {
				return false // 到 body 了，未见顶层分号
			}
		case ";":
			if depth == 0 {
				return true
			}
		}
	}
	return false
}

// parseIfInit 解析 if 三段式的 init（短声明/赋值），停在顶层 ';' 前。
// 支持多左值 `s, e := g()`：以顶层 ';' 为界取整段 token，用 parseExprSeqInto
// 结构化（多表达式 + 赋值/逗号散叶），产出 NAssign（含 AssignView）或 NExprStmt。
// 旧实现只 parseExpr 单左值，遇到 ',' 即停，导致多变量 init 解析失败、
// pos 停在首个名字后，后续 cond 被当成表达式序列、`s {` 误判为复合字面量。
func (p *parser) parseIfInit() *Node {
	from := p.pos
	// 找顶层 ';'（或 body '{'）作为 init 段终点，括号深度避免误吃调用内 ;。
	to := from
	depth := 0
	for to < len(p.toks) {
		t := p.toks[to]
		if t.Kind == syntaxapi.EOF {
			break
		}
		switch t.Text {
		case "(", "[":
			depth++
		case ")", "]":
			if depth > 0 {
				depth--
			}
		case ";", "{":
			if depth == 0 {
				to = to // 停在分隔符前
				goto found
			}
		}
		to++
	}
found:
	segEnd := to
	n := &Node{Kind: NExprStmt}
	p.parseExprSeqInto(n, from, segEnd)
	// 段内含赋值运算符 → 提升为 NAssign（Resolver 的 AssignView 从散叶投影 LHS/RHS）。
	hasAssign := false
	for _, c := range n.Children {
		if c.Tok.Text == ":=" || (c.Kind == NPunct && c.Tok.Text == "=") {
			hasAssign = true
			break
		}
	}
	if hasAssign {
		n.Kind = NAssign
	}
	p.pos = segEnd
	return n
}

func (p *parser) parseIfStmt() *Node {
	n := &Node{Kind: NIf}
	// 整个 if header（含 init/cond）解析期间，标识符后的 '{' 一律是 then-block，
	// 不是具名复合字面量。放在函数级用 defer 复位，覆盖 init 探测失败/条件形态
	// 变化等所有路径（此前只在 cond 分支内置位，带 `if s, e := f(); cond {`
	// 时 cond 解析未在置位状态下进行，`e > s {` 的 s 被误判成 s{...}，
	// 进而吞掉 body、把后续 sig 写 `caretCol = s` 挤成读调用 `caretCol() = s`）。
	prevNoNamed := p.noNamedComposite
	p.noNamedComposite = true
	defer func() { p.noNamedComposite = prevNoNamed }()
	p.eatText(n, "if", NKeyword)
	p.eatTrivia(n)
	// Go 三段式 `if init; cond { ... }`：init 是短声明/赋值，必须纳入本 NIf，
	// 否则 `n := x` 会散落到外层块（树形态错、绑定也错）。先探测顶层 ';'。
	if p.hasTopSemiBeforeBrace() {
		// init 里允许合法复合字面量（if x := T{}; cond {}），临时放开标志。
		p.noNamedComposite = false
		if init := p.parseIfInit(); init != nil {
			n.Add(init)
		}
		p.noNamedComposite = true
		p.eatTrivia(n)
		if !p.atEnd() && p.cur().Text == ";" {
			p.eatText(n, ";", NPunct)
			p.eatTrivia(n)
		}
	}
	// 条件：优先尝试 is 守卫（x is T / (x is T) / !(x is T) / 复合 &&），
	// 命中则建成带语义的 NTypeGuard；否则回退普通表达式解析。
	if !p.atEnd() && p.cur().Text != "{" && p.cur().Text != "\n" {
		// 条件末尾的 '{' 是 then-block 起始，禁止把 `T {` 误判成具名复合字面量
		// 而吞掉整个 body（否则 body 内 JSX 会作为普通叶子原样残留）。
		if g := p.tryParseGuardCond(); g != nil {
			n.Add(g)
		} else {
			n.Add(p.parseExpr(0))
		}
	}
	p.eatTrivia(n)
	if !p.atEnd() && p.cur().Text == "{" {
		// 进入 then-body 后恢复复合字面量能力（body 内 `x := T{}` 合法）。
		p.noNamedComposite = false
		n.Add(p.parseBlock())
		p.noNamedComposite = true
	}

	// else 链：`}` 后的 trivia 可能是 then 块与 else 之间的间隔，也可能是语句
	// 结束后的换行——先观察，确认是 else 才纳入本 if 节点，否则回退给外层块。
	saved := p.pos
	var gap []*Node
	for !p.atEnd() && isTrivia(p.cur()) {
		gap = append(gap, Leaf(NTrivia, p.cur(), p.pos))
		p.pos++
	}
	if !p.isIdentText("else") {
		p.pos = saved
		return n
	}
	for _, g := range gap {
		n.Add(g)
	}
	ek := Leaf(NKeyword, p.cur(), p.pos) // else
	p.pos++
	n.Add(ek)

	// else 之后：else if（嵌套 NIf）或 else 块（NBlock）。
	var et []*Node
	for !p.atEnd() && isTrivia(p.cur()) {
		et = append(et, Leaf(NTrivia, p.cur(), p.pos))
		p.pos++
	}
	if p.isIdentText("if") {
		for _, t := range et {
			n.Add(t)
		}
		n.Add(p.parseIfStmt()) // 嵌套 NIf（含其 if 关键字）
		return n
	}
	if !p.atEnd() && p.cur().Text == "{" {
		for _, t := range et {
			n.Add(t)
		}
		// else body 与 then body 一样：进入时恢复具名复合字面量能力，
		// 否则 `else { return &T{...} }` 里的 &T{ 会被 noNamedComposite 守卫
		// 挡下，拆成孤立的 &T 与 {..} 块（类型名丢失、生成非法 Go）。
		p.noNamedComposite = false
		n.Add(p.parseBlock())
		p.noNamedComposite = true
		return n
	}
	// 保守：else 后无 if/块，把 trivia 作为叶透传（切片外形态）。
	for _, t := range et {
		n.Add(t)
	}
	return n
}

// parseForStmt 解析 `for <header> { ... }`。header 承载到 body '{' 前的全部 token
// （三类形态：空 / 条件 / 三段式 init;cond;post / range），以独立 NForHeader 节点
// 保留语义边界，内部 token 无损透传；body 为 NBlock。括号/方括号深度用于避免在
// 嵌套调用或索引里把 '{' 误判为 body 起点。
func (p *parser) parseForStmt() *Node {
	n := &Node{Kind: NFor}
	p.eatText(n, "for", NKeyword)
	p.eatTrivia(n)
	// 先确定 header token 区间 [hFrom, hTo)：到 body '{' 前，按 ()[] depth 跳过嵌套。
	hFrom := p.pos
	depth := 0
	hTo := p.pos
	for !p.atEnd() {
		t := p.cur()
		// 【P1-1】深度 0 的 '{' 可能是复合字面量体（range []int{..} / map[K]V{..}），
		// 而非循环体起始。此时连同配对 '}' 一起纳入 header，继续扫描直到真正的 body '{'。
		if depth == 0 && t.Text == "{" && !isCompositeLitBraceInControlHeader(p.toks, hFrom, p.pos) {
			break
		}
		switch t.Text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		}
		hTo = p.pos + 1
		p.pos++
	}
	// 【AST P1-3】结构化 header：init/cond/post 或 range，段内保序、语义子树旁挂。
	h := &Node{Kind: NForHeader}
	p.buildForHeader(h, hFrom, hTo)
	n.Add(h)
	if !p.atEnd() && p.cur().Text == "{" {
		n.Add(p.parseBlock())
	}
	return n
}

// buildForHeader 把 for 头部 token 区间 [from,to) 结构化到 h 的 Children。
// 三段式：Init(NAssign,段内散叶) ';' Cond(parseExpr 子树) ';' Post(NExprStmt,段内散叶)。
// range：Init(NAssign,段内散叶) + IsRange。条件式：Cond(parseExpr 子树)。无限式：空。
// 畸形分号数回退：整段散叶透传（Print 无损，消费方回退旧扫描口径）。
func (p *parser) buildForHeader(h *Node, from, to int) {
	toks := p.toks
	// 顶层分号位置与首个顶层 range：原手写 depth 循环与通用 helper 逐字等价
	// （range 只取首个，对应 findTopLevelToken 的返回首个语义）。
	semis := findAllTopLevelTokens(toks, from, to, ";")
	rangeIdx := findTopLevelToken(toks, from, to, "range")

	switch {
	case len(semis) == 0 && rangeIdx >= 0:
		// range 形式：Init 承载整段（i, v := range xs），结构化表达式 + range 散叶。
		init := &Node{Kind: NAssign, From: from, To: to}
		p.parseExprSeqInto(init, from, to)
		init.Parent = h
		h.Add(init)
		h.ForInit = init
		h.IsRange = true
	case len(semis) == 0:
		// 条件式或无限式：非空段用 parseExpr 建 Cond 子树，空段保持空。
		p.buildForCond(h, from, to)
	case len(semis) == 2:
		// 三段式：Init(NAssign,结构化) ';' Cond(子树) ';' Post(NExprStmt,结构化)。
		init := &Node{Kind: NAssign, From: from, To: semis[0]}
		p.parseExprSeqInto(init, from, semis[0])
		init.Parent = h
		h.Add(init)
		h.ForInit = init
		h.Add(Leaf(classifyTok(toks[semis[0]]), toks[semis[0]], semis[0])) // ';'
		p.buildForCond(h, semis[0]+1, semis[1])
		h.Add(Leaf(classifyTok(toks[semis[1]]), toks[semis[1]], semis[1])) // ';'
		post := &Node{Kind: NExprStmt, From: semis[1] + 1, To: to}
		p.parseExprSeqInto(post, semis[1]+1, to)
		post.Parent = h
		h.Add(post)
		h.ForPost = post
	default:
		// 畸形分号数：整段散叶回退。
		addLeavesInto(h, toks, from, to)
	}
}

// buildForCond 把条件段 [from,to) 结构化到 h：前导 trivia 散叶 + parseExpr 子树 +
// 尾部未覆盖部分散叶；Cond 字段指向子树。空段（仅 trivia）保持散叶、Cond=nil。
func (p *parser) buildForCond(h *Node, from, to int) {
	h.ForCond = p.addParsedExprRange(h, from, to)
}

// addParsedExprRange 把 [from,to) 内的单个表达式结构化后加进 n，返回子树指针
// （无有效子树返回 nil）。统一表达式区间安全检查（P2-2）：
//   - 前导 trivia 作散叶；
//   - parseExpr 建子树，但校验 expr.From==i && i<expr.To<=to；
//   - 越界/倒退/未推进（畸形输入或表达式边界识别异常）时回退为 [i,to) 散叶，
//     保证不越过段尾、不重复消费、不丢 token、Parent 正确；
//   - 子树覆盖范围之外的尾部 token 补散叶。
//
// parseCompositeValue / parseCaseExprSegment / buildForCond 统一复用本函数。
func (p *parser) addParsedExprRange(n *Node, from, to int) *Node {
	toks := p.toks
	i := from
	for i < to && isTrivia(toks[i]) {
		n.Add(Leaf(NTrivia, toks[i], i))
		i++
	}
	if i >= to {
		return nil
	}
	saved := p.pos
	p.pos = i
	expr := p.parseExpr(0)
	p.pos = saved
	if expr == nil || expr.From != i || expr.To <= i || expr.To > to {
		// 边界保护：越界/倒退/未推进 → 整段散叶回退。
		for j := i; j < to; j++ {
			n.Add(Leaf(classifyTok(toks[j]), toks[j], j))
		}
		return nil
	}
	expr.Parent = n
	n.Add(expr)
	tail := expr.To
	for j := tail; j < to && j < len(toks); j++ {
		n.Add(Leaf(classifyTok(toks[j]), toks[j], j))
	}
	return expr
}

// parseExprSeqInto 把 token 区间 [from,to) 内的表达式序列结构化进 n：
// 每个表达式用 parseExpr 建树（函数调用/二元/选择器等得到真实子树），赋值运算符、
// 逗号、trivia 作为散叶按原序保留，故 Print 逐叶拼接无损；projectAssign 能从
// significantChildren 正确投影出 LHS/RHS（散叶 comma 落在 LHS/RHS 内无妨）。
//
// 边界安全：parseExpr 在整个 token 流上解析，可能越过 to（畸形输入或字面量体）。
// 每次解析后校验 node.To ∈ (i, to]，越界或未推进则回退单个散叶，保证：
// 不越过段尾、不重复消费、不丢 token、Parent 正确。
func (p *parser) parseExprSeqInto(n *Node, from, to int) {
	toks := p.toks
	i := from
	for i < to {
		t := toks[i]
		if isTrivia(t) {
			n.Add(Leaf(NTrivia, t, i))
			i++
			continue
		}
		saved := p.pos
		p.pos = i
		node := p.parseExpr(0)
		p.pos = saved
		if node == nil || node.To <= i || node.To > to || node.From != i {
			// 越界/未推进/起点不符：回退为单叶，保无损与边界。
			n.Add(Leaf(classifyTok(t), t, i))
			i++
			continue
		}
		node.Parent = n
		n.Add(node)
		i = node.To
	}
}

// addLeavesInto 把 token 区间 [a,b) 作为散叶加进 n（Ident 保 NIdent，trivia 保 NTrivia）。
func addLeavesInto(n *Node, toks []syntaxapi.Token, a, b int) {
	for i := a; i < b; i++ {
		t := toks[i]
		k := classifyTok(t)
		if isTrivia(t) {
			k = NTrivia
		} else if t.Kind == syntaxapi.Ident {
			k = NIdent
		}
		n.Add(Leaf(k, t, i))
	}
}

// parseExprStmt 解析赋值或表达式语句，吃到换行或 } 为止。
//
// 多左值/多右值：`a, b := pair()` / `a, b = b, a`（swap）在 Go 里顶层逗号只出现
// 在赋值语句的左/右值列表中。此前只解析单个左值表达式，`b, err := f()` 会被拆成
// NExprStmt(b) + NAssign(err := f())——round-trip 无损，但 Resolver 的 AssignView
// 只看到最后一个左值：多左值复用 err 的合法链（`a, err := g(); b, err := h(a)`）
// 被误报 no-new-variables。这里按左/右值完整列表建树。
func (p *parser) parseExprStmt() *Node {
	// 左值列表：`x` 或 `a, b, ...`（顶层逗号仅在赋值语句合法）
	n := &Node{Kind: NExprStmt}
	n.Add(p.parseExpr(0))
	for {
		saved := p.pos
		var pending []*Node
		for !p.atEnd() && isTrivia(p.cur()) {
			pending = append(pending, Leaf(NTrivia, p.cur(), p.pos))
			p.pos++
		}
		if p.atEnd() || p.cur().Text != "," {
			p.pos = saved
			break
		}
		for _, tr := range pending {
			n.Add(tr)
		}
		n.Add(Leaf(classifyTok(p.cur()), p.cur(), p.pos)) // 逗号叶
		p.pos++
		p.eatTrivia(n)
		if p.atEnd() || p.cur().Text == "}" || p.cur().Text == "\n" {
			break
		}
		n.Add(p.parseExpr(0))
	}
	// 观察是否有赋值运算符
	saved := p.pos
	var pending []*Node
	for !p.atEnd() && isTrivia(p.cur()) {
		pi := p.pos
		pending = append(pending, Leaf(NTrivia, p.cur(), pi))
		p.pos++
	}
	if !p.atEnd() && isAssignOp(p.cur().Text) {
		n.Kind = NAssign
		for _, tr := range pending {
			n.Add(tr)
		}
		ai := p.pos
		n.Add(Leaf(NAssign, p.cur(), ai)) // 赋值运算符叶
		p.pos++
		p.eatTrivia(n)
		if !p.atEnd() && p.cur().Text != "}" && p.cur().Text != "\n" && p.cur().Kind != syntaxapi.EOF {
			// 右值也可能是列表：`a, b = b, a`（swap）。与左值列表同构。
			n.Add(p.parseExpr(0))
			for {
				savedR := p.pos
				var pendingR []*Node
				for !p.atEnd() && isTrivia(p.cur()) {
					pendingR = append(pendingR, Leaf(NTrivia, p.cur(), p.pos))
					p.pos++
				}
				if p.atEnd() || p.cur().Text != "," {
					p.pos = savedR
					break
				}
				for _, tr := range pendingR {
					n.Add(tr)
				}
				n.Add(Leaf(classifyTok(p.cur()), p.cur(), p.pos)) // 逗号叶
				p.pos++
				p.eatTrivia(n)
				if p.atEnd() || p.cur().Text == "}" || p.cur().Text == "\n" {
					break
				}
				n.Add(p.parseExpr(0))
			}
		}
		p.attachQuestion(n)
		return n
	}
	// 不是赋值：回退 trivia，作为表达式语句
	p.pos = saved
	n.Kind = NExprStmt
	p.attachQuestion(n)
	return n
}

// attachQuestion 观察语句尾部的错误传播后缀 `?`（f(args)?），只认编译器支持的
// 合法形态：`?` 前最近的有效 token 是调用闭括号 ')'，且 `?` 是语句最后有效 token。
// 命中后把中间 trivia 与 `?` 挂进节点、标记 HasQuestion/QMarkFrom（? 的原始下标，
// 用于生成与编译器一致的 __gx_err_N 变量名）；否则回退，保留 token 由调用方透传。
func (p *parser) attachQuestion(n *Node) {
	saved := p.pos
	var pending []*Node
	for !p.atEnd() && isTrivia(p.cur()) {
		pending = append(pending, Leaf(NTrivia, p.cur(), p.pos))
		p.pos++
	}
	if p.atEnd() || p.cur().Text != "?" || p.cur().Kind != syntaxapi.Operator {
		p.pos = saved
		return
	}
	qi := p.pos
	// `?` 前最近的有效 token 必须是 ')'。
	prev := -1
	for k := qi - 1; k >= 0; k-- {
		if !isTrivia(p.toks[k]) {
			prev = k
			break
		}
	}
	if prev < 0 || p.toks[prev].Text != ")" {
		p.pos = saved
		return
	}
	// `?` 之后到语句边界不得再有有效 token（否则是表达式内嵌 `?`，编译器会报错）。
	j := qi + 1
	for j < len(p.toks) && p.toks[j].Kind != syntaxapi.EOF {
		t := p.toks[j]
		if t.Kind == syntaxapi.Newline || t.Text == ";" || t.Text == "}" {
			break
		}
		if !isTrivia(t) {
			p.pos = saved
			return
		}
		j++
	}
	for _, tr := range pending {
		n.Add(tr)
	}
	q := Leaf(NQuestion, p.cur(), qi)
	n.Add(q)
	n.HasQuestion = true
	n.QMarkFrom = qi
	p.pos = qi + 1
}

func isAssignOp(s string) bool {
	info, ok := operatorTable[s]
	return ok && info.assign
}

// parseExpr 是 Pratt 解析，处理优先级（受控子集：|| && == != < > + - * / 与调用/选择器）。
