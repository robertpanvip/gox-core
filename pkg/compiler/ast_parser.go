package compiler

import (
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// parser 把 syntaxapi.Lexer 产出的 token 流解析成语法树。
// 关键：所有 token（含 Space/Newline/Comment trivia）都会作为叶节点挂进树，
// 保证 printer 能无损还原源码格式——这是字节对拍的基础。
type parser struct {
	toks []syntaxapi.Token
	pos  int

	// delimCache 惰性缓存括号匹配位置（AST 第五轮 P3）：matchDelimAt 首次算出
	// open 处括号对后记入，后续同位置查询 O(1)，避免每次从头 depth 扫描。
	// 键区分 (open, left, right)，nil 时按需创建；parser 为单文件单次解析，无并发写。
	delimCache map[delimCacheKey]int

	// noNamedComposite 在 if 条件表达式解析期间置位：if 条件末尾的 '{' 必是
	// then-block 起始，不是具名复合字面量 `T{...}` 的开头。禁用后 `if true {`
	// 不会再被误判成 `true{...}` 而吞掉整个 body（body 内的 JSX 因此能走
	// NJsx→emitJsx 降级，而不是作为普通叶子原样残留）。
	noNamedComposite bool
}

// Parse 从 GX 源码构建语法树。复用 syntax 的 Lexer，保证词法层一致。
// 建树后立刻做一次强类型视图投影 + 名字解析（AST 只读，二者一次投影永不失效）。
//
// 兼容包装：等价于 ParseContext(src).Root。需要与 AstAnalysis / Emitter / Diagnose
// 共享同一 Resolver 的消费者应改用 ParseContext（见 frontend_context.go）。
func Parse(src string) *Node {
	return ParseContext(src).Root
}

// parseFile 解析 package、import 和顶层声明。
func (p *parser) parseFile() *Node {
	f := &Node{Kind: NFile}
	// EOF 不挂进树（printer 不输出），但保留其位置信息用于区间闭合。
	for p.pos < len(p.toks) && p.toks[p.pos].Kind == syntaxapi.EOF {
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
	case t.Kind == syntaxapi.Ident && t.Text == "package":
		return p.parsePackage()
	case t.Kind == syntaxapi.Ident && t.Text == "import":
		return p.parseImport()
	case t.Kind == syntaxapi.Ident && t.Text == "pub":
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
		if !p.atEnd() && p.cur().Kind == syntaxapi.Ident {
			switch p.cur().Text {
			case "func":
				decl = p.parseFunc()
			case "var", "sig", "let":
				decl = p.parseVar()
			case "type":
				decl = p.parseTypeDecl()
			case "enum":
				decl = p.parseEnum()
			case "const":
				decl = p.parseConst()
			}
		}
		if decl == nil {
			// pub 后没有可识别声明：pub 与其后 trivia 一起透传。
			// 不能只返回 prefix——收集到的空格/换行必须挂回树，否则 round-trip 有损。
			if len(trivia) == 0 {
				return prefix
			}
			wrap := &Node{Kind: NKeyword}
			wrap.Add(prefix)
			for _, tv := range trivia {
				wrap.Add(tv)
			}
			return wrap
		}
		decl.IsPub = true
		// pub var (...) 分组：pub 前缀在外层 NVar 上，buildNameCase 读的是每个
		// 子 NVar（Bind.Decl）的 IsPub，故把 pub 传播到分组内各子变量声明，
		// 否则 a/b 不映射为 A/B（自检「pub var group」失败）。
		if decl.Kind == NVar {
			for _, ch := range decl.Children {
				if ch.Kind == NVar {
					ch.IsPub = true
				}
			}
		}
		// 把 pub 前缀与其后 trivia 插到声明 Children 最前
		all := make([]*Node, 0, len(trivia)+1+len(decl.Children))
		all = append(all, prefix)
		all = append(all, trivia...)
		all = append(all, decl.Children...)
		decl.Children = all
		return decl
	case t.Kind == syntaxapi.Ident && (t.Text == "var" || t.Text == "sig" || t.Text == "let"):
		return p.parseVar()
	case t.Kind == syntaxapi.Ident && t.Text == "func":
		return p.parseFunc()
	case t.Kind == syntaxapi.Ident && t.Text == "type":
		return p.parseTypeDecl()
	case t.Kind == syntaxapi.Ident && t.Text == "enum":
		return p.parseEnum()
	case t.Kind == syntaxapi.Ident && t.Text == "const":
		return p.parseConst()
	}

	// 未知顶层 token：单列成 punct/keyword 叶，保守透传（切片不覆盖的语法）。
	p.pos++
	k := NPunct
	if t.Kind == syntaxapi.Ident {
		k = NKeyword
	}
	return Leaf(k, t, idx)
}

// delimCacheKey 是括号匹配缓存的键：起点下标 + 左右括号文本。
type delimCacheKey struct {
	open        int
	left, right string
}

// isTrivia 委托 syntaxapi.IsTrivia 的底层原语权威，避免 trivia 规则在 Compiler 侧
// 与 SyntaxAPI 侧各自维护导致分叉（本判定在 compiler 有 80 处调用）。
func isTrivia(t syntaxapi.Token) bool {
	return syntaxapi.IsTrivia(t)
}

func (p *parser) cur() syntaxapi.Token { return p.toks[p.pos] }
func (p *parser) atEnd() bool          { return p.pos >= len(p.toks) || p.toks[p.pos].Kind == syntaxapi.EOF }

// topLevelDepthStep 是括号深度规则的单一权威：开括号 +1、闭括号 -1、其余 0。
// 开 ( [ { 与闭 ) ] } 统一计入，findTopLevelToken/findAllTopLevelTokens 共用，
// 避免两处深度规则漂移（AST 第五轮 P2-1）。
func topLevelDepthStep(text string) int {
	switch text {
	case "(", "[", "{":
		return 1
	case ")", "]", "}":
		return -1
	}
	return 0
}

// scanTopLevel 在 [start,end) 上按同一深度规则扫描 target，在深度 0 命中时调用
// fn(idx)；fn 返回 false 立即终止扫描。这是顶层分隔符扫描的唯一底层实现：
// 首个命中/存在性查询用提前返回（零分配），收集全部者用追加。
func scanTopLevel(toks []syntaxapi.Token, start, end int, target string, fn func(int) bool) {
	depth := 0
	for i := start; i < end && i < len(toks); i++ {
		text := toks[i].Text
		if text == target && depth == 0 {
			if !fn(i) {
				return
			}
			continue
		}
		depth += topLevelDepthStep(text)
	}
}

// findTopLevelToken 返回 [start,end) 内深度 0 首次出现 target 的下标，未出现 -1。
// 命中即停、零切片分配；hasTopLevelToken 复用它做存在性判断（P2-1，避免为
// 只需首个/存在的查询收集全部命中并分配切片）。
func findTopLevelToken(toks []syntaxapi.Token, start, end int, target string) int {
	found := -1
	scanTopLevel(toks, start, end, target, func(i int) bool {
		found = i
		return false // 首个命中即停
	})
	return found
}

// findAllTopLevelTokens 返回 [start,end) 内每个深度 0 处出现 target 的下标（升序）。
// 仅用于确实需要收集全部位置的场景（case 逗号切分、for 三段式分号）。
func findAllTopLevelTokens(toks []syntaxapi.Token, start, end int, target string) []int {
	var out []int
	scanTopLevel(toks, start, end, target, func(i int) bool {
		out = append(out, i)
		return true
	})
	return out
}

// hasTopLevelToken 判断 token 区间 [start, end) 内是否在括号深度为 0 处出现 target。
// 单一定义委托给 findTopLevelToken（AST 第四轮 4a 抽取，第五轮 P3 收敛为同源）。
func hasTopLevelToken(toks []syntaxapi.Token, start, end int, target string) bool {
	return findTopLevelToken(toks, start, end, target) >= 0
}

// peekReceiverParen 判断当前 p.cur()=='(' 是否是方法 receiver 括号。
// 判据：跳过括号内 trivia 找到 ')'，其后（跳过 trivia）应是一个 Ident（方法名），
// 且该 Ident 之后（跳过 trivia）紧跟 '('（参数列表）。满足即为 receiver。
func (p *parser) peekReceiverParen() bool {
	match := p.matchDelimAt(p.pos, "(", ")")
	if match < 0 {
		return false
	}
	j := match + 1 // 越过 ')'
	for j < len(p.toks) && isTrivia(p.toks[j]) {
		j++
	}
	if j >= len(p.toks) || p.toks[j].Kind != syntaxapi.Ident {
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
	return !p.atEnd() && p.cur().Kind == syntaxapi.Ident && p.cur().Text == s
}

// eatTrivia 消费并挂接 trivia 到节点。
func (p *parser) eatTrivia(n *Node) {
	for !p.atEnd() && isTrivia(p.cur()) {
		idx := p.pos
		n.Add(Leaf(NTrivia, p.cur(), idx))
		p.pos++
	}
}

// eatTriviaInline 只消费行内 trivia（空格/注释），遇到换行即停止。
// var/sig/let 是单语句：名字或类型后若跨行，下一行属于新语句，不能被误续接成
// 当前声明的类型或 `= expr`（如 `sig n\nfunc f(){}` 曾把 func 吞进 NVar，致树建错、
// Print 仍无损却让 emitRule 无法正确降级）。换行由上层作为独立 trivia 挂接，无损。
func (p *parser) eatTriviaInline(n *Node) {
	for !p.atEnd() && isTrivia(p.cur()) && p.cur().Kind != syntaxapi.Newline {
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
	if !p.atEnd() && p.cur().Kind == syntaxapi.Ident {
		idx := p.pos
		id := Leaf(NIdent, p.cur(), idx)
		id.Name = p.cur().Text
		n.Add(id)
		p.pos++
	}
	return n
}

// isImportAlias 判断 token 是否可作为 import 别名：具名标识符（含 `_`）或
// 点导入的 `.`。`.` 在词法层是 Operator、不是 Ident，若不在此识别，点导入
// `. "path"` 的别名会被兜底成独立 punct 叶、路径另起一个 NImport，导致树
// 破碎（facade/emitter 无法从单一 NImport 同时取到别名与路径）。
func isImportAlias(t syntaxapi.Token) bool {
	return t.Kind == syntaxapi.Ident || t.Text == "."
}

// parseImport 解析 `import "path"`、`import alias "path"` 或 `import . "path"`。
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
			before := p.pos
			entry := &Node{Kind: NImport}
			if !p.atEnd() && isImportAlias(p.cur()) {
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
			if !p.atEnd() && p.cur().Kind == syntaxapi.String {
				entry.Add(Leaf(NLit, p.cur(), p.pos))
				p.pos++
			}
			// 前向兼容兜底：点导入 `. "pkg"` 的 '.' 或任何未知 token 既非别名
			// 也非路径，若不推进 p.pos 会无限 Add 空节点直至 OOM。单列成叶透传。
			if p.pos == before {
				entry.Add(Leaf(classifyTok(p.cur()), p.cur(), p.pos))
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
	// 可选别名（含点导入的 `.`）
	if !p.atEnd() && isImportAlias(p.cur()) {
		idx := p.pos
		id := Leaf(NIdent, p.cur(), idx)
		id.Name = p.cur().Text
		n.Add(id)
		p.pos++
		p.eatTrivia(n)
	}
	if !p.atEnd() && p.cur().Kind == syntaxapi.String {
		idx := p.pos
		n.Add(Leaf(NLit, p.cur(), idx))
		p.pos++
	}
	return n
}

// parseTypeDecl 解析 `type Name struct { fields }`。受控子集只支持 struct 类型。
// 类型名作为 NType 的第一个 NIdent 子节点（带 Name），字段名作为 NField 的名字。
