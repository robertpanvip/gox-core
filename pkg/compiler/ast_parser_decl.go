// ast_parser_decl.go —— 类型/变量/函数/结果列表声明解析。
// 从原 parser.go 按职能边界机械切分，函数体逐字不变。

package compiler

import (
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

func (p *parser) parseTypeDecl() *Node {
	n := &Node{Kind: NType}
	p.eatText(n, "type", NKeyword)
	p.eatTrivia(n)
	// 类型名
	if !p.atEnd() && p.cur().Kind == syntaxapi.Ident {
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
				if p.toks[i].Kind == syntaxapi.Ident {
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
	// struct 关键字（结构化打标 Kind，供 projectType 用，取代源码字符串匹配）。
	if !p.atEnd() && p.cur().Kind == syntaxapi.Ident && p.cur().Text == "struct" {
		n.TypeKind = "struct"
		p.eatText(n, "struct", NKeyword)
		p.eatTrivia(n)
		if !p.atEnd() && p.cur().Text == "{" {
			n.Add(p.parseStructBody())
		}
		return n
	}
	// interface 关键字：`type R interface { [pub] m(params) results ... }`。
	// 方法建成 NMethod 声明节点，使 lowerPub 用统一规则降级（pub 提升/大写私有 p_）。
	if !p.atEnd() && p.cur().Kind == syntaxapi.Ident && p.cur().Text == "interface" {
		n.TypeKind = "interface"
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
		n.TypeKind = "alias"
		p.eatText(n, "=", NPunct)
		p.eatTrivia(n)
	}
	// 其余为底层类型定义（type T Base / type interfaceConfig int），结构化标记
	// 为 other；此时 TypeKind 尚未被 struct/interface/alias 分支设置。
	if n.TypeKind == "" {
		n.TypeKind = "other"
	}
	if !p.atEnd() && p.isTypeStart(p.cur()) {
		n.Add(p.parseType())
	}
	return n
}

// parseStructBody 解析 struct 字段块 `{ ... }`。字段按【声明】为单位解析：
// 一条声明从首个显著 token 到换行 / ';' / '}' 为止，整体交给 parseField 一次消费。
// 这样 `A, B int`、`io.Reader`、`F func(int) string` 各建成【一个】NField，
// 不会把类型里的标识符误建成新字段（旧实现按 token 类别逐个起字段，树是错的）。
func (p *parser) parseStructBody() *Node {
	blk := &Node{Kind: NBlock}
	p.eatText(blk, "{", NPunct)
	for !p.atEnd() {
		t := p.cur()
		if t.Text == "}" {
			p.eatText(blk, "}", NPunct)
			break
		}
		if isTrivia(t) {
			blk.Add(Leaf(NTrivia, t, p.pos))
			p.pos++
			continue
		}
		if t.Text == ";" {
			blk.Add(Leaf(NPunct, t, p.pos))
			p.pos++
			continue
		}
		// 一条字段声明：parseField 消费到本条边界（换行/';'/'}'/块尾）。
		// 防御性进度保护：若 parseField 未推进（异常 token），单列透传避免死循环。
		before := p.pos
		blk.Add(p.parseField())
		if p.pos <= before {
			blk.Add(Leaf(classifyTok(p.cur()), p.cur(), p.pos))
			p.pos++
		}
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
		if t.Kind == syntaxapi.Ident {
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
	if !p.atEnd() && p.cur().Kind == syntaxapi.Ident {
		mi := p.pos
		id := Leaf(NIdent, p.toks[mi], mi)
		id.Name = p.toks[mi].Text
		m.Add(id)
		m.Name = p.toks[mi].Text
		p.pos++
	}
	// 余下签名 tokens（参数括号/结果类型/空白），到【浅层】换行、';' 或 '}' 为止，
	// 逐个叶子透传。分号是 interface 内相邻方法的分隔符：`Foo() int; Bar()` 必须拆成
	// 两个 NMethod；';' 本身由 parseInterfaceBody 作为 NPunct 透传，round-trip 无损。
	//
	// 【边界】用深度跟踪跨越嵌套的 ()/[]/{}：匿名 struct/interface 类型、map[K]V、
	// 函数类型等签名成分内部含 '}'/')'/'换行'，若见 '}' 就 break 会把这些 token
	// 拆到 NMethod 之外，导致 nodeByteRange 截断、MethodSignature 提取为空/半截。
	// 仅在 depth==0 的浅层边界停止，与 ForHeader/switch 复合字面量边界同口径。
	depth := 0
	for !p.atEnd() {
		t := p.cur()
		if depth == 0 && (t.Kind == syntaxapi.Newline || t.Text == "}" || t.Text == ";") {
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
		idx := p.pos
		m.Add(Leaf(classifyTok(t), t, idx))
		p.pos++
	}
	return m
}

// parseField 解析【一条完整字段声明】：
//
//	[pub] [sig] Name ("," Name)* [ Type ] [ = expr ] [ `tag` ]
//
// 嵌入字段形态（无独立名字）：`io.Reader` / `*Embedded` / `pkg.T`，标 IsEmbedded。
// 类型用 typeEndAt 定位到完整子树（func/chan/map/selector/泛型实例化均可），
// 避免旧实现把类型内部的标识符误建成新字段。所有 token 按原序挂进 Children，
// Print 字节无损。
func (p *parser) parseField() *Node {
	f := &Node{Kind: NField}
	fieldStart := p.pos

	// 声明边界：换行 / ';' / '}' / EOF（不消费边界本身，'}' 由 parseStructBody 收尾）。
	// 括号/花括号内的换行与 '}' 属于类型内部（匿名 struct{...}/interface{...}），
	// 用深度跟踪跳过，避免把嵌套结构的收尾误当本字段声明结束。
	end := fieldStart
	depth := 0
scanLoop:
	for end < len(p.toks) && p.toks[end].Kind != syntaxapi.EOF {
		t := p.toks[end]
		switch t.Text {
		case "(", "[", "{":
			depth++
		case ")", "]":
			if depth > 0 {
				depth--
			}
		case "}":
			if depth > 0 {
				depth--
			} else {
				break scanLoop // 浅层 '}'：本字段声明结束
			}
		}
		if depth == 0 && (t.Kind == syntaxapi.Newline || t.Text == ";") {
			break
		}
		end++
	}
	if end == fieldStart {
		return f
	}

	// 本条声明内的显著 token 下标（跳过 trivia）。
	var sig []int
	for i := fieldStart; i < end; i++ {
		if !isTrivia(p.toks[i]) {
			sig = append(sig, i)
		}
	}

	// 1) 前缀 pub / sig。
	// 注意：`pub`/`sig` 也是合法 Go 标识符。多名字字段 `pub, priv any` / `sig, x int`
	// 里第一个名字恰好叫 pub/sig，其后紧跟 ','，此时是字段名而非修饰符。
	// 只有 pub/sig 后面不是 ','（即后面接类型或单名字独占）才算前缀修饰符。
	k := 0
	for k < len(sig) && (p.toks[sig[k]].Text == "pub" || p.toks[sig[k]].Text == "sig") {
		nextIsComma := k+1 < len(sig) && p.toks[sig[k+1]].Text == ","
		if nextIsComma {
			break // 作为多名字字段的首名，不是修饰符
		}
		if p.toks[sig[k]].Text == "pub" {
			f.IsPub = true
		} else {
			f.IsSig = true
		}
		k++
	}

	// 2) 名字列表 Name ("," Name)*。名字判定：Ident 且【后跟 ',' 或类型起点】；
	//    若首名后紧跟 '.'（selector）或声明以 '*' 开头 → 嵌入字段，无独立名字。
	nameIdx := map[int]bool{} // 显著序号中属于名字的下标
	namesEnd := k
	if k < len(sig) && p.toks[sig[k]].Text != "*" {
		j := k
		for j < len(sig) && p.toks[sig[j]].Kind == syntaxapi.Ident {
			if j+1 < len(sig) && p.toks[sig[j+1]].Text == "." {
				break // selector → 嵌入字段
			}
			nameIdx[j] = true
			j++
			if j < len(sig) && p.toks[sig[j]].Text == "," {
				j++ // 逗号后继续收下一个名字
				continue
			}
			break
		}
		namesEnd = j
	}

	// 3) 类型起点：名字列表之后的第一个显著 token（嵌入时从 sig[k] 起）。
	typeStartTok := -1
	if len(nameIdx) > 0 {
		if namesEnd < len(sig) {
			typeStartTok = sig[namesEnd]
		}
	} else if k < len(sig) {
		typeStartTok = sig[k]
	}
	// 类型终点由 typeEndAt 给出；类型起点前若有 trivia，起点前移由 typeEndAt 内部跳过。
	typeEndTok := typeStartTok
	if typeStartTok >= 0 {
		typeEndTok = p.typeEndAt(typeStartTok)
		if typeEndTok > end {
			typeEndTok = end // 不越过本条声明边界
		}
	}

	// 4) 按 token 原序一次成序构造 Children。
	f.From, f.To = fieldStart, end
	i := fieldStart
	// 段 A：类型起点之前的 token（前缀/名字/逗号/trivia 全逐叶输出）。
	for i < end && (typeStartTok < 0 || i < typeStartTok) {
		t := p.toks[i]
		switch {
		case isTrivia(t):
			f.Add(Leaf(NTrivia, t, i))
		case t.Kind == syntaxapi.Ident && (t.Text == "pub" || t.Text == "sig") && i < typeStartTok && len(nameIdx) == 0 && i != fieldStart:
			f.Add(Leaf(NKeyword, t, i))
		case t.Kind == syntaxapi.Ident:
			id := Leaf(NIdent, t, i)
			f.Add(id)
		default:
			f.Add(Leaf(classifyTok(t), t, i))
		}
		i++
	}
	// 段 B：类型子树。p.pos 定位到类型起点，parseType 解析完整类型。
	if typeStartTok >= 0 && typeEndTok > typeStartTok {
		// 类型起点前可能有 trivia（已在段 A 输出完到 typeStartTok-1），直接从 typeStartTok 解析。
		p.pos = typeStartTok
		tn := p.parseType()
		if tn != nil {
			f.Add(tn)
			f.MemberType = tn
		}
		i = p.pos
		if i > typeEndTok { // parseType 若越界，信任其边界
			typeEndTok = i
		}
	}
	// 段 C：剩余 token（= expr 默认值 / tag / trivia）。
	// 字段默认值 `name Type = expr`：把 `=` 后的表达式建成完整子树并旁挂到
	// MemberDefault，使字段默认值收集可直接取文本/整棵 drop，无需逐叶扫描拼回
	// （原散叶实现与函数参数默认值同属建树欠债）。与 parseVar/parseParenGroup
	// 的 `= expr` 处理对齐：parseExpr 遇 tag 字面量/换行/';' 等非运算符自然停，
	// trivia 与 tag 仍由本循环逐叶透传，Print(Parse(src)) 恒等成立。
	for i < end {
		t := p.toks[i]
		if t.Text == "=" && f.MemberDefault == nil {
			f.Add(Leaf(classifyTok(t), t, i)) // '=' 叶子保留，供 emit 期定位
			i++
			// '=' 与表达式之间的行内 trivia 逐叶挂接（不跨行）。
			for i < end && isTrivia(p.toks[i]) && p.toks[i].Kind != syntaxapi.Newline {
				f.Add(Leaf(NTrivia, p.toks[i], i))
				i++
			}
			if i < end && !isTrivia(p.toks[i]) {
				p.pos = i
				def := p.parseExpr(0)
				if def != nil {
					f.Add(def)
					f.MemberDefault = def
					i = p.pos
				}
			}
			continue
		}
		switch {
		case isTrivia(t):
			f.Add(Leaf(NTrivia, t, i))
		case t.Kind == syntaxapi.String || t.Kind == syntaxapi.Template || t.Kind == syntaxapi.Rune:
			tl := Leaf(NLit, t, i)
			f.Add(tl)
			if f.MemberTag == nil {
				f.MemberTag = tl // 首个字面量视为结构标签
			}
		default:
			f.Add(Leaf(classifyTok(t), t, i))
		}
		i++
	}
	p.pos = end

	// 5) 名字叶旁挂（按显著序号升序遍历，保证 Names 顺序与源码一致）。
	for ji := 0; ji < len(sig); ji++ {
		if !nameIdx[ji] {
			continue
		}
		ti := sig[ji]
		for _, c := range f.Children {
			if c.Kind == NIdent && c.From == ti {
				f.MemberNames = append(f.MemberNames, c)
				break
			}
		}
	}
	if len(f.MemberNames) > 0 {
		f.Name = f.MemberNames[0].Name
	} else {
		f.IsEmbedded = true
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
	if !p.atEnd() && p.cur().Kind == syntaxapi.Ident {
		idx := p.pos
		id := Leaf(NIdent, p.cur(), idx)
		id.Name = p.cur().Text
		n.Add(id)
		n.Name = p.cur().Text
		p.pos++
	}
	// 名字后遇到换行即 ASI 分号：本声明结束，不把下一行 token 续接成类型/初值。
	p.eatTriviaInline(n)
	// 多名字：逗号后的标识符同样作为声明名叶，VarView.Names 按位投影，
	// 供推断阶段把多返回值 `pair()` 的 [int,string] 分给 x、y。
	for !p.atEnd() && p.cur().Text == "," {
		n.Add(Leaf(NPunct, p.cur(), p.pos))
		p.pos++
		p.eatTrivia(n)
		if !p.atEnd() && p.cur().Kind == syntaxapi.Ident {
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
		if !p.atEnd() && !isTrivia(p.cur()) && p.cur().Kind != syntaxapi.EOF {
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
		if t.Kind == syntaxapi.Ident {
			decl := &Node{Kind: NVar}
			// var 分组内的前导 pub 是导出修饰符，建成 NKeyword 让 emit 层
			// leafEmitted 的 `NKeyword && "pub"` 规则剥离；否则它会被当成
			// 变量名，把真正的名字挤成类型，最终 pub 残留污染 Go 产物。
			if t.Text == "pub" {
				decl.IsPub = true
				decl.Add(Leaf(NKeyword, t, p.pos))
				decl.From, decl.To = p.pos, p.pos+1
				p.pos++
				p.eatTrivia(decl)
				if p.atEnd() || p.cur().Kind != syntaxapi.Ident {
					group.Add(decl)
					decl.Parent = group
					continue
				}
				t = p.cur()
			}
			id := Leaf(NIdent, t, p.pos)
			id.Name = t.Text
			decl.Name = t.Text
			decl.Add(id)
			decl.To = p.pos + 1
			p.pos++
			p.eatTrivia(decl)
			if !p.atEnd() && p.isTypeStart(p.cur()) {
				decl.Add(p.parseType())
				p.eatTrivia(decl)
			}
			// `= expr`（分组内少见）：原样消费到换行或 ')'
			if !p.atEnd() && p.cur().Text == "=" {
				for !p.atEnd() && p.cur().Text != ")" && p.cur().Kind != syntaxapi.Newline {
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
func classifyTok(t syntaxapi.Token) NodeKind {
	if isTrivia(t) {
		return NTrivia
	}
	switch t.Kind {
	case syntaxapi.Ident:
		return NIdent
	case syntaxapi.String, syntaxapi.Number, syntaxapi.Rune, syntaxapi.Template:
		return NLit
	}
	return NPunct
}

// isTypeStart 判断当前 token 是否可能是类型起始（受控子集认标识符/切片/指针）。
func (p *parser) isTypeStart(t syntaxapi.Token) bool {
	// '<-' 是 receive-only channel 类型起始（func f() <-chan T）。
	// 此前只认 Ident/[/*，导致 `func (g *G) M(...) <-chan Result {` 的返回类型
	// 未被解析、函数体 '{' 及之后全部散成顶层叶子（singleflight DoChan）。
	return (t.Kind == syntaxapi.Ident || t.Text == "[" || t.Text == "*" || t.Text == "<-") && !isStmtBoundary(t)
}

func isStmtBoundary(t syntaxapi.Token) bool {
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
	if !p.atEnd() && p.cur().Kind == syntaxapi.Ident {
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
	hadNewlineAfterParams := false
	if !p.atEnd() && p.cur().Text == "(" {
		n.Add(p.parseParenGroup())
		paramEnd := p.pos
		p.eatTrivia(n)
		// Go 自动分号插入：')' 结尾的换行是语句边界，下一行开启新声明。
		// 无体函数声明（`func signalWaitUntilIdle()`，由汇编实现）后若跨行，
		// 下一行的 `func process(...)` 关键字（Ident kind）不得被误判为返回类型，
		// 否则 process 的整个签名被吞进前一函数的 resultlist、散成非法叶子。
		for i := paramEnd; i < p.pos; i++ {
			if p.toks[i].Kind == syntaxapi.Newline {
				hadNewlineAfterParams = true
				break
			}
		}
	}
	// 返回类型：单个类型 / 联合类型 / 括号元组 (T, error)。
	// 单类型也包进 NResultList（无括号，printer 无输出），使签名收集统一。
	// 参数 ')' 后跨行时按分号边界处理，不吃下一行 token 作返回类型。
	hasResult := false
	if !hadNewlineAfterParams && !p.atEnd() && p.cur().Text == "(" {
		n.Add(p.parseResultList())
		p.eatTrivia(n)
		hasResult = true
	} else if !hadNewlineAfterParams && !p.atEnd() && p.isTypeStart(p.cur()) {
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
		if t.Kind == syntaxapi.Ident {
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
