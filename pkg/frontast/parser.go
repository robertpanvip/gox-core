package frontast

import (
	"strings"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// parser 把 compiler.Lexer 产出的 token 流解析成语法树。
// 关键：所有 token（含 Space/Newline/Comment trivia）都会作为叶节点挂进树，
// 保证 printer 能无损还原源码格式——这是字节对拍的基础。
type parser struct {
	toks []compiler.Token
	pos  int
}

// Parse 从 GX 源码构建语法树。复用 compiler 的 Lexer，保证词法层一致。
// 建树后立刻做一次强类型视图投影 + 名字解析（AST 只读，二者一次投影永不失效）。
func Parse(src string) *Node {
	toks := compiler.New(src).AllTokens()
	p := &parser{toks: toks}
	root := p.parseFile()
	// 注入文件视图（保存原始源码，供位置/类型查询切片），再投影整棵树。
	root.View = &FileView{Source: src}
	annotate(root)
	// 语义地基：按词法作用域解析每个标识符的绑定（遮蔽/sig/类型的事实来源）。
	Resolve(root)
	return root
}

// parseFile 解析 package、import 和顶层声明。
func (p *parser) parseFile() *Node {
	f := &Node{Kind: NFile}
	// EOF 不挂进树（printer 不输出），但保留其位置信息用于区间闭合。
	for p.pos < len(p.toks) && p.toks[p.pos].Kind == compiler.EOF {
		p.pos++
	}
	for p.pos < len(p.toks) {
		before := p.pos
		n := p.parseTopLevel()
		if n == nil {
			break
		}
		f.Add(n)
		if p.pos <= before { // 保护：防止死循环（调试期）
			panic("parseFile 无进度 at " + p.toks[before].Text)
		}
	}
	return f
}

// parseTopLevel 解析顶层的一个 trivia/import/var/func/未知 token。
func (p *parser) parseTopLevel() *Node {
	t := p.toks[p.pos]
	idx := p.pos

	// 所有 trivia 单列成叶节点，保证无损。
	if isTrivia(t) {
		p.pos++
		return Leaf(NTrivia, t, idx)
	}

	switch {
	case t.Kind == compiler.Ident && t.Text == "package":
		return p.parsePackage()
	case t.Kind == compiler.Ident && t.Text == "import":
		return p.parseImport()
	case t.Kind == compiler.Ident && t.Text == "pub":
		// pub 前缀：记录 pub 与其后 trivia，解析紧随的声明并标记 IsPub。
		pubTok := p.cur()
		p.pos++
		prefix := Leaf(NKeyword, pubTok, idx)
		var trivia []*Node
		for !p.atEnd() && isTrivia(p.cur()) {
			ti := p.pos
			trivia = append(trivia, Leaf(NTrivia, p.cur(), ti))
			p.pos++
		}
		var decl *Node
		if !p.atEnd() && p.cur().Kind == compiler.Ident {
			switch p.cur().Text {
			case "func":
				decl = p.parseFunc()
			case "var", "sig", "let":
				decl = p.parseVar()
			case "type":
				decl = p.parseTypeDecl()
			case "enum":
				decl = p.parseEnum()
			}
		}
		if decl == nil {
			// pub 后没有可识别声明：pub 单独透传（切片外语法，保守处理）
			return prefix
		}
		decl.IsPub = true
		// 把 pub 前缀与其后 trivia 插到声明 Children 最前
		all := make([]*Node, 0, len(trivia)+1+len(decl.Children))
		all = append(all, prefix)
		all = append(all, trivia...)
		all = append(all, decl.Children...)
		decl.Children = all
		return decl
	case t.Kind == compiler.Ident && (t.Text == "var" || t.Text == "sig" || t.Text == "let"):
		return p.parseVar()
	case t.Kind == compiler.Ident && t.Text == "func":
		return p.parseFunc()
	case t.Kind == compiler.Ident && t.Text == "type":
		return p.parseTypeDecl()
	case t.Kind == compiler.Ident && t.Text == "enum":
		return p.parseEnum()
	case t.Kind == compiler.Ident && t.Text == "const":
		return p.parseConst()
	}

	// 未知顶层 token：单列成 punct/keyword 叶，保守透传（切片不覆盖的语法）。
	p.pos++
	k := NPunct
	if t.Kind == compiler.Ident {
		k = NKeyword
	}
	return Leaf(k, t, idx)
}

func isTrivia(t compiler.Token) bool {
	return t.Kind == compiler.Space || t.Kind == compiler.Newline || t.Kind == compiler.Comment
}

func (p *parser) cur() compiler.Token { return p.toks[p.pos] }
func (p *parser) atEnd() bool         { return p.pos >= len(p.toks) || p.toks[p.pos].Kind == compiler.EOF }

// peekReceiverParen 判断当前 p.cur()=='(' 是否是方法 receiver 括号。
// 判据：跳过括号内 trivia 找到 ')'，其后（跳过 trivia）应是一个 Ident（方法名），
// 且该 Ident 之后（跳过 trivia）紧跟 '('（参数列表）。满足即为 receiver。
func (p *parser) peekReceiverParen() bool {
	depth := 0
	j := p.pos
	for ; j < len(p.toks) && p.toks[j].Kind != compiler.EOF; j++ {
		t := p.toks[j]
		if t.Text == "(" {
			depth++
		} else if t.Text == ")" {
			depth--
			if depth == 0 {
				break
			}
		}
	}
	if j >= len(p.toks) || p.toks[j].Text != ")" {
		return false
	}
	j++ // 越过 ')'
	for j < len(p.toks) && isTrivia(p.toks[j]) {
		j++
	}
	if j >= len(p.toks) || p.toks[j].Kind != compiler.Ident {
		return false
	}
	j++ // 越过方法名
	for j < len(p.toks) && isTrivia(p.toks[j]) {
		j++
	}
	return j < len(p.toks) && p.toks[j].Text == "("
}

// isIdentText 判断当前 token 是否为指定文本的标识符。
func (p *parser) isIdentText(s string) bool {
	return !p.atEnd() && p.cur().Kind == compiler.Ident && p.cur().Text == s
}

// eatTrivia 消费并挂接 trivia 到节点。
func (p *parser) eatTrivia(n *Node) {
	for !p.atEnd() && isTrivia(p.cur()) {
		idx := p.pos
		n.Add(Leaf(NTrivia, p.cur(), idx))
		p.pos++
	}
}

// eatText 消费一个指定文本的标识符/标点，作为叶节点挂接。找不到返回 nil。
func (p *parser) eatText(n *Node, text string, kind NodeKind) *Node {
	if p.atEnd() || p.cur().Text != text {
		return nil
	}
	idx := p.pos
	leaf := Leaf(kind, p.cur(), idx)
	n.Add(leaf)
	p.pos++
	return leaf
}

// parsePackage 解析 `package name`。trivia 作为独立节点挂到 File，这里只处理
// 关键字到名称的连续部分（前导 trivia 由 parseTopLevel 的 trivia 节点承载）。
func (p *parser) parsePackage() *Node {
	n := &Node{Kind: NPackage}
	p.eatText(n, "package", NKeyword)
	p.eatTrivia(n)
	if !p.atEnd() && p.cur().Kind == compiler.Ident {
		idx := p.pos
		id := Leaf(NIdent, p.cur(), idx)
		id.Name = p.cur().Text
		n.Add(id)
		p.pos++
	}
	return n
}

// parseImport 解析 `import "path"` 或 `import alias "path"`。
func (p *parser) parseImport() *Node {
	n := &Node{Kind: NImport}
	p.eatText(n, "import", NKeyword)
	p.eatTrivia(n)
	// import 块：`import ( "a"; alias "b"; ... )`。块内每条建成独立 NImport
	// 子节点（无 import 关键字），供 collectImportPaths 逐条提取包名；'(',')'
	// 与全部 trivia 作为叶保留，保证 round-trip 无损。
	if !p.atEnd() && p.cur().Text == "(" {
		p.eatText(n, "(", NPunct)
		for !p.atEnd() {
			t := p.cur()
			if t.Text == ")" {
				p.eatText(n, ")", NPunct)
				break
			}
			if isTrivia(t) {
				n.Add(Leaf(NTrivia, t, p.pos))
				p.pos++
				continue
			}
			// 一条 import：[alias] "path"
			entry := &Node{Kind: NImport}
			if p.cur().Kind == compiler.Ident {
				idx := p.pos
				id := Leaf(NIdent, p.cur(), idx)
				id.Name = p.cur().Text
				entry.Add(id)
				p.pos++
				for !p.atEnd() && isTrivia(p.cur()) {
					entry.Add(Leaf(NTrivia, p.cur(), p.pos))
					p.pos++
				}
			}
			if !p.atEnd() && p.cur().Kind == compiler.String {
				entry.Add(Leaf(NLit, p.cur(), p.pos))
				p.pos++
			}
			n.Add(entry)
			for !p.atEnd() && isTrivia(p.cur()) {
				n.Add(Leaf(NTrivia, p.cur(), p.pos))
				p.pos++
			}
		}
		return n
	}
	// 可选别名
	if !p.atEnd() && p.cur().Kind == compiler.Ident {
		idx := p.pos
		id := Leaf(NIdent, p.cur(), idx)
		id.Name = p.cur().Text
		n.Add(id)
		p.pos++
		p.eatTrivia(n)
	}
	if !p.atEnd() && p.cur().Kind == compiler.String {
		idx := p.pos
		n.Add(Leaf(NLit, p.cur(), idx))
		p.pos++
	}
	return n
}

// parseTypeDecl 解析 `type Name struct { fields }`。受控子集只支持 struct 类型。
// 类型名作为 NType 的第一个 NIdent 子节点（带 Name），字段名作为 NField 的名字。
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
	// '=' 原样纳入，之后按类型解析（含联合），使 lowerUnion 能擦除。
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
	// 余下签名 tokens（参数括号/结果类型/空白），到换行或 '}' 为止，逐个叶子透传。
	for !p.atEnd() {
		t := p.cur()
		if t.Kind == compiler.Newline || t.Text == "}" {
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
	// （使联合建成 NUnion，供 lowerUnion 擦除）。整块由本 NVar 消费到 ')'。
	if !p.atEnd() && p.cur().Text == "(" {
		p.eatText(n, "(", NPunct)
		p.parseVarGroupBody(n)
		return n
	}
	// 名称
	if !p.atEnd() && p.cur().Kind == compiler.Ident {
		idx := p.pos
		id := Leaf(NIdent, p.cur(), idx)
		id.Name = p.cur().Text
		n.Add(id)
		n.Name = p.cur().Text
		p.pos++
	}
	p.eatTrivia(n)
	// 可选类型（标识符或联合类型），直到 '=' 或换行
	if !p.atEnd() && p.isTypeStart(p.cur()) {
		n.Add(p.parseType())
		p.eatTrivia(n)
	}
	// 可选 = expr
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
func (p *parser) parseCallArgsParen() *Node {
	n := &Node{Kind: NParen}
	p.eatText(n, "(", NPunct)
	depth := 1
	for !p.atEnd() && depth > 0 {
		t := p.cur()
		if t.Text == ")" {
			p.eatText(n, ")", NPunct)
			break
		}
		if isTrivia(t) || t.Text == "," {
			n.Add(Leaf(classifyLeaf(t), t, p.pos))
			p.pos++
			continue
		}
		// 逐个实参按表达式解析：形成 NCall/NSelector/NLambda/NBinary 等真实节点。
		arg := p.parseExpr(0)
		if arg == nil {
			// 兜底：无法解析则当普通叶子推进，避免死循环。
			n.Add(Leaf(classifyLeaf(p.cur()), p.cur(), p.pos))
			p.pos++
			continue
		}
		n.Add(arg)
	}
	return n
}

// parseParenGroup 解析一对括号及其内部内容（保留内部所有 token）。
func (p *parser) parseParenGroup() *Node {
	n := &Node{Kind: NParen}
	p.eatText(n, "(", NPunct)
	depth := 1
	for !p.atEnd() && depth > 0 {
		t := p.cur()
		idx := p.pos
		// 调用实参里的箭头 lambda：
		//   - 参数区带括号 `Signal.computed(() => x)` / `apply((x int) => x+1, 1)`：
		//     在内层 '(' 处前瞻到本层 '=>'，整段交给 parseParenLambda（含参数区括号）。
		//   - 参数区是单个标识符 `apply(x => x*2, 5)`：在 Ident 处前瞻到 '=>'，
		//     同样交给 parseParenLambda，避免 'x' 被误当成类型解析掉。
		// 两者都保证参数区被纳入 lambda 节点，desugar 后不会多出前缀 '()' 或残留 '=>'。
		if depth == 1 && (t.Text == "(" || t.Kind == compiler.Ident) && p.parenHasTopArrow(idx) {
			if lam := p.parseParenLambda(); lam != nil {
				n.Add(lam)
				break // lambda 已消费到本层 ')' 前的 body，收尾 ')' 由下一轮处理
			}
		}
		if t.Text == "(" {
			depth++
		} else if t.Text == ")" {
			depth--
			if depth == 0 {
				p.eatText(n, ")", NPunct)
				break
			}
		}
		// 联合类型 A|B 在括号内（如参数 x int|string）——按类型片段解析
		if depth == 1 && isTrivia(t) {
			n.Add(Leaf(NTrivia, t, idx))
			p.pos++
			continue
		}
		// 括号内箭头 lambda：`(x => x+1)` / `(x, y int) => ...` 作为调用实参。
		// 前瞻：从当前位置到匹配的 ')' 之间若有顶层 '=>'，把整段解析成 NLambda。
		if depth == 1 && p.parenHasTopArrow(idx) {
			if lam := p.parseParenLambda(); lam != nil {
				n.Add(lam)
				break // lambda 已消费到 ')' 前的 body，循环收尾 ')' 由下一轮处理
			}
		}
		if depth == 1 && t.Kind == compiler.Ident {
			n.Add(p.parseType())
			continue
		}
		// 切片类型 []T 在括号内（如参数 xs []int）：'[' 后紧跟 ']' 时按类型解析。
		if depth == 1 && t.Text == "[" {
			j := idx + 1
			for j < len(p.toks) && isTrivia(p.toks[j]) {
				j++
			}
			if j < len(p.toks) && p.toks[j].Text == "]" {
				n.Add(p.parseType())
				continue
			}
		}
		// 指针类型 *T 在括号内（如参数 v *int | *string）：按类型解析（含联合）。
		if depth == 1 && t.Text == "*" {
			n.Add(p.parseType())
			continue
		}
		// 逗号/其他标点作为叶
		n.Add(Leaf(NPunct, t, idx))
		p.pos++
	}
	return n
}

// parseType 解析类型（标识符 / 复合类型 / A|B|C 联合类型）。
//
// 联合检测对齐 compiler.unionSpan + typeEnd：先用 token 级 typeEnd 消费一个
// 完整类型原子（支持 selector `pkg.Type`、指针 `*T`、切片/数组 `[]T`/`[N]T`、
// map[K]V、泛型 `T[Args]` 等），再检测顶层 `|` 组成联合。含联合时把整段区间
// 的叶子原样纳入 NUnion（无损 + unionMembers 可提取复合成员）；无联合时保留
// 原有 NSliceType/NPtrType 结构（collections 等 pass 依赖），简单标识符仍返回
// NIdent（下游 pub 降名依赖其 Name）。
func (p *parser) parseType() *Node {
	start := p.pos
	atomEnd := p.typeEndAt(start)
	// 检测后续顶层 '|'：从第一个类型原子的结束处跳过 trivia。
	cur := atomEnd
	for cur < len(p.toks) && isTrivia(p.toks[cur]) {
		cur++
	}
	if cur >= len(p.toks) || p.toks[cur].Text != "|" {
		// 无联合：走原子解析，保持既有节点结构与无损。
		return p.parseTypeAtom()
	}
	// 含联合：让 unionSpan 扩展到最后一个成员终点。
	end := atomEnd
	hasUnion := false
	for cur < len(p.toks) && p.toks[cur].Text == "|" {
		next := cur + 1
		for next < len(p.toks) && isTrivia(p.toks[next]) {
			next++
		}
		if next >= len(p.toks) || !p.isTypeStartTok(p.toks[next]) {
			break
		}
		end = p.typeEndAt(next)
		hasUnion = true
		cur = end
		for cur < len(p.toks) && isTrivia(p.toks[cur]) {
			cur++
		}
	}
	if !hasUnion {
		return p.parseTypeAtom()
	}
	un := &Node{Kind: NUnion, IsUnion: true, From: start, To: end}
	for i := start; i < end; i++ {
		k := NPunct
		switch p.toks[i].Kind {
		case compiler.Ident:
			k = NIdent
		case compiler.String, compiler.Number, compiler.Rune, compiler.Template:
			k = NLit
		}
		if isTrivia(p.toks[i]) {
			k = NTrivia
		}
		leaf := Leaf(k, p.toks[i], i)
		if k == NIdent {
			leaf.Name = p.toks[i].Text
		}
		leaf.Parent = un
		un.Add(leaf)
	}
	p.pos = end
	return un
}

// isTypeStartTok 判断 token 是否可能是类型起始（对齐 compiler.isTypeStartTok）。
func (p *parser) isTypeStartTok(t compiler.Token) bool {
	if t.Kind == compiler.Operator {
		switch t.Text {
		case "*", "[", "<-", "(":
			return true
		}
		return false
	}
	if t.Kind != compiler.Ident {
		return false
	}
	switch t.Text {
	case "return", "if", "else", "for", "break", "continue", "goto", "defer",
		"go", "switch", "case", "default", "range", "var", "const", "import", "package":
		return false
	}
	return true
}

// typeEndAt 返回从 p.toks[start] 开始的一个完整类型原子的结束下标（不含），
// 复刻 compiler.typeEnd 的复合类型边界识别。
func (p *parser) typeEndAt(start int) int {
	i := start
	for i < len(p.toks) && isTrivia(p.toks[i]) {
		i++
	}
	if i >= len(p.toks) {
		return maxInt(start, i)
	}
	t := p.toks[i]
	if t.Text == "*" { // 指针 *T
		return p.typeEndAt(i + 1)
	}
	if t.Text == "<-" { // 通道方向 <-chan T
		j := i + 1
		for j < len(p.toks) && isTrivia(p.toks[j]) {
			j++
		}
		if j < len(p.toks) && p.toks[j].Text == "chan" {
			return p.typeEndAt(j + 1)
		}
		return i + 1
	}
	if t.Text == "chan" {
		j := i + 1
		for j < len(p.toks) && isTrivia(p.toks[j]) {
			j++
		}
		if j < len(p.toks) && p.toks[j].Text == "<-" {
			j++
			for j < len(p.toks) && isTrivia(p.toks[j]) {
				j++
			}
		}
		if j < len(p.toks) {
			return p.typeEndAt(j)
		}
		return i + 1
	}
	if t.Text == "map" {
		j := i + 1
		for j < len(p.toks) && isTrivia(p.toks[j]) {
			j++
		}
		if j < len(p.toks) && p.toks[j].Text == "[" {
			close := p.matchDelimAt(j, "[", "]")
			if close > j {
				return p.typeEndAt(close + 1)
			}
		}
		return i + 1
	}
	if t.Text == "func" {
		j := i + 1
		for j < len(p.toks) && isTrivia(p.toks[j]) {
			j++
		}
		if j < len(p.toks) && p.toks[j].Text == "(" {
			close := p.matchDelimAt(j, "(", ")")
			if close <= j {
				return close + 1
			}
			r := close + 1
			for r < len(p.toks) && isTrivia(p.toks[r]) {
				r++
			}
			if r < len(p.toks) && p.toks[r].Text == "{" {
				return close + 1 // 函数类型无结果，body 是字面量
			}
			if r < len(p.toks) && p.toks[r].Text == "(" {
				return p.matchDelimAt(r, "(", ")") + 1
			}
			return p.typeEndAt(r)
		}
		return i + 1
	}
	// []T / [N]T / [k]T：'[' ... ']' 后跟元素类型。
	if t.Text == "[" {
		close := p.matchDelimAt(i, "[", "]")
		if close > i {
			return p.typeEndAt(close + 1)
		}
		return i + 1
	}
	// 标识符及其后缀：. ident（selector）、[Args]（泛型实例化）。
	// 后缀必须【紧跟】标识符（无 trivia），否则是「参数名 + 类型」分隔
	// （如 `xs []int`），不能吞进同一类型原子。
	end := i + 1
	for end < len(p.toks) {
		if end+1 < len(p.toks) && p.toks[end].Text == "." && p.toks[end+1].Kind == compiler.Ident {
			end += 2
			continue
		}
		if p.toks[end].Text == "[" {
			close := p.matchDelimAt(end, "[", "]")
			if close > end {
				end = close + 1
				continue
			}
		}
		break
	}
	return end
}

// matchDelimAt 在 p.toks 上找 open 处 l 的配对 r 下标（考虑嵌套，跳过 trivia 无关）。
func (p *parser) matchDelimAt(open int, l, r string) int {
	depth := 0
	for i := open; i < len(p.toks); i++ {
		if p.toks[i].Text == l {
			depth++
		}
		if p.toks[i].Text == r {
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// parseTypeAtom 解析单个类型原子（无联合），保留既有节点结构。
func (p *parser) parseTypeAtom() *Node {
	// 指针类型 *T：'*' 后跟元素类型（元素标识符叶子带 Name，供 pub 降名）。
	if !p.atEnd() && p.cur().Text == "*" {
		pt := &Node{Kind: NPtrType}
		p.eatText(pt, "*", NPunct)
		p.eatTrivia(pt)
		if !p.atEnd() && p.isTypeStart(p.cur()) {
			pt.Add(p.parseTypeAtom())
		}
		return pt
	}
	// 切片类型 []T / 数组类型 [N]T：'[' ... ']' 后跟元素类型。
	// 空方括号 → NSliceType；有长度表达式 → NArrayType（AST 完备性）。
	if !p.atEnd() && p.cur().Text == "[" {
		close := p.matchDelimAt(p.pos, "[", "]")
		// close 是 ']' 的下标；[] 时 close==pos+1（中间无非 trivia token）。
		hasLen := false
		for i := p.pos + 1; i < close; i++ {
			if !isTrivia(p.toks[i]) {
				hasLen = true
				break
			}
		}
		st := &Node{Kind: NSliceType}
		if hasLen {
			st.Kind = NArrayType
		}
		p.eatText(st, "[", NPunct)
		p.eatTrivia(st)
		depth := 1
		for !p.atEnd() && depth > 0 {
			if p.cur().Text == "[" {
				depth++
			} else if p.cur().Text == "]" {
				depth--
			}
			if depth == 0 {
				p.eatText(st, "]", NPunct)
				break
			}
			st.Add(Leaf(NPunct, p.cur(), p.pos))
			p.pos++
		}
		p.eatTrivia(st)
		if !p.atEnd() && p.isTypeStart(p.cur()) {
			st.Add(p.parseTypeAtom())
		}
		return st
	}
	// 通道类型 chan T / <-chan T / chan<- T：建成 NChanType（叶子保序）。
	if !p.atEnd() && (p.cur().Text == "chan" || p.cur().Text == "<-") {
		ct := &Node{Kind: NChanType}
		// 最多消费方向前缀 + chan + 可选 <-，直到遇元素类型起始。
		for !p.atEnd() && (p.cur().Text == "chan" || p.cur().Text == "<-") {
			ct.Add(Leaf(NPunct, p.cur(), p.pos))
			p.pos++
			p.eatTrivia(ct)
		}
		if !p.atEnd() && p.isTypeStart(p.cur()) {
			ct.Add(p.parseTypeAtom())
		}
		return ct
	}
	// 函数类型 func(params) results：建成 NFuncType（区别于函数字面量 NFuncLit，无 body）。
	if !p.atEnd() && p.cur().Text == "func" && p.pos+1 < len(p.toks) && p.toks[p.pos+1].Text == "(" {
		ft := &Node{Kind: NFuncType}
		p.eatText(ft, "func", NKeyword)
		p.eatTrivia(ft)
		if !p.atEnd() && p.cur().Text == "(" {
			ft.Add(p.parseParenGroup())
		}
		p.eatTrivia(ft)
		// 结果：到类型边界为止的类型 token。
		if !p.atEnd() && p.isTypeStart(p.cur()) {
			ft.Add(p.parseTypeAtom())
		} else if !p.atEnd() && p.cur().Text == "(" {
			ft.Add(p.parseResultList())
		}
		return ft
	}
	// map[K]V：'map' 后跟 '[K]' + 值类型，建成 NCompositeType 容器（无损）。
	if !p.atEnd() && p.cur().Text == "map" {
		close := p.matchDelimAt(p.pos+1, "[", "]")
		if close > p.pos+1 {
			m := &Node{Kind: NCompositeType}
			for i := p.pos; i <= close; i++ {
				leaf := Leaf(classifyTok(p.toks[i]), p.toks[i], i)
				if leaf.Kind == NIdent {
					leaf.Name = p.toks[i].Text
				}
				leaf.Parent = m
				m.Add(leaf)
			}
			p.pos = close + 1
			p.eatTrivia(m)
			if !p.atEnd() && p.isTypeStart(p.cur()) {
				m.Add(p.parseTypeAtom())
			}
			return m
		}
	}
	// 先取第一个标识符，随后消费 selector 后缀 `.Ident` 与泛型实例化 `[Args]`。
	idx := p.pos
	first := Leaf(NIdent, p.cur(), idx)
	p.pos++
	var container *Node // 有后缀时用它承载所有叶子，保证调用方一次 Add 消费完整原子
	ensureContainer := func() *Node {
		if container == nil {
			container = &Node{Kind: NSelector, From: idx}
			f := first
			f.Parent = container
			container.Add(f)
		}
		return container
	}
	// 后缀必须【紧跟】标识符（无 trivia），否则是「参数名 类型」分隔。
	for !p.atEnd() {
		if p.cur().Text == "." && p.pos+1 < len(p.toks) && p.toks[p.pos+1].Kind == compiler.Ident {
			c := ensureContainer()
			dot := Leaf(NPunct, p.cur(), p.pos)
			dot.Parent = c
			c.Add(dot)
			p.pos++
			id := Leaf(NIdent, p.cur(), p.pos)
			id.Name = p.cur().Text
			id.Parent = c
			c.Add(id)
			p.pos++
			continue
		}
		if p.cur().Text == "[" {
			close := p.matchDelimAt(p.pos, "[", "]")
			if close > p.pos {
				c := ensureContainer()
				for i := p.pos; i <= close; i++ {
					leaf := Leaf(classifyTok(p.toks[i]), p.toks[i], i)
					if leaf.Kind == NIdent {
						leaf.Name = p.toks[i].Text
					}
					leaf.Parent = c
					c.Add(leaf)
				}
				p.pos = close + 1
				continue
			}
		}
		break
	}
	if container != nil {
		return container
	}
	return first
}

// isStmtStart 判断 token 是否是一条语句的起始（交给 parseStmt 统一识别）。
func (p *parser) isStmtStart(t compiler.Token) bool {
	if t.Kind != compiler.Ident && t.Text != ";" {
		return false
	}
	switch t.Text {
	case "return", "if", "for", "switch", "select", "defer", "go",
		"break", "continue", "goto", "fallthrough", "const", ";":
		return true
	case "var", "sig", "let":
		return p.stmtIsVarDecl()
	}
	// 标签语句 `L:`（标识符后紧跟冒号）。
	if t.Kind == compiler.Ident && p.pos+1 < len(p.toks) && p.toks[p.pos+1].Text == ":" {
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
		if t.Kind == compiler.Ident && t.Text == "var" {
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
		// return 后的 trivia 与表达式
		p.eatTrivia(n)
		if !p.atEnd() && p.cur().Text != "}" && p.cur().Text != "\n" && p.cur().Kind != compiler.EOF {
			n.Add(p.parseExpr(0))
		}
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
	// 标签语句 `L:`：标识符紧跟冒号（同行），且不是三目/其他。
	if !p.atEnd() && p.cur().Kind == compiler.Ident && p.pos+1 < len(p.toks) && p.toks[p.pos+1].Text == ":" {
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
// 头部（到 '{' 前）逐叶透传；body 按 case/default 切成 NCase 子节点。
func (p *parser) parseSwitchStmt() *Node {
	n := &Node{Kind: NSwitch}
	p.eatText(n, "switch", NKeyword)
	p.eatTrivia(n)
	// 头部：到顶层 '{' 前的所有 token（含 x.(type) 判定），逐叶透传保序。
	depth := 0
	for !p.atEnd() {
		t := p.cur()
		if depth == 0 && t.Text == "{" {
			break
		}
		if t.Text == "(" || t.Text == "[" {
			depth++
		} else if t.Text == ")" || t.Text == "]" {
			depth--
		}
		if t.Text == "." && p.pos+1 < len(p.toks) && p.toks[p.pos+1].Text == "(" {
			// 探测 x.(type) 类型开关标记（叶子仍逐个透传）。
			for j := p.pos + 1; j < len(p.toks) && j < p.pos+4; j++ {
				if p.toks[j].Text == "type" {
					n.IsTypeSwitch = true
				}
			}
		}
		if isTrivia(t) {
			n.Add(Leaf(NTrivia, t, p.pos))
		} else {
			leaf := Leaf(classifyTok(t), t, p.pos)
			if leaf.Kind == NIdent {
				leaf.Name = t.Text
			}
			n.Add(leaf)
		}
		p.pos++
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
func (p *parser) parseCaseClause() *Node {
	n := &Node{Kind: NCase}
	isDef := p.isIdentText("default")
	n.IsDefault = isDef
	p.eatText(n, p.cur().Text, NKeyword) // case / default
	p.eatTrivia(n)
	// 冒号前的 case 表达式（default 无）：逐叶透传。
	for !p.atEnd() && p.cur().Text != ":" && p.cur().Text != "{" && p.cur().Kind != compiler.EOF {
		if isTrivia(p.cur()) {
			n.Add(Leaf(NTrivia, p.cur(), p.pos))
		} else {
			n.Add(Leaf(classifyTok(p.cur()), p.cur(), p.pos))
		}
		p.pos++
	}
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
	if !p.atEnd() && p.cur().Text != "\n" && p.cur().Text != "}" && p.cur().Kind != compiler.EOF {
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
		p.cur().Kind == compiler.Ident && p.cur().Text != "\n" {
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
		for !p.atEnd() && p.cur().Text != ")" {
			if isTrivia(p.cur()) {
				n.Add(Leaf(NTrivia, p.cur(), p.pos))
				p.pos++
				continue
			}
			n.Add(Leaf(classifyTok(p.cur()), p.cur(), p.pos))
			p.pos++
		}
		if !p.atEnd() {
			p.eatText(n, ")", NPunct)
		}
		return n
	}
	// 单行 const：名字 + 可选类型 + '=' 表达式，逐叶保序（const 在切片里不做语义降级）。
	for !p.atEnd() && p.cur().Text != "\n" && p.cur().Text != "}" && p.cur().Kind != compiler.EOF {
		k := classifyTok(p.cur())
		leaf := Leaf(k, p.cur(), p.pos)
		if k == NIdent {
			leaf.Name = p.cur().Text
			if n.Name == "" {
				n.Name = p.cur().Text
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
		if t.Kind == compiler.EOF || t.Text == "\n" || t.Text == ";" {
			return false
		}
		if t.Kind == compiler.Space || t.Kind == compiler.Comment {
			continue
		}
		return t.Kind == compiler.Ident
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
		if t.Kind == compiler.EOF {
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
// 复用 parseExpr + 赋值运算符识别，产出 NAssign（:=）或 NExprStmt。
func (p *parser) parseIfInit() *Node {
	left := p.parseExpr(0)
	saved := p.pos
	var pending []*Node
	for !p.atEnd() && isTrivia(p.cur()) {
		pending = append(pending, Leaf(NTrivia, p.cur(), p.pos))
		p.pos++
	}
	if !p.atEnd() && isAssignOp(p.cur().Text) {
		n := &Node{Kind: NAssign}
		n.Add(left)
		for _, tr := range pending {
			n.Add(tr)
		}
		n.Add(Leaf(NAssign, p.cur(), p.pos))
		p.pos++
		p.eatTrivia(n)
		if !p.atEnd() && p.cur().Text != ";" && p.cur().Text != "{" {
			n.Add(p.parseExpr(0))
		}
		return n
	}
	p.pos = saved
	n := &Node{Kind: NExprStmt}
	n.Add(left)
	return n
}

func (p *parser) parseIfStmt() *Node {
	n := &Node{Kind: NIf}
	p.eatText(n, "if", NKeyword)
	p.eatTrivia(n)
	// Go 三段式 `if init; cond { ... }`：init 是短声明/赋值，必须纳入本 NIf，
	// 否则 `n := x` 会散落到外层块（树形态错、绑定也错）。先探测顶层 ';'。
	if p.hasTopSemiBeforeBrace() {
		if init := p.parseIfInit(); init != nil {
			n.Add(init)
		}
		p.eatTrivia(n)
		if !p.atEnd() && p.cur().Text == ";" {
			p.eatText(n, ";", NPunct)
			p.eatTrivia(n)
		}
	}
	// 条件：优先尝试 is 守卫（x is T / (x is T) / !(x is T) / 复合 &&），
	// 命中则建成带语义的 NTypeGuard；否则回退普通表达式解析。
	if !p.atEnd() && p.cur().Text != "{" && p.cur().Text != "\n" {
		if g := p.tryParseGuardCond(); g != nil {
			n.Add(g)
		} else {
			n.Add(p.parseExpr(0))
		}
	}
	p.eatTrivia(n)
	if !p.atEnd() && p.cur().Text == "{" {
		n.Add(p.parseBlock())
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
		n.Add(p.parseBlock())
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
	h := &Node{Kind: NForHeader}
	depth := 0
	for !p.atEnd() {
		t := p.cur()
		idx := p.pos
		if depth == 0 && t.Text == "{" {
			break
		}
		switch t.Text {
		case "(", "[":
			depth++
		case ")", "]":
			depth--
		}
		k := NPunct
		if isTrivia(t) {
			k = NTrivia
		} else if t.Kind == compiler.Ident {
			k = NIdent // 循环变量/range 变量，保留名字语义供降级遍历
		}
		h.Add(Leaf(k, t, idx))
		p.pos++
	}
	n.Add(h)
	if !p.atEnd() && p.cur().Text == "{" {
		n.Add(p.parseBlock())
	}
	return n
}

// parseExprStmt 解析赋值或表达式语句，吃到换行或 } 为止。
func (p *parser) parseExprStmt() *Node {
	// 先解析左侧表达式
	left := p.parseExpr(0)
	// 观察是否有赋值运算符
	saved := p.pos
	var pending []*Node
	for !p.atEnd() && isTrivia(p.cur()) {
		pi := p.pos
		pending = append(pending, Leaf(NTrivia, p.cur(), pi))
		p.pos++
	}
	if !p.atEnd() && isAssignOp(p.cur().Text) {
		n := &Node{Kind: NAssign}
		n.Add(left)
		for _, tr := range pending {
			n.Add(tr)
		}
		ai := p.pos
		n.Add(Leaf(NAssign, p.cur(), ai)) // 赋值运算符叶
		p.pos++
		p.eatTrivia(n)
		if !p.atEnd() && p.cur().Text != "}" && p.cur().Text != "\n" && p.cur().Kind != compiler.EOF {
			n.Add(p.parseExpr(0))
		}
		p.attachQuestion(n)
		return n
	}
	// 不是赋值：回退 trivia，作为表达式语句
	p.pos = saved
	n := &Node{Kind: NExprStmt}
	n.Add(left)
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
	if p.atEnd() || p.cur().Text != "?" || p.cur().Kind != compiler.Operator {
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
	for j < len(p.toks) && p.toks[j].Kind != compiler.EOF {
		t := p.toks[j]
		if t.Kind == compiler.Newline || t.Text == ";" || t.Text == "}" {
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
	switch s {
	case "=", ":=", "+=", "-=", "*=", "/=", "%=":
		return true
	}
	return false
}

// parseExpr 是 Pratt 解析，处理优先级（受控子集：|| && == != < > + - * / 与调用/选择器）。
func (p *parser) parseExpr(minPrec int) *Node {
	left := p.parseUnary()
	for !p.atEnd() {
		// 跳过 trivia 观察运算符，但要保留：先记录位置
		saved := p.pos
		for !p.atEnd() && isTrivia(p.cur()) {
			p.pos++
		}
		if p.atEnd() {
			p.pos = saved
			break
		}
		op := p.cur()
		// 箭头 lambda：left 是参数区（单 Ident 或 NParen），'=> ' 之后是 body。
		if op.Text == "=>" && op.Kind == compiler.Operator {
			lam := p.parseLambdaTail(left, saved)
			if lam != nil {
				return lam
			}
			p.pos = saved
			break
		}
		prec, ok := binaryPrec(op.Text)
		if !ok || prec < minPrec {
			p.pos = saved
			break
		}
		// 把 saved..当前 的 trivia 作为叶挂到 binary 节点
		n := &Node{Kind: NBinary}
		n.Add(left)
		for i := saved; i < p.pos; i++ {
			n.Add(Leaf(NTrivia, p.toks[i], i))
		}
		oidx := p.pos
		n.Add(Leaf(NPunct, p.cur(), oidx))
		p.pos++
		p.eatTrivia(n)
		right := p.parseExpr(prec + 1)
		n.Add(right)
		left = n
	}
	return left
}

func binaryPrec(s string) (int, bool) {
	switch s {
	case "||":
		return 1, true
	case "&&":
		return 2, true
	case "==", "!=", "<", ">", "<=", ">=":
		return 3, true
	case "+", "-":
		return 4, true
	case "*", "/", "%":
		return 5, true
	default:
		return 0, false
	}
}

// parseUnary 解析一元运算与 primary 及后缀（调用、选择器、索引、类型断言）。
func (p *parser) parseUnary() *Node {
	// 前缀一元运算符：- ! + & * <-（<- 是 channel 接收）。独立 NUnary 节点，
	// 内部叶子沿用原 token：运算符 NPunct + 操作数，顺序/From 不变。
	if !p.atEnd() {
		t := p.cur()
		if t.Kind == compiler.Operator && isUnaryOp(t.Text) {
			idx := p.pos
			n := &Node{Kind: NUnary, Name: t.Text} // Name 存运算符，便于视图/lower 读取
			n.Add(Leaf(NPunct, t, idx))
			p.pos++
			p.eatTrivia(n)
			n.Add(p.parseUnary())
			return n
		}
	}
	return p.parsePrimary()
}

func isUnaryOp(s string) bool {
	switch s {
	case "-", "!", "+", "&", "*", "<-":
		return true
	}
	return false
}

// parsePrimary 解析字面量、标识符、括号，并挂接后缀调用/选择器。
func (p *parser) parsePrimary() *Node {
	if p.atEnd() {
		return &Node{Kind: NPunct}
	}
	t := p.cur()
	idx := p.pos
	var base *Node

	switch t.Kind {
	case compiler.JSX:
		// JSX 整块单 token → NJsx 薄包装（叶子文本/From 不变，round-trip 无损）。
		base = Leaf(NJsx, t, idx)
		p.pos++
	case compiler.Ident:
		// 函数字面量 `func(...) {...}`：只有 func 后紧跟 '(' 才是字面量；
		// `func(v int|string){}`（union guard）也走此路径，parseFuncLit 内部用
		// parseParenGroup 保留参数类型结构，不破坏 union 节点。
		if t.Text == "func" && !p.atEnd() && p.toks[p.pos+1].Text == "(" {
			base = p.parseFuncLit()
		} else {
			base = Leaf(NIdent, t, idx)
			base.Name = t.Text
			p.pos++
		}
	case compiler.Number, compiler.String, compiler.Rune, compiler.Template:
		base = Leaf(NLit, t, idx)
		p.pos++
	case compiler.Operator:
		if t.Text == "(" {
			base = p.parseParenGroup()
		} else if t.Text == "[" {
			if comp := p.tryParseCompositeLit(); comp != nil {
				base = comp
			} else {
				base = Leaf(NPunct, t, idx)
				p.pos++
			}
		} else {
			base = Leaf(NPunct, t, idx)
			p.pos++
		}
	default:
		base = Leaf(NPunct, t, idx)
		p.pos++
	}

	// 后缀：调用 () / 选择器 . / 类型断言 .(T) / 索引 [i] / 切片 [lo:hi]
	for !p.atEnd() {
		t2 := p.cur()
		if t2.Kind == compiler.Space || t2.Kind == compiler.Newline || t2.Kind == compiler.Comment {
			break
		}
		if t2.Text == "(" {
			var grp *Node
			if base.Kind == NIdent && base.Name == "func" {
				grp = p.parseParenGroup()
			} else {
				grp = p.parseCallArgsParen()
			}
			n := &Node{Kind: NCall}
			n.Add(base)
			n.Add(grp)
			base = n
			continue
		}
		if t2.Text == "." {
			// 类型断言 x.(T)：'.' 后紧跟 '('，读到匹配 ')' 建成 NTypeAssert。
			if p.pos+1 < len(p.toks) && p.toks[p.pos+1].Text == "(" {
				base = p.parseTypeAssert(base)
				continue
			}
			di := p.pos
			dot := Leaf(NPunct, t2, di)
			p.pos++
			n := &Node{Kind: NSelector}
			n.Add(base)
			n.Add(dot)
			if !p.atEnd() && p.cur().Kind == compiler.Ident {
				ni := p.pos
				id := Leaf(NIdent, p.cur(), ni)
				id.Name = p.cur().Text
				n.Add(id)
				p.pos++
			}
			base = n
			continue
		}
		if t2.Text == "[" {
			// 索引 xs[i] 或切片 xs[lo:hi]：读完整个 [...] 括号建成节点。
			// 注意与复合字面量区分——这里 base 已是表达式，'[' 必为索引/切片后缀。
			if sub := p.parseIndexOrSlice(base); sub != nil {
				base = sub
				continue
			}
		}
		break
	}
	return base
}

// parseFuncLit 解析函数字面量 `func(params) results { body }`（薄包装，叶子顺序不变）。
func (p *parser) parseFuncLit() *Node {
	n := &Node{Kind: NFuncLit}
	p.eatText(n, "func", NKeyword)
	p.eatTrivia(n)
	if !p.atEnd() && p.cur().Text == "(" {
		n.Add(p.parseParenGroup()) // 参数用 parseParenGroup 保留类型结构（union guard 依赖）
	}
	p.eatTrivia(n)
	// 结果列表：参数 ')' 之后到 '{' 之前的类型 token，逐叶透传（结果可为 (T,error)）。
	for !p.atEnd() && p.cur().Text != "{" && p.cur().Kind != compiler.EOF {
		if p.cur().Text == "(" {
			n.Add(p.parseResultList())
		} else {
			n.Add(Leaf(classifyTok(p.cur()), p.cur(), p.pos))
			p.pos++
		}
	}
	if !p.atEnd() && p.cur().Text == "{" {
		n.Add(p.parseBlock())
	}
	return n
}

// parseTypeAssert 解析 x.(T)：'.' '(' Type ')'，整体包成 NTypeAssert。
func (p *parser) parseTypeAssert(base *Node) *Node {
	n := &Node{Kind: NTypeAssert}
	n.Add(base)
	n.Add(Leaf(NPunct, p.cur(), p.pos)) // '.'
	p.pos++
	if !p.atEnd() && p.cur().Text == "(" {
		n.Add(Leaf(NPunct, p.cur(), p.pos))
		p.pos++
		p.eatTrivia(n)
		if !p.atEnd() && p.isTypeStart(p.cur()) {
			n.Add(p.parseType())
		}
		p.eatTrivia(n)
		if !p.atEnd() && p.cur().Text == ")" {
			n.Add(Leaf(NPunct, p.cur(), p.pos))
			p.pos++
		}
	}
	return n
}

// parseIndexOrSlice 解析索引 xs[i] 或切片 xs[lo:hi]（薄包装，叶子顺序不变）。
func (p *parser) parseIndexOrSlice(base *Node) *Node {
	close := p.matchDelimAt(p.pos, "[", "]")
	if close < 0 || close >= len(p.toks) {
		return nil
	}
	// 判断括号内是否有顶层 ':' → 切片；否则索引。
	hasColon := false
	depth := 0
	for i := p.pos + 1; i < close; i++ {
		switch p.toks[i].Text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		case ":":
			if depth == 0 {
				hasColon = true
			}
		}
	}
	kind := NIndex
	if hasColon {
		kind = NSliceExpr
	}
	n := &Node{Kind: kind}
	n.Add(base)
	// 原样消费 '[' .. ']' 的叶子（保序无损）。
	for i := p.pos; i <= close; i++ {
		k := classifyTok(p.toks[i])
		if k == NIdent {
			leaf := Leaf(k, p.toks[i], i)
			leaf.Name = p.toks[i].Text
			leaf.Parent = n
			n.Add(leaf)
		} else {
			n.Add(Leaf(k, p.toks[i], i))
		}
	}
	p.pos = close + 1
	return n
}

// isTypeStartTok 判断 token 是否可作为类型起始（受控子集：标识符且非 is 本身）。
func isTypeStartTok(t compiler.Token) bool {
	return t.Kind == compiler.Ident && t.Text != "is" && t.Text != "else"
}

// rawText 拼接 token 区间 [from,to) 的原始文本（含 trivia），用于保留 lead/tail 排版。
func rawText(toks []compiler.Token, from, to int) string {
	var b strings.Builder
	for k := from; k < to && k < len(toks); k++ {
		b.WriteString(toks[k].Text)
	}
	return b.String()
}

// classifyLeaf 按 token 类别返回叶子节点类型（printer 只看 Text，类别便于结构断言）。
func classifyLeaf(t compiler.Token) NodeKind {
	if isTrivia(t) {
		return NTrivia
	}
	switch t.Kind {
	case compiler.Ident:
		return NIdent
	case compiler.Number, compiler.String, compiler.Rune, compiler.Template:
		return NLit
	}
	return NPunct
}

// tryParseGuardCond 尝试把 if 的条件解析为 is 类型守卫节点。
// 支持形态（与 compiler.typeguard 对齐）：
//   - if x is T { }              普通
//   - if (x is T) { }            括号
//   - if !(x is T) { }           取反
//   - if lead && x is T { }      前置条件
//   - if x is T && tail { }      尾部条件
//
// 不支持 || 守卫（编译器亦不转换）。命中时返回 NTypeGuard 并把 pos 推进到 then 块
// 的 '{'（条件 token 全部作为叶子挂进节点，printer 无损）；否则返回 nil 回退。
func (p *parser) tryParseGuardCond() *Node {
	start := p.pos
	toks := p.toks
	// 收集到顶层 '{' 为止的显著 token 下标，并记录 brace。
	sigs := make([]int, 0, 8)
	brace := -1
	depth := 0
	for k := start; k < len(toks); k++ {
		t := toks[k]
		if t.Kind == compiler.EOF {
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
		if toks[si].Kind == compiler.Ident && toks[si].Text == "is" &&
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
		if toks[sigs[i]].Kind == compiler.Ident {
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
		if t.Kind == compiler.EOF {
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
	if toks[sig[i]].Kind == compiler.Ident && toks[sig[i]].Text == "var" {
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
		if tt.Kind == compiler.Ident && tt.Text != "" {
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

	// 语句结束位置：rhsFrom 之后到换行/`}`/EOF（不含 trivia 尾部换行）。
	end := k
	for end < len(toks) && toks[end].Kind != compiler.EOF && toks[end].Text != "\n" && toks[end].Text != "}" {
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
	if !p.atEnd() && p.cur().Kind == compiler.Ident {
		idx := p.pos
		id := Leaf(NIdent, p.cur(), idx)
		id.Name = p.cur().Text
		n.Add(id)
		n.Name = p.cur().Text
		p.pos++
	}
	p.eatTrivia(n)
	// 可选底层类型（int / string）
	if !p.atEnd() && p.cur().Kind == compiler.Ident && (p.cur().Text == "int" || p.cur().Text == "string") {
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
			if p.cur().Kind == compiler.Ident {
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
	// 从 '{' 起加到匹配 '}'。
	depth := 0
	for ; k < len(toks); k++ {
		t := toks[k]
		if t.Kind == compiler.EOF {
			break
		}
		n.Add(Leaf(classifyLeaf(t), t, k))
		switch t.Text {
		case "{":
			depth++
		case "}":
			depth--
			if depth == 0 {
				k++
				goto done
			}
		}
	}
done:
	if depth != 0 {
		p.pos = start
		return nil
	}
	p.pos = k
	return n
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
	if bodyFrom >= len(toks) || toks[bodyFrom].Kind == compiler.EOF {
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
	for k := arrowIdx; k < bodyEnd && k < len(toks); k++ {
		n.Add(Leaf(classifyLeaf(toks[k]), toks[k], k))
	}
	n.LambdaParams = params

	// body 原文（显著 token 拼接，推断用）。
	var bodyText strings.Builder
	for k := bodyFrom; k < bodyEnd; k++ {
		if isTrivia(toks[k]) || toks[k].Kind == compiler.EOF {
			continue
		}
		bodyText.WriteString(toks[k].Text)
	}
	n.LambdaBody = bodyText.String()

	// block body：body 首 token 是 '{' 且非对象字面量（{ x: a } 形态保留为返回值）。
	if toks[bodyFrom].Text == "{" && !lambdaIsObjectLiteralBody(toks, bodyFrom, bodyEnd) {
		n.LambdaBlock = true
	}
	p.pos = bodyEnd
	return n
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
func lambdaBodyEndIdx(toks []compiler.Token, start int) int {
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
		if t.Kind == compiler.Space || t.Kind == compiler.Comment {
			continue
		}
		if t.Kind == compiler.Newline {
			if depth == 0 && !lambdaContinuesAfter(lastSig, toks) {
				return i
			}
			continue
		}
		if t.Kind == compiler.EOF {
			return i
		}
		lastSig = i
	}
	return len(toks)
}

// lambdaContinuesAfter 判断换行前最后有效 token 是否表示表达式未完结（续行）。
func lambdaContinuesAfter(lastSig int, toks []compiler.Token) bool {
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
func lambdaIsObjectLiteralBody(toks []compiler.Token, from, to int) bool {
	if from >= to || toks[from].Text != "{" {
		return false
	}
	// 首个显著 token 应为 Ident 且后跟 ':'。
	i := from + 1
	for i < to && isTrivia(toks[i]) {
		i++
	}
	if i >= to || toks[i].Kind != compiler.Ident {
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
			if depth == 0 && t.Kind == compiler.Operator {
				return true
			}
		}
		if t.Kind == compiler.EOF {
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
			if depth == 0 && t.Kind == compiler.Operator {
				arrow = i
			}
		}
		if arrow >= 0 || t.Kind == compiler.EOF {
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
	if bodyFrom >= len(toks) || toks[bodyFrom].Kind == compiler.EOF {
		return nil
	}
	bodyEnd := lambdaBodyEndIdx(toks, bodyFrom)

	n := &Node{Kind: NLambda, From: start, To: bodyEnd}
	for k := start; k < bodyEnd && k < len(toks); k++ {
		n.Add(Leaf(classifyLeaf(toks[k]), toks[k], k))
	}
	n.LambdaParams = params
	var bodyText strings.Builder
	for k := bodyFrom; k < bodyEnd; k++ {
		if isTrivia(toks[k]) || toks[k].Kind == compiler.EOF {
			continue
		}
		bodyText.WriteString(toks[k].Text)
	}
	n.LambdaBody = bodyText.String()
	if toks[bodyFrom].Text == "{" && !lambdaIsObjectLiteralBody(toks, bodyFrom, bodyEnd) {
		n.LambdaBlock = true
	}
	p.pos = bodyEnd
	return n
}

// lambdaParamsFromTokenRange 从 token 区间按逗号分段提取 lambda 参数语义。
func lambdaParamsFromTokenRange(toks []compiler.Token, from, to int) []LambdaParamInfo {
	segments := make([][]*Node, 1)
	for i := from; i < to; i++ {
		t := toks[i]
		if isTrivia(t) {
			continue
		}
		// 跳过参数区包裹括号 `()`：parseParenLambda 从 '(' 起调用时，区间首/尾
		// 是参数区自己的括号，不是参数名（否则空参数 `()` 会解析出一个名为 '(' 的参数）。
		if t.Kind == compiler.Operator && (t.Text == "(" || t.Text == ")") {
			continue
		}
		if t.Kind == compiler.Operator && t.Text == "," {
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
