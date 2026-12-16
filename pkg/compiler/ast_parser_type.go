// ast_parser_type.go —— 括号、类型表达式与类型 atom 解析。
// 从原 parser.go 按职能边界机械切分，函数体逐字不变。

package compiler

import (
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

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
		if depth == 1 && (t.Text == "(" || t.Kind == syntaxapi.Ident) && p.parenHasTopArrow(idx) {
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
		// 参数默认值 `name Type = expr`：把 `=` 后的表达式建成完整子树，
		// 使 ParamView.Default 天然指向整棵表达式。原先逐叶散落时 emit 只能靠
		// 跨逗号/括号的深度扫描拼回文本（markParamDefaultDrop），纯属建树欠债。
		// 与 parseVar 的 `= expr` 处理对齐；parseExpr 在顶层 ',' / ')' 处自然停，
		// trivia 留回主循环挂接，Print(Parse(src)) 恒等仍成立。
		if depth == 1 && t.Text == "=" {
			p.eatText(n, "=", NPunct)
			p.eatTrivia(n)
			if !p.atEnd() && !isTrivia(p.cur()) && p.cur().Kind != syntaxapi.EOF &&
				p.cur().Text != "," && p.cur().Text != ")" {
				n.Add(p.parseExpr(0))
			}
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
		if depth == 1 && t.Kind == syntaxapi.Ident {
			// 索引取值 + 二元运算符（如 `arg1[0] | arg1[1]`）是值表达式，不是
			// 数组/切片类型：数组类型 `[N]T`/`[]T` 的 ']' 后必跟类型元素，不会
			// 紧跟二元运算符。若误走类型解析，'arg1[0]' 会被当类型原子、'|' 被当
			// union 分隔符，生成 `any` 而非位或（cmd/link dwarf.go 等真实代码踩中）。
			if p.identIndexThenBinary(idx) {
				n.Add(p.parseExpr(0))
				continue
			}
			// 操作数位置 + 二元运算符也是值表达式，不是 union 类型：
			// 标识符紧邻左括号/逗号/运算符（即它是表达式的操作数，如
			// `&^ q | (s-low)`、`(a|b)`、`x + y*2`）时，其后的 '|' 是位或，
			// 不是 union 分隔符。若此处走 parseType，'q|(s-low)' 被建成 NUnion
			// 并 emit 成 `any`，生成非法 Go（fasthttp/swar.go 的 SWAR 位运算踩中）。
			// 关键：union guard 参数 `x int|string` 中 'int' 前面是参数名 'x'
			// （Ident），不满足操作数前置条件，仍走 parseType 建 union，守卫不受影响。
			if p.identOperandThenBinary(idx) {
				n.Add(p.parseExpr(0))
				continue
			}
			n.Add(p.parseTypeSafe())
			continue
		}
		// 切片类型 []T 在括号内（如参数 xs []int）：'[' 后紧跟 ']' 时按类型解析。
		if depth == 1 && t.Text == "[" {
			j := idx + 1
			for j < len(p.toks) && isTrivia(p.toks[j]) {
				j++
			}
			if j < len(p.toks) && p.toks[j].Text == "]" {
				n.Add(p.parseTypeSafe())
				continue
			}
		}
		// 指针类型 *T 在括号内（如参数 v *int | *string）：按类型解析（含联合）。
		if depth == 1 && t.Text == "*" {
			n.Add(p.parseTypeSafe())
			continue
		}
		// 逗号/其他标点作为叶
		n.Add(Leaf(NPunct, t, idx))
		p.pos++
	}
	return n
}

// keywordBraceAhead 判断 pos 处的 struct/interface 关键字之后（跳过 trivia）是否
// 紧跟 '{'。Go 在关键字后不插入分号，因此 `interface {`、`struct\n{` 都是合法的
// 匿名类型写法；此前只检查紧邻 token，导致带空格/换行的匿名接口/结构体类型解析失败。
func (p *parser) keywordBraceAhead(pos int) bool {
	j := pos + 1
	for j < len(p.toks) && isTrivia(p.toks[j]) {
		j++
	}
	return j < len(p.toks) && p.toks[j].Text == "{"
}

// identIndexThenBinary 判断从 from 处的标识符开始，是否为「索引取值后紧跟二元
// 运算符」的值表达式形态，例如 arg1[0] | arg1[1]、xs[i] + y。
// 用于 parseParenGroup 区分值表达式与数组/切片类型：类型 [N]T / []T 的 ']' 后
// 必跟类型元素（标识符/*/[/map 等），不会是二元运算符。
func (p *parser) identIndexThenBinary(from int) bool {
	j := from
	if j >= len(p.toks) || p.toks[j].Kind != syntaxapi.Ident {
		return false
	}
	j++ // 越过标识符
	for j < len(p.toks) && isTrivia(p.toks[j]) {
		j++
	}
	if j >= len(p.toks) || p.toks[j].Text != "[" {
		return false
	}
	close := p.matchDelimAt(j, "[", "]")
	if close < 0 {
		return false
	}
	k := close + 1
	for k < len(p.toks) && isTrivia(p.toks[k]) {
		k++
	}
	if k >= len(p.toks) {
		return false
	}
	_, isBinary := binaryPrec(p.toks[k].Text)
	return isBinary
}

// identOperandThenBinary 判断 from 处的标识符是否处于「运算符操作数」位置且其后
// 紧跟二元运算符。典型：`&^ q | (s-low)`、`+ x * 2`、`(a|b)` 里的 q/x/a——
// 它们紧邻一个运算符或左括号，是值表达式的操作数，其后的 '|' 是位或而非 union
// 分隔符。与之相对，union guard 参数 `x int|string` 中 'int' 前面是参数名（Ident），
// 不属于操作数位置，继续走 parseType 建 union，守卫语义不受影响。
//
// 这是 identIndexThenBinary（只覆盖「索引后跟二元」）的补充：后者无法覆盖
// 「裸标识符操作数后跟二元」这类位运算（fasthttp/swar.go 的 SWAR 表达式踩中）。
func (p *parser) identOperandThenBinary(from int) bool {
	if from >= len(p.toks) || p.toks[from].Kind != syntaxapi.Ident {
		return false
	}
	// 前一个非 trivia token：必须是运算符 / '(' / ',' / return 等，
	// 表明当前标识符是表达式操作数而非「参数名 类型」里的类型起始。
	j := from - 1
	for j >= 0 && isTrivia(p.toks[j]) {
		j--
	}
	if j >= 0 {
		prev := p.toks[j]
		// 前面是标识符/字面量/右括号/右方括号 → 更像类型位置（如 `x int|string`
		// 中 int 前面是参数名 x），不在此处判定为操作数。
		switch prev.Kind {
		case syntaxapi.Ident, syntaxapi.Number, syntaxapi.String, syntaxapi.Rune, syntaxapi.Template:
			return false
		}
		if prev.Text == ")" || prev.Text == "]" || prev.Text == "}" {
			return false
		}
		// 前面是 return 关键字时，return 后的标识符是值表达式操作数。
		// （其余运算符/'('/','/':' 等均视为操作数位置，继续判断后置二元运算符。）
	}
	// 后面（跳 trivia）紧跟 '|' 才算。只针对 '|'：union 类型唯一的分隔符就是
	// '|'，本函数只为阻止值表达式里的位或被误建成 union。不能用任意二元运算符——
	// '*'/'&' 在 receiver/参数 `t *T` 里是一元指针类型标记，若当二元会破坏
	// receiver AST（TestReceiverTypeNameOfProjection 等踩中）。
	k := from + 1
	for k < len(p.toks) && isTrivia(p.toks[k]) {
		k++
	}
	if k >= len(p.toks) {
		return false
	}
	return p.toks[k].Text == "|"
}

// parseTypeSafe 是 parseType 的防御包装：畸形输入（如未闭合的 func(A|func(A|...）
// 可能让 parseType↔parseParenGroup 相互递归而 pos 不推进，导致栈溢出。
// 若一次 parseType 调用未消费任何 token，则强制消费当前 token 作为叶子返回，
// 保证递归单调推进（Print 无损）。合法输入每轮必推进，故不受影响。
func (p *parser) parseTypeSafe() *Node {
	before := p.pos
	n := p.parseType()
	if p.pos <= before && !p.atEnd() {
		// 未推进：吃一个 token 当叶子，打破递归环。
		t := p.cur()
		p.pos++
		if n == nil {
			n = Leaf(classifyTok(t), t, before)
		} else {
			n.Add(Leaf(classifyTok(t), t, before))
		}
	}
	return n
}

// parseType 解析类型（标识符 / 复合类型 / A|B|C 联合类型）。
//
// 联合检测对齐 syntax.unionSpan + typeEnd：先用 token 级 typeEnd 消费一个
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
		case syntaxapi.Ident:
			k = NIdent
		case syntaxapi.String, syntaxapi.Number, syntaxapi.Rune, syntaxapi.Template:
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

// isTypeStartTok 判断 token 是否可能是类型起始（对齐 syntax.isTypeStartTok）。
func (p *parser) isTypeStartTok(t syntaxapi.Token) bool {
	if t.Kind == syntaxapi.Operator {
		switch t.Text {
		case "*", "[", "<-", "(":
			return true
		}
		return false
	}
	if t.Kind != syntaxapi.Ident {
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
// 复刻 syntax.typeEnd 的复合类型边界识别。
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
				// 未闭合 '('：matchDelimAt 返回 -1，close+1 会是 0 导致 pos 倒退，
				// 进而 parseType↔parseParenGroup 死循环/栈溢出。只消费 func 与 '('，
				// 保证位置单调前进（畸形输入不求语义正确，只求不倒退、不崩溃）。
				return j + 1
			}
			r := close + 1
			for r < len(p.toks) && isTrivia(p.toks[r]) {
				r++
			}
			if r < len(p.toks) && p.toks[r].Text == "{" {
				return close + 1 // 函数类型无结果，body 是字面量
			}
			if r < len(p.toks) && p.toks[r].Text == "(" {
				res := p.matchDelimAt(r, "(", ")")
				if res <= r { // 未闭合：防止 -1+1=0 倒退
					return r + 1
				}
				return res + 1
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
		if end+1 < len(p.toks) && p.toks[end].Text == "." && p.toks[end+1].Kind == syntaxapi.Ident {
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

// matchDelim 委托 syntaxapi.MatchDelim 的底层原语权威；parser.matchDelimAt 在其上
// 叠加缓存（本函数两侧逐字等价，合并后消除重复的括号配对算法）。
func matchDelim(toks []syntaxapi.Token, open int, l, r string) int {
	return syntaxapi.MatchDelim(toks, open, l, r)
}

// matchDelimAt 在 p.toks 上找 open 处 l 的配对 r 下标。首次计算记入 delimCache，
// 后续同 (open,l,r) 查询 O(1)（AST 第五轮 P3：避免每次从头 depth 扫描）。
func (p *parser) matchDelimAt(open int, l, r string) int {
	key := delimCacheKey{open: open, left: l, right: r}
	if p.delimCache != nil {
		if v, ok := p.delimCache[key]; ok {
			return v
		}
	}
	v := matchDelim(p.toks, open, l, r)
	if p.delimCache == nil {
		p.delimCache = make(map[delimCacheKey]int, 8)
	}
	p.delimCache[key] = v
	return v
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
		// 参数 ')' 后只吃行内空白，不吃换行：否则 `var f func()\npub func G()`
		// 的换行被吞后，下一行的 pub（Ident）会被误当成函数类型的结果类型，
		// 导致 pub func 声明被吸进 var 节点、pub 残留成非法 Go。
		p.eatTriviaInline(ft)
		// 结果：到类型边界为止的类型 token。
		if !p.atEnd() && p.isTypeStart(p.cur()) {
			ft.Add(p.parseTypeAtom())
		} else if !p.atEnd() && p.cur().Text == "(" {
			ft.Add(p.parseResultList())
		}
		return ft
	}
	// 匿名 struct 类型 struct{ fields }：建成 NStructType（区别于 type struct 声明 NType）。
	// struct 在词法层是 Ident；后面（可跨 trivia）是 '{' 才是匿名类型，否则是名为
	// struct 的变量场景（极少）。关键字后不插分号，`struct {` / `struct\n{` 均合法。
	if !p.atEnd() && p.cur().Text == "struct" && p.keywordBraceAhead(p.pos) {
		st := &Node{Kind: NStructType}
		p.eatText(st, "struct", NKeyword)
		p.eatTrivia(st)
		if !p.atEnd() && p.cur().Text == "{" {
			st.Add(p.parseStructBody())
		}
		return st
	}
	// 匿名 interface 类型 interface{ methods }：建成 NInterfaceType。
	if !p.atEnd() && p.cur().Text == "interface" && p.keywordBraceAhead(p.pos) {
		it := &Node{Kind: NInterfaceType}
		p.eatText(it, "interface", NKeyword)
		p.eatTrivia(it)
		if !p.atEnd() && p.cur().Text == "{" {
			it.Add(p.parseInterfaceBody())
		}
		return it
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
		if p.cur().Text == "." && p.pos+1 < len(p.toks) && p.toks[p.pos+1].Kind == syntaxapi.Ident {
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
