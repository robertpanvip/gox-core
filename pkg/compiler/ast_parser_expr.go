// ast_parser_expr.go —— 表达式 Pratt 解析、一元/调用/索引/字面量。
// 从原 parser.go 按职能边界机械切分，函数体逐字不变。

package compiler

import (
	"strings"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

func (p *parser) parseExpr(minPrec int) *Node {
	left := p.parseUnary()
	for !p.atEnd() {
		// 跳过 trivia 观察运算符，但要保留：先记录位置。
		// 同时记录是否跨越换行（含换行块注释）：Go 自动分号插入规则要求，
		// 若左侧表达式以「可结束语句的 token」收尾，换行即语句边界，不得把
		// 下一行行首的运算符当作本表达式的延续。典型 bug：`g()` 后的 `*n++`
		// 被跨行吞成 `g() * n++`（一元 '*' 误判为二元乘号，n++ 落到表达式位）。
		saved := p.pos
		crossedNewline := false
		for !p.atEnd() && isTrivia(p.cur()) {
			tk := p.cur()
			if tk.Kind == syntaxapi.Newline || (tk.Kind == syntaxapi.Comment && strings.ContainsAny(tk.Text, "\n\r")) {
				crossedNewline = true
			}
			p.pos++
		}
		if p.atEnd() {
			p.pos = saved
			break
		}
		op := p.cur()
		// 箭头 lambda：left 是参数区（单 Ident 或 NParen），'=> ' 之后是 body。
		if op.Text == "=>" && op.Kind == syntaxapi.Operator {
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
		// Go 自动分号插入：若跳过 trivia 时跨越了换行，且换行前的左表达式
		// 以可结束语句的 token 收尾，则该运算符属于下一行，不在本表达式内。
		// 回退到 saved（换行前），让 parseBlock 从下一行开启新语句。
		if crossedNewline && leftEndsStatement(p.toks, saved) {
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

// operatorInfo 是运算符的单一定义。一个运算符可同时属于多类（如 & 既是一元取地址
// 又是二元按位与，- + * ^ 同理），故用布尔标记而非互斥枚举。
// binaryPrec/isUnaryOp/isAssignOp 全部查此表，避免三处规则漂移（AST 第一轮整改）。
type operatorInfo struct {
	prec   int  // 二元优先级，0 表示非二元
	unary  bool // 可作一元运算符
	binary bool // 可作二元运算符
	assign bool // 可作赋值运算符
}

// operatorTable 覆盖 Go 全部一元/二元/复合赋值运算符。优先级与 Go 规范一致：
// 5 = * / % << >> & &^；4 = + - | ^；3 = 比较；2 = &&；1 = ||。
var operatorTable = map[string]operatorInfo{
	// 逻辑 / 比较（仅二元）
	"||": {1, false, true, false}, "&&": {2, false, true, false},
	"==": {3, false, true, false}, "!=": {3, false, true, false},
	"<": {3, false, true, false}, ">": {3, false, true, false},
	"<=": {3, false, true, false}, ">=": {3, false, true, false},
	// 加减与位或/异或（二元，优先级 4）；+ - ^ 同时是一元
	"+": {4, true, true, false}, "-": {4, true, true, false},
	"|": {4, false, true, false}, "^": {4, true, true, false},
	// 乘除与位移/位与（二元，优先级 5）；* & 同时是一元
	"*": {5, true, true, false}, "/": {5, false, true, false}, "%": {5, false, true, false},
	"<<": {5, false, true, false}, ">>": {5, false, true, false},
	"&": {5, true, true, false}, "&^": {5, false, true, false},
	// 仅一元
	"!": {0, true, false, false}, "<-": {0, true, false, false},
	// 赋值
	"=": {0, false, false, true}, ":=": {0, false, false, true},
	"+=": {0, false, false, true}, "-=": {0, false, false, true},
	"*=": {0, false, false, true}, "/=": {0, false, false, true}, "%=": {0, false, false, true},
	"&=": {0, false, false, true}, "|=": {0, false, false, true}, "^=": {0, false, false, true},
	"<<=": {0, false, false, true}, ">>=": {0, false, false, true}, "&^=": {0, false, false, true},
}

func binaryPrec(s string) (int, bool) {
	info, ok := operatorTable[s]
	if !ok || !info.binary || info.prec == 0 {
		return 0, false
	}
	return info.prec, true
}

// leftEndsStatement 判断从下标 end（不含）往前最近的非 trivia token 是否是
// Go 自动分号插入的触发 token。Go 规范：行尾若是标识符、字面量、break/
// continue/fallthrough/return、或 ++ -- ) ] }，换行处插入分号。
// 用于 parseExpr 跨越换行观察二元运算符时判定「运算符属于下一行」。
func leftEndsStatement(toks []syntaxapi.Token, end int) bool {
	for i := end - 1; i >= 0; i-- {
		t := toks[i]
		if isTrivia(t) {
			continue
		}
		switch t.Kind {
		case syntaxapi.Ident, syntaxapi.Number, syntaxapi.String, syntaxapi.Rune, syntaxapi.Template, syntaxapi.JSX:
			return true
		}
		switch t.Text {
		case ")", "]", "}", "++", "--":
			return true
		case "break", "continue", "fallthrough", "return":
			return true
		}
		return false
	}
	return false
}

// parseUnary 解析一元运算与 primary 及后缀（调用、选择器、索引、类型断言、++ --）。
// 后缀 ++/-- 在此层【统一、最外层一次】识别，而非 parsePrimary 内：这样 *p++ 会
// 建成 NIncDec(操作数=NUnary("*p"))，与 Go「后缀优先于一元前缀」一致，而不是
// 被误建成 NUnary("*", NIncDec(p++))（AST 第七轮 P2）。
func (p *parser) parseUnary() *Node {
	n := p.parseUnaryNoIncDec()
	if inc, ok := p.tryParseIncDec(n); ok {
		return inc
	}
	return n
}

// parseUnaryNoIncDec 解析 primary + 前缀一元运算，不处理后缀 ++/--。
// 递归调用自身而非 parseUnary，确保 ++/-- 只由最外层 parseUnary 消费一次，
// 不会被内层递归提前挂到前缀操作数上。
func (p *parser) parseUnaryNoIncDec() *Node {
	// 前缀一元运算符：- ! + & * <-（<- 是 channel 接收）。独立 NUnary 节点，
	// 内部叶子沿用原 token：运算符 NPunct + 操作数，顺序/From 不变。
	if !p.atEnd() {
		t := p.cur()
		if t.Kind == syntaxapi.Operator && isUnaryOp(t.Text) {
			idx := p.pos
			n := &Node{Kind: NUnary, Name: t.Text} // Name 存运算符，便于视图/lower 读取
			n.Add(Leaf(NPunct, t, idx))
			p.pos++
			p.eatTrivia(n)
			n.Add(p.parseUnaryNoIncDec())
			return n
		}
	}
	return p.parsePrimary()
}

// tryParseIncDec 尝试把 base 包成 NIncDec（++/--）。
// 允许跨越行内 trivia（空格、不含换行的块注释），遇换行停止（Go 自动分号插入）；
// 含换行的块注释同样视为换行边界停止。命中时消费中间 trivia 与运算符叶并全部
// 挂进 NIncDec（保证 Token 唯一归属、Print 无损）；未命中则不消费任何 token。
func (p *parser) tryParseIncDec(base *Node) (*Node, bool) {
	if !isIncDecOperand(base) {
		return base, false
	}
	j := p.pos
	var between []int
	for j < len(p.toks) {
		tk := p.toks[j]
		if tk.Kind == syntaxapi.Space {
			between = append(between, j)
			j++
			continue
		}
		if tk.Kind == syntaxapi.Comment {
			// 块注释内含换行 → 按换行处理，++/-- 不再属于本语句（分号插入）。
			if strings.ContainsAny(tk.Text, "\n\r") {
				return base, false
			}
			between = append(between, j)
			j++
			continue
		}
		break
	}
	if j >= len(p.toks) {
		return base, false
	}
	tk := p.toks[j]
	if tk.Kind != syntaxapi.Operator || (tk.Text != "++" && tk.Text != "--") {
		return base, false
	}
	n := &Node{Kind: NIncDec, Name: tk.Text}
	n.Add(base)
	for _, ti := range between {
		n.Add(Leaf(NTrivia, p.toks[ti], ti))
	}
	n.Add(Leaf(NPunct, tk, j))
	p.pos = j + 1
	return n, true
}

func isUnaryOp(s string) bool {
	info, ok := operatorTable[s]
	return ok && info.unary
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
	case syntaxapi.JSX:
		// JSX 整块单 token → NJsx 薄包装（叶子文本/From 不变，round-trip 无损）。
		base = Leaf(NJsx, t, idx)
		// 旁挂结构化视图（不进 Children，不影响无损打印），供 emit 生成 scene opcode。
		base.JsxInfo = parseJsxTree(t.Text)
		p.pos++
	case syntaxapi.Ident:
		// 函数字面量 `func(...) {...}`：只有 func 后紧跟 '(' 才是字面量；
		// `func(v int|string){}`（union guard）也走此路径，parseFuncLit 内部用
		// parseParenGroup 保留参数类型结构，不破坏 union 节点。
		if t.Text == "func" && !p.atEnd() && p.toks[p.pos+1].Text == "(" {
			base = p.parseFuncLit()
		} else if t.Text == "map" && !p.atEnd() && p.toks[p.pos+1].Text == "[" {
			// map[K]V{...} 复合字面量：整块建成 NCompositeLit（否则会拆成 NIndex+散叶）。
			if comp := p.tryParseMapCompositeLit(); comp != nil {
				base = comp
			} else {
				base = Leaf(NIdent, t, idx)
				base.Name = t.Text
				p.pos++
			}
		} else if (t.Text == "struct" || t.Text == "interface") && p.keywordBraceAhead(p.pos) {
			// 匿名 struct/interface 复合字面量 `struct{...}{...}`：
			// 先用 parseTypeAtom 建成 NStructType/NInterfaceType，若其后紧跟 '{' 则包成 NCompositeLit。
			// 关键字与 '{' 之间允许 trivia（空格/换行/注释）：`struct {`（带空格）在
			// 函数实参 `f(struct { A int }{...})` 里此前因只看 p.pos+1 恰为空格而漏判，
			// 被当成名为 struct 的普通标识符，类型体与值体拆成两个 compositelit，
			// emit 阶段把实参期望类型重复注入，生成 `}struct{ A int }{...}` 非法 Go。
			typeNode := p.parseTypeAtom()
			if comp := p.finishCompositeFromType(typeNode); comp != nil {
				base = comp
			} else {
				base = typeNode
			}
		} else {
			// 具名复合字面量 `T{...}` / `pkg.T{...}`：整块建成 NCompositeLit，
			// 否则 `t := T{}` 的右值会被拆成裸 NIdent{T} + 空 NBlock，短声明推不出类型。
			if comp := p.tryParseNamedCompositeLit(); comp != nil {
				base = comp
			} else {
				base = Leaf(NIdent, t, idx)
				base.Name = t.Text
				p.pos++
			}
		}
	case syntaxapi.Number, syntaxapi.String, syntaxapi.Rune, syntaxapi.Template:
		base = Leaf(NLit, t, idx)
		p.pos++
	case syntaxapi.Operator:
		if t.Text == "(" {
			base = p.parseParenGroup()
		} else if t.Text == "[" {
			if comp := p.tryParseCompositeLit(); comp != nil {
				base = comp
			} else {
				base = Leaf(NPunct, t, idx)
				p.pos++
			}
		} else if t.Text == "{" {
			// 表达式位置的匿名对象字面量 `{ field: value, ... }`：整块建成 NCompositeLit
			// （IsAnonObjectLit 标记，无类型前缀），叶子保序无损。期望类型在建树阶段
			// 由 InferTypes 从上下文旁挂，emit 只读旁挂信息，不再偷看 token。
			// 语句块 { ... } 由 parseBlock 处理，不走 parsePrimary，故不冲突。
			if obj := p.tryParseObjectLit(); obj != nil {
				base = obj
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

	// 后缀：调用 () / 选择器 . / 类型断言 .(T) / 索引 [i] / 切片 [lo:hi]。
	// 自增 ++ / 自减 -- 已上移到最外层 parseUnary 统一识别（见 tryParseIncDec），
	// 以便 *p++ 正确建成 (*p)++ 而非 *(p++)，并允许跨越行内 trivia。
	for !p.atEnd() {
		t2 := p.cur()
		if t2.Kind == syntaxapi.Space || t2.Kind == syntaxapi.Newline || t2.Kind == syntaxapi.Comment {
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
			// Go 在 '.' 后不插入分号，因此 v.\n Field、v. /*c*/ Field 都是合法 selector。
			// 先跨过 '.' 与下一 token 之间的 trivia（空格/换行/注释）再判定形态，
			// 并把这些 trivia 挂进节点，保持 Print(Parse(src)) == src 无损。
			dotIdx := p.pos
			j := dotIdx + 1
			for j < len(p.toks) && isTrivia(p.toks[j]) {
				j++
			}
			nextIs := func(text string) bool {
				return j < len(p.toks) && p.toks[j].Text == text
			}
			// 类型断言 x.(T)：'.'（跨 trivia）后是 '('。
			if nextIs("(") {
				base = p.parseTypeAssert(base)
				continue
			}
			di := dotIdx
			dot := Leaf(NPunct, t2, di)
			p.pos++
			n := &Node{Kind: NSelector}
			n.Add(base)
			n.Add(dot)
			// 消费 '.' 与字段名之间的 trivia 并挂到 n。
			for !p.atEnd() && isTrivia(p.cur()) {
				n.Add(Leaf(NTrivia, p.cur(), p.pos))
				p.pos++
			}
			if !p.atEnd() && p.cur().Kind == syntaxapi.Ident {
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

// isIncDecOperand 判断表达式节点是否可作为 ++/-- 的左值操作数：
// 标识符、选择器 a.b、索引 a[i]、括号表达式 (a)、指针解引用 *p（NUnary Name="*"）。
// 字面量/调用/普通一元（-p、!p 等）/二元等不可自增。
func isIncDecOperand(n *Node) bool {
	if n == nil {
		return false
	}
	switch n.Kind {
	case NIdent, NSelector, NIndex, NParen:
		return true
	case NUnary:
		// 仅指针解引用 *p 可寻址；-p / !p / &p 等非地址值不可自增。
		return n.Name == "*"
	}
	return false
}

// parseFuncLit 解析函数签名 `func(params) results`，并按有无 body 分派：
//   - 签名后紧跟 '{'（函数体）→ 函数字面量 NFuncLit，消费 body；
//   - 否则（如 make([]func() *T, n) 的元素类型）→ 函数类型 NFuncType，不消费 body。
//
// 关键：结果类型必须【精确解析一个类型】，不能逐叶吞到下一个 '{'。否则
// `make([]func() *T, n)` 里的函数类型会越过 ',' 把后续语句的 '{' 当成自己的
// body，导致块不闭合、吞掉整个文件（如 widgets/nav.gx 的 Segmented 被吞）。
// 叶子顺序不变，round-trip 无损。
func (p *parser) parseFuncLit() *Node {
	n := &Node{Kind: NFuncLit}
	p.eatText(n, "func", NKeyword)
	p.eatTrivia(n)
	if !p.atEnd() && p.cur().Text == "(" {
		n.Add(p.parseParenGroup()) // 参数用 parseParenGroup 保留类型结构（union guard 依赖）
	}
	p.eatTrivia(n)
	// 结果：只解析签名的一个结果（括号列表或单个类型），到类型边界即停。
	if !p.atEnd() && p.cur().Text == "(" {
		n.Add(p.parseResultList())
	} else if !p.atEnd() && p.isTypeStart(p.cur()) {
		n.Add(p.parseTypeAtom())
	}
	p.eatTrivia(n)
	// 只有签名后紧跟 '{' 才是函数字面量；否则是类型签名（NFuncType）。
	if !p.atEnd() && p.cur().Text == "{" {
		n.Add(p.parseBlock())
	} else {
		n.Kind = NFuncType
	}
	return n
}

// parseTypeAssert 解析 x.(T)：'.' '(' Type ')'，整体包成 NTypeAssert。
func (p *parser) parseTypeAssert(base *Node) *Node {
	n := &Node{Kind: NTypeAssert}
	n.Add(base)
	n.Add(Leaf(NPunct, p.cur(), p.pos)) // '.'
	p.pos++
	// '.' 后的 trivia 挂到节点并跨过，再判定 '('（v.\n.(T) 等合法形态）。
	for !p.atEnd() && isTrivia(p.cur()) {
		n.Add(Leaf(NTrivia, p.cur(), p.pos))
		p.pos++
	}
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
	kind := NIndex
	if hasTopLevelToken(p.toks, p.pos+1, close, ":") {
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

// isTypeStartTok 判断 token 是否可作为类型起始。
// 除标识符外，还支持 []T/[N]T、map[K]V、chan T、*T、func/struct/interface 等复合类型起始 token。
func isTypeStartTok(t syntaxapi.Token) bool {
	if t.Kind == syntaxapi.Ident {
		return t.Text != "is" && t.Text != "else"
	}
	if t.Kind == syntaxapi.Operator {
		switch t.Text {
		case "[", "*":
			return true
		}
	}
	return false
}

// rawText 拼接 token 区间 [from,to) 的原始文本（含 trivia），用于保留 lead/tail 排版。
func rawText(toks []syntaxapi.Token, from, to int) string {
	var b strings.Builder
	for k := from; k < to && k < len(toks); k++ {
		b.WriteString(toks[k].Text)
	}
	return b.String()
}

// classifyLeaf 按 token 类别返回叶子节点类型（printer 只看 Text，类别便于结构断言）。
func classifyLeaf(t syntaxapi.Token) NodeKind {
	if isTrivia(t) {
		return NTrivia
	}
	switch t.Kind {
	case syntaxapi.Ident:
		return NIdent
	case syntaxapi.Number, syntaxapi.String, syntaxapi.Rune, syntaxapi.Template:
		return NLit
	}
	return NPunct
}

// tryParseGuardCond 尝试把 if 的条件解析为 is 类型守卫节点。
// 支持形态（与 syntax.typeguard 对齐）：
//   - if x is T { }              普通
//   - if (x is T) { }            括号
//   - if !(x is T) { }           取反
//   - if lead && x is T { }      前置条件
//   - if x is T && tail { }      尾部条件
//
// 不支持 || 守卫（编译器亦不转换）。命中时返回 NTypeGuard 并把 pos 推进到 then 块
// 的 '{'（条件 token 全部作为叶子挂进节点，printer 无损）；否则返回 nil 回退。
