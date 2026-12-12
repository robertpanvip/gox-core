// parser_decl.go —— 类型/变量/函数/结果列表声明解析。
// 从原 parser.go 按职能边界机械切分，函数体逐字不变。

package frontast

import (
	"github.com/robertpanvip/gox-core/pkg/compiler"
)

func (p *parser) parseTypeDecl() *Node {
	n := &Node{Kind: NType}
	p.eatText(n, "type", NKeyword)
	p.eatTrivia(n)
	// 类型名
	if !p.atEnd() && p.cur().Kind == compiler.Ident {
		idx := p.pos
		id := Leaf(NIdent, p.cur(), idx)
		id.Name = p.cur().Text
		n.Add(id)
		n.Name = p.cur().Text
		p.pos++
	}
	p.eatTrivia(n)
	// 泛型参数列表 [T any, U comparable]：原样纳入节点（保留无损）。
	if !p.atEnd() && p.cur().Text == "[" {
		close := p.matchDelimAt(p.pos, "[", "]")
		if close > p.pos {
			for i := p.pos; i <= close; i++ {
				leaf := Leaf(NPunct, p.toks[i], i)
				if p.toks[i].Kind == compiler.Ident {
					leaf.Kind = NIdent
					leaf.Name = p.toks[i].Text
				}
				if isTrivia(p.toks[i]) {
					leaf.Kind = NTrivia
				}
				leaf.Parent = n
				n.Add(leaf)
			}
			p.pos = close + 1
			p.eatTrivia(n)
		}
	}
	// struct 关键字
	if !p.atEnd() && p.cur().Kind == compiler.Ident && p.cur().Text == "struct" {
		p.eatText(n, "struct", NKeyword)
		p.eatTrivia(n)
		if !p.atEnd() && p.cur().Text == "{" {
			n.Add(p.parseStructBody())
		}
		return n
	}
	// interface 关键字：`type R interface { [pub] m(params) results ... }`。
	// 方法建成 NMethod 声明节点，使 lowerPub 用统一规则降级（pub 提升/大写私有 p_）。
	if !p.atEnd() && p.cur().Kind == compiler.Ident && p.cur().Text == "interface" {
		p.eatText(n, "interface", NKeyword)
		p.eatTrivia(n)
		if !p.atEnd() && p.cur().Text == "{" {
			n.Add(p.parseInterfaceBody())
		}
		return n
	}
	// 类型别名 `type T = A|B|C` 或底层类型 `type T A|B|C`：
	// '=' 原样纳入，之后按类型解析（含联合），联合建成 NUnion 节点供旁路生成读取。
	if !p.atEnd() && p.cur().Text == "=" {
		p.eatText(n, "=", NPunct)
		p.eatTrivia(n)
	}
	if !p.atEnd() && p.isTypeStart(p.cur()) {
		n.Add(p.parseType())
	}
	return n
}

// parseStructBody 解析 struct 字段块 `{ ... }`，字段名带 Name，pub 前缀记 IsPub。
func (p *parser) parseStructBody() *Node {
	blk := &Node{Kind: NBlock}
	p.eatText(blk, "{", NPunct)
	prevSig := "" // 上一个显著（非 trivia）token 文本，用于识别 `= expr` 默认值里的标识符
	for !p.atEnd() {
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
		if t.Kind == compiler.Ident {
			if prevSig == "=" {
				// `= expr` 默认值里的标识符（true/false/nil/常量）是表达式叶子，
				// 不是新字段；建成 NIdent 叶子让 collectFieldDefaults 能读到文本。
				id := Leaf(NIdent, t, idx)
				id.Name = t.Text
				blk.Add(id)
				p.pos++
			} else {
				blk.Add(p.parseField())
			}
			prevSig = t.Text
			continue
		}
		// 其他标点保守透传
		blk.Add(Leaf(NPunct, t, idx))
		prevSig = t.Text
		p.pos++
	}
	return blk
}

// parseInterfaceBody 解析 interface 方法块 `{ ... }`。方法建成 NMethod 声明节点。
func (p *parser) parseInterfaceBody() *Node {
	blk := &Node{Kind: NBlock}
	p.eatText(blk, "{", NPunct)
	for !p.atEnd() {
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
		if t.Kind == compiler.Ident {
			blk.Add(p.parseInterfaceMethod())
			continue
		}
		// 其他标点（';' 等）保守透传
		blk.Add(Leaf(NPunct, t, idx))
		p.pos++
	}
	return blk
}

// parseInterfaceMethod 解析单个 interface 方法 `[pub] Name(...) results...`，
// 到换行或 '}' 为止（保持 trivia 无损）。pub 关键字记 IsPub，名字带 Name。
func (p *parser) parseInterfaceMethod() *Node {
	m := &Node{Kind: NMethod}
	if p.isIdentText("pub") {
		pi := p.pos
		m.Add(Leaf(NKeyword, p.toks[pi], pi))
		m.IsPub = true
		p.pos++
		p.eatTrivia(m)
	}
	// 方法名
	if !p.atEnd() && p.cur().Kind == compiler.Ident {
		mi := p.pos
		id := Leaf(NIdent, p.toks[mi], mi)
		id.Name = p.toks[mi].Text
		m.Add(id)
		m.Name = p.toks[mi].Text
		p.pos++
	}
	// 余下签名 tokens（参数括号/结果类型/空白），到换行、';' 或 '}' 为止，逐个叶子透传。
	// 分号是 interface 内相邻方法的分隔符：`Foo() int; Bar()` 必须拆成两个 NMethod，
	// ';' 本身由 parseInterfaceBody 作为 NPunct 透传，保证 round-trip 无损。
	for !p.atEnd() {
		t := p.cur()
		if t.Kind == compiler.Newline || t.Text == "}" || t.Text == ";" {
			break
		}
		idx := p.pos
		m.Add(Leaf(classifyTok(t), t, idx))
		p.pos++
	}
	return m
}

// parseField 解析单个字段 `[pub] Name Type`。
func (p *parser) parseField() *Node {
	f := &Node{Kind: NField}
	if p.isIdentText("pub") {
		pubIdx := p.pos
		f.Add(Leaf(NKeyword, p.cur(), pubIdx))
		f.IsPub = true
		p.pos++
		p.eatTrivia(f)
	}
	// sig 字段前缀：`sig count int` → IsSig 标记 + 字段名 count + 类型 int。
	if p.isIdentText("sig") {
		sigIdx := p.pos
		f.Add(Leaf(NKeyword, p.cur(), sigIdx))
		f.IsSig = true
		p.pos++
		p.eatTrivia(f)
	}
	if !p.atEnd() && p.cur().Kind == compiler.Ident {
		idx := p.pos
		id := Leaf(NIdent, p.cur(), idx)
		id.Name = p.cur().Text
		f.Add(id)
		f.Name = p.cur().Text
		p.pos++
	}
	p.eatTrivia(f)
	// 字段类型：标识符/联合 A|B/指针 *T/切片 []T/数组 [N]T/map/chan/func 等。
	// 用 isTypeStart（认 Ident、*、[），排除 pub/sig（下一个字段的前缀）与边界符。
	if !p.atEnd() && p.isTypeStart(p.cur()) && p.cur().Text != "pub" && p.cur().Text != "sig" {
		f.Add(p.parseType())
	}
	return f
}

// parseVar 解析 `var/sig name Type = expr`。sig 标记 IsSig。
func (p *parser) parseVar() *Node {
	n := &Node{Kind: NVar}
	kw := p.cur().Text
	idx := p.pos
	leaf := Leaf(NKeyword, p.cur(), idx)
	n.Add(leaf)
	p.pos++
	n.IsSig = kw == "sig"
	n.IsLet = kw == "let"
	p.eatTrivia(n)
	// var 分组声明 `var ( name Type; ... )`：逐条解析为子声明，类型走 parseType
	// （使联合建成 NUnion 节点）。整块由本 NVar 消费到 ')'。
	if !p.atEnd() && p.cur().Text == "(" {
		p.eatText(n, "(", NPunct)
		p.parseVarGroupBody(n)
		return n
	}
	// 名称（支持多名字 `var x, y = pair()`：名字后方逗号与空白按原序挂进节点）
	if !p.atEnd() && p.cur().Kind == compiler.Ident {
		idx := p.pos
		id := Leaf(NIdent, p.cur(), idx)
		id.Name = p.cur().Text
		n.Add(id)
		n.Name = p.cur().Text
		p.pos++
	}
	p.eatTrivia(n)
	// 多名字：逗号后的标识符同样作为声明名叶，VarView.Names 按位投影，
	// 供推断阶段把多返回值 `pair()` 的 [int,string] 分给 x、y。
	for !p.atEnd() && p.cur().Text == "," {
		n.Add(Leaf(NPunct, p.cur(), p.pos))
		p.pos++
		p.eatTrivia(n)
		if !p.atEnd() && p.cur().Kind == compiler.Ident {
			id := Leaf(NIdent, p.cur(), p.pos)
			id.Name = p.cur().Text
			n.Add(id)
			p.pos++
		}
		p.eatTrivia(n)
	}
	// 可选类型（标识符或联合类型），直到 '=' 或换行
	if !p.atEnd() && p.isTypeStart(p.cur()) {
		n.Add(p.parseType())
		p.eatTrivia(n)
	}
	// 可选 = expr。单右值即可承载多返回值调用 `var x, y = pair()`：
	// 名字按位投影，类型在推断阶段从 pair() 的 [int,string] 分配。
	// 这里不循环吞逗号后的表达式——那会把换行后的下一条声明误吞进本 var。
	if !p.atEnd() && p.cur().Text == "=" {
		p.eatText(n, "=", NPunct)
		p.eatTrivia(n)
		if !p.atEnd() && !isTrivia(p.cur()) && p.cur().Kind != compiler.EOF {
			n.Add(p.parseExpr(0))
		}
	}
	return n
}

// parseVarGroupBody 解析 `var (` 分组内的声明，直到匹配的 ')'。
// 每条 `name Type` 序列化为一个子 NVar（名字 NIdent + parseType 结果），
// trivia（换行/缩进）原样挂到分组节点，保证无损 round-trip。
func (p *parser) parseVarGroupBody(group *Node) {
	for !p.atEnd() {
		t := p.cur()
		if t.Text == ")" {
			p.eatText(group, ")", NPunct)
			return
		}
		if isTrivia(t) {
			p.eatTrivia(group)
			continue
		}
		if t.Kind == compiler.Ident {
			decl := &Node{Kind: NVar}
			id := Leaf(NIdent, t, p.pos)
			id.Name = t.Text
			decl.Name = t.Text
			decl.Add(id)
			decl.From, decl.To = p.pos, p.pos+1
			p.pos++
			p.eatTrivia(decl)
			if !p.atEnd() && p.isTypeStart(p.cur()) {
				decl.Add(p.parseType())
				p.eatTrivia(decl)
			}
			// `= expr`（分组内少见）：原样消费到换行或 ')'
			if !p.atEnd() && p.cur().Text == "=" {
				for !p.atEnd() && p.cur().Text != ")" && p.cur().Kind != compiler.Newline {
					decl.Add(Leaf(classifyTok(p.cur()), p.cur(), p.pos))
					p.pos++
				}
			}
			decl.Parent = group
			group.Add(decl)
			continue
		}
		group.Add(Leaf(NPunct, t, p.pos))
		p.pos++
	}
}

// classifyTok 根据 token 类别返回叶节点 Kind。
func classifyTok(t compiler.Token) NodeKind {
	if isTrivia(t) {
		return NTrivia
	}
	switch t.Kind {
	case compiler.Ident:
		return NIdent
	case compiler.String, compiler.Number, compiler.Rune, compiler.Template:
		return NLit
	}
	return NPunct
}

// isTypeStart 判断当前 token 是否可能是类型起始（受控子集认标识符/切片/指针）。
func (p *parser) isTypeStart(t compiler.Token) bool {
	return (t.Kind == compiler.Ident || t.Text == "[" || t.Text == "*") && !isStmtBoundary(t)
}

func isStmtBoundary(t compiler.Token) bool {
	return t.Text == "=" || t.Text == "\n" || t.Text == ";" || t.Text == "{" || t.Text == "}"
}

// parseFunc 解析 `func Name(params) results? { body }` 或方法
// `func (recv Type) Name(params) results? { body }`。
// 记录 pub（若前一个非 trivia token 是 pub——由 parseFile 的 pub 处理）。
func (p *parser) parseFunc() *Node {
	n := &Node{Kind: NFunc}
	p.eatText(n, "func", NKeyword)
	p.eatTrivia(n)
	// 方法 receiver：`func` 后紧跟 '(' 且括号内是 `recv Type` 形态。
	// 普通函数 `func(` 后不会有函数名，这里通过 peek 判别 receiver。
	if !p.atEnd() && p.cur().Text == "(" && p.peekReceiverParen() {
		recv := p.parseParenGroup() // receiver paren，作为 NFunc 子节点保留原文
		recv.IsRecv = true
		n.Add(recv)
		p.eatTrivia(n)
	}
	// 函数名（方法在 receiver 之后）
	if !p.atEnd() && p.cur().Kind == compiler.Ident {
		idx := p.pos
		id := Leaf(NIdent, p.cur(), idx)
		id.Name = p.cur().Text
		n.Add(id)
		n.Name = p.cur().Text
		p.pos++
	}
	p.eatTrivia(n)
	// 泛型参数列表 [T any, U comparable]：无损纳入节点，位于函数名与参数括号之间。
	if !p.atEnd() && p.cur().Text == "[" {
		close := p.matchDelimAt(p.pos, "[", "]")
		if close > p.pos {
			g := &Node{Kind: NTypeParams}
			for i := p.pos; i <= close; i++ {
				leaf := Leaf(classifyTok(p.toks[i]), p.toks[i], i)
				if leaf.Kind == NIdent {
					leaf.Name = p.toks[i].Text
				}
				leaf.Parent = g
				g.Add(leaf)
			}
			g.From, g.To = p.pos, close+1
			g.Parent = n
			n.Add(g)
			p.pos = close + 1
			p.eatTrivia(n)
		}
	}
	// 参数列表
	if !p.atEnd() && p.cur().Text == "(" {
		n.Add(p.parseParenGroup())
		p.eatTrivia(n)
	}
	// 返回类型：单个类型 / 联合类型 / 括号元组 (T, error)。
	// 单类型也包进 NResultList（无括号，printer 无输出），使签名收集统一。
	hasResult := false
	if !p.atEnd() && p.cur().Text == "(" {
		n.Add(p.parseResultList())
		p.eatTrivia(n)
		hasResult = true
	} else if !p.atEnd() && p.isTypeStart(p.cur()) {
		rl := &Node{Kind: NResultList}
		rl.Add(p.parseType())
		n.Add(rl)
		p.eatTrivia(n)
		hasResult = true
	}
	// 函数体
	if !p.atEnd() && p.cur().Text == "{" {
		if !hasResult {
			n.FuncNeedsReturnInfer = true
		}
		n.Add(p.parseBlock())
	}
	return n
}

// parseResultList 解析括号返回列表 `(T, error)` / `(int, string, error)`。
// 每个类型片段作为子节点（标识符/联合类型），逗号与 trivia 无损挂接。
func (p *parser) parseResultList() *Node {
	n := &Node{Kind: NResultList}
	p.eatText(n, "(", NPunct)
	for !p.atEnd() && p.cur().Text != ")" {
		t := p.cur()
		idx := p.pos
		if isTrivia(t) {
			n.Add(Leaf(NTrivia, t, idx))
			p.pos++
			continue
		}
		if t.Text == "," {
			n.Add(Leaf(NPunct, t, idx))
			p.pos++
			continue
		}
		if t.Kind == compiler.Ident {
			n.Add(p.parseType()) // 单个类型（含联合）
			continue
		}
		// 其他 token（指针/切片/crate 路径等）保守透传
		n.Add(Leaf(NPunct, t, idx))
		p.pos++
	}
	p.eatText(n, ")", NPunct)
	return n
}

// parseCallArgsParen 解析调用实参括号 `( arg, arg, ... )`。
// 与 parseParenGroup（按 token 逐叶、用于函数签名/类型列表/分组表达式）不同，
// 调用实参必须是真正的表达式节点——否则实参里的嵌套调用 `println(greet())`、
// 嵌套 lambda `apply(x => x*2)`、复合表达式 `f(a+b)` 会被拆成散叶，导致
// lowerDefaults（补全默认值调用）、lowerLambda（desugar 嵌套箭头）、
// rewriteSigFieldRefs（selector 读）等依赖 NCall/NSelector 的 pass 全部失效。
// parseExpr 在 ',' 与 ')' 处自然停止（binaryPrec 不含它们，且后缀循环遇 ')' 停），
// 因此可逐个实参解析；所有 token 由表达式节点叶子持有，round-trip 无损。
