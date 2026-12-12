package frontast

// 降级 passes：在语法树上完成 GX → Go 的语义改写。每个 pass 只遍历树、读节点语义、
// 改节点，不触碰 token 下标、不做全局 side-table 反查——这是前端 AST 相对 token-transform
// 的核心改进。
//
// 本垂直切片已实现的 pass：
//   - union（代码生成型 tree-to-tree）：所有类型位置 A|B → any；函数参数的联合额外
//     注入 switch 类型守卫。panic 消息用原始函数名，故必须在 pubonly 之前执行。
//   - pubonly：无 pub 大写声明 → p_ 前缀；pub 声明 → 大写导出、消除 pub 关键字
//   - sig（代码生成型 tree-to-tree）：sig 声明 → var + Signal.New + import 注入；
//     sig 读写调用化。产物含新语句/新 import，全程在树上构造子树，无 token 下标补丁。
//
// 后续阶段（不在本切片）：其余约 27 个 transform（question/enum/jsx/collections…）。
//
// 每个 pass 用对拍测试（Lower vs compiler.Compile）保证字节等价。

import (
	"strconv"
	"strings"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// Lower 依次执行所有已实现的降级 pass。
// 顺序约束：union 先于 pubonly（守卫 panic 消息用原始函数名），question 先于
// pubonly（被调函数形态按原始名查表、零值按原始签名），pubonly 先于 sig
// （pub 提升影响声明名，sig 引用调用化在其后按最终名字判定）。
func Lower(root *Node) *Node {
	lowerUnion(root)
	lowerQuestion(root)
	lowerPub(root)
	if hasSig(root) {
		lowerSig(root)
	}
	return root
}

// ---------------------------------------------------------------------------
// sig 降级（代码生成型 tree-to-tree 变换）
//
// 产物格式（与 compiler.Compile 字节对齐）：
//   - 注入 import：package 后插入 `import Signal "..."\n\n`
//   - 声明：sig name = expr → var name = Signal.New(expr)
//   - 读：name → name()
//   - 简单赋值：name = expr → name(expr)
//   - 复合赋值：name += expr → name(name() + expr)
//
// 顺序要点：赋值改写先做（把 NAssign 整段换成 NCall），并把新节点标记「已改写」，
// 再做读调用化时跳过这些节点与其左值，避免 count(count + 1) 被二次改成 count(count()() + 1)。
// ---------------------------------------------------------------------------

const signalImportPath = "github.com/robertpanvip/gox-core/runtime/signal"

func hasSig(root *Node) bool {
	found := false
	walk(root, func(n *Node) bool {
		if n.Kind == NVar && n.IsSig {
			found = true
			return false
		}
		return true
	})
	return found
}

// lowerSig 主流程。
func lowerSig(root *Node) {
	// 1) 收集 sig 名字
	sigNames := map[string]bool{}
	walk(root, func(n *Node) bool {
		if n.Kind == NVar && n.IsSig {
			if d := declNameNode(n); d != nil {
				sigNames[d.Name] = true
			}
		}
		return true
	})

	// 2) 注入 import Signal（在 package 后、第一个声明前）
	injectSignalImport(root)

	// 3) 声明改写：sig → var + Signal.New 包裹
	walk(root, func(n *Node) bool {
		if n.Kind == NVar && n.IsSig {
			lowerSigDecl(n)
		}
		return true
	})

	// 4) 赋值改写：name = expr → name(expr)；name += expr → name(name() + expr)
	//    先做赋值，因为赋值节点整体会被换成调用节点。
	walk(root, func(n *Node) bool {
		if n.Kind == NAssign {
			lowerSigAssign(n, sigNames)
		}
		return true
	})

	// 5) 读调用化：其余 sig 标识符引用 → name()。
	//    跳过声明名与已调用化标记（赋值左值、复合赋值插入的 read）。
	//    注意不能跳过整棵赋值子树——RHS 里的 sig 读仍需调用化。
	walk(root, func(n *Node) bool {
		if n.Kind == NIdent && sigNames[n.Name] && !isDeclName(n) && !n.CallConverted {
			appendCallSuffix(n)
		}
		return true
	})
}

// lowerSigDecl 把 sig 声明改写为 var + Signal.New(expr)。
func lowerSigDecl(n *Node) {
	// sig 关键字 → var
	for _, c := range n.Children {
		if c.Kind == NKeyword && c.Tok.Text == "sig" {
			setText(c, "var")
		}
	}
	// 找到 '=' 后第一个非 trivia 子节点，包一层 Signal.New(...)
	eq := -1
	for i, c := range n.Children {
		if c.Kind == NPunct && c.Tok.Text == "=" {
			eq = i
			break
		}
	}
	if eq < 0 {
		return
	}
	val := -1
	for i := eq + 1; i < len(n.Children); i++ {
		if n.Children[i].Kind != NTrivia {
			val = i
			break
		}
	}
	if val < 0 {
		return
	}
	orig := n.Children[val]
	wrap := signalNewCall(orig)
	wrap.Parent = n
	n.Children[val] = wrap
}

// signalNewCall 构造 Signal.New(expr) 子树。
func signalNewCall(expr *Node) *Node {
	pos := expr.From
	sel := &Node{Kind: NSelector, From: pos, To: expr.To}
	sigId := &Node{Kind: NIdent, Tok: tokIdent("Signal", pos), Name: "Signal", From: pos, To: pos + 1}
	dot := &Node{Kind: NPunct, Tok: tokOp(".", pos), From: pos, To: pos + 1}
	newId := &Node{Kind: NIdent, Tok: tokIdent("New", pos), Name: "New", From: pos, To: pos + 1}
	sel.Children = []*Node{sigId, dot, newId}
	grp := &Node{Kind: NParen, From: pos, To: expr.To}
	lp := &Node{Kind: NPunct, Tok: tokOp("(", pos), From: pos, To: pos + 1}
	rp := &Node{Kind: NPunct, Tok: tokOp(")", pos), From: expr.To, To: expr.To + 1}
	grp.Children = []*Node{lp, expr, rp}
	call := &Node{Kind: NCall, From: pos, To: expr.To}
	call.Children = []*Node{sel, grp}
	for _, c := range call.Children {
		c.Parent = call
		for _, g := range c.Children {
			g.Parent = c
		}
	}
	expr.Parent = grp
	return call
}

// lowerSigAssign 把 sig 赋值改写为调用形式，整段替换 NAssign 节点。
func lowerSigAssign(n *Node, sigNames map[string]bool) {
	if len(n.Children) == 0 {
		return
	}
	// 左值必须是 sig 标识符
	left := firstNonTrivia(n.Children)
	if left == nil || left.Kind != NIdent || !sigNames[left.Name] {
		return
	}
	// 找赋值运算符（Kind==NAssign 的叶）
	opIdx, opText := -1, ""
	for i, c := range n.Children {
		if c.Kind == NAssign {
			opIdx, opText = i, c.Tok.Text
			break
		}
	}
	if opIdx < 0 {
		return
	}
	// 收集运算符后的子节点，去掉首尾紧邻的纯空格 trivia：compiler 产物里
	// `count = 5` → `count(5)`，赋值符两侧空格都不保留，表达式内部空格保留。
	var rhs []*Node
	for i := opIdx + 1; i < len(n.Children); i++ {
		rhs = append(rhs, n.Children[i])
	}
	rhs = trimEdgeSpaces(rhs)

	// 左值作为调用 head，标记已调用化，避免读调用化阶段把它变成 count()。
	left.CallConverted = true

	var call *Node
	if opText == "=" {
		// name = expr → name(expr)
		call = buildCall(left, rhs)
	} else {
		// name += expr → name(name() + expr)：RHS = name() + <old rhs>
		readHead := cloneIdent(left)  // 独立的名字副本（一个节点不能有两个父）
		readHead.CallConverted = true // 它已是 name() 里的名字，不要再包一层
		read := buildSimpleCall(readHead)
		sp := &Node{Kind: NTrivia, Tok: tokSpace(" ", left.To), From: left.To, To: left.To + 1}
		plus := &Node{Kind: NPunct, Tok: tokOp("+", left.To), From: left.To, To: left.To + 1}
		sp2 := &Node{Kind: NTrivia, Tok: tokSpace(" ", left.To), From: left.To, To: left.To + 1}
		call = buildCall(left, append([]*Node{read, sp, plus, sp2}, rhs...))
	}
	replaceSelf(n, call)
}

// buildCall 构造 head(args...) 节点，保留 args 中的 trivia。
func buildCall(head *Node, args []*Node) *Node {
	call := &Node{Kind: NCall, From: head.From, To: head.To}
	grp := &Node{Kind: NParen, From: head.To, To: head.To}
	lp := &Node{Kind: NPunct, Tok: tokOp("(", head.To), From: head.To, To: head.To + 1}
	rp := &Node{Kind: NPunct, Tok: tokOp(")", head.To), From: head.To, To: head.To + 1}
	grp.Children = append([]*Node{lp}, args...)
	grp.Children = append(grp.Children, rp)
	call.Children = []*Node{head, grp}
	head.Parent = call
	for _, c := range grp.Children {
		c.Parent = grp
	}
	grp.Parent = call
	return call
}

// buildSimpleCall 构造 name()（读调用化）。
func buildSimpleCall(id *Node) *Node {
	return buildCall(id, nil)
}

// appendCallSuffix 就地给标识符补 ()：父节点中把 n 换成 n()。
func appendCallSuffix(n *Node) {
	parent := n.Parent
	if parent == nil {
		return
	}
	call := buildSimpleCall(n) // 会把 n.Parent 改为 call，故替换必须用事先保存的 parent
	for i, c := range parent.Children {
		if c == n {
			parent.Children[i] = call
			call.Parent = parent
			break
		}
	}
}

// injectSignalImport 在 package 后、第一个非 trivia 顶层节点前插入 import Signal。
// 产物：`package main\n\nimport Signal "..."\n\n<first decl>`
func injectSignalImport(root *Node) {
	// 构造两个换行 + import + 两个换行的片段
	// package 子句后已有 \n\n（作为 root 的 trivia 子节点），我们在其后插入
	// `import Signal "..."\n\n`，即：package\n\n[import\n\n]decl
	imp := &Node{Kind: NImport}
	imp.Children = []*Node{
		{Kind: NKeyword, Tok: tokIdent("import", 0), From: 0, To: 1},
		{Kind: NTrivia, Tok: tokSpace(" ", 0), From: 1, To: 2},
		{Kind: NIdent, Tok: tokIdent("Signal", 2), Name: "Signal", From: 2, To: 3},
		{Kind: NTrivia, Tok: tokSpace(" ", 3), From: 3, To: 4},
		{Kind: NLit, Tok: tokString("\""+signalImportPath+"\"", 4), From: 4, To: 5},
	}
	nlAfter := &Node{Kind: NTrivia, Tok: tokNewline(5), From: 5, To: 6}
	nlAfter2 := &Node{Kind: NTrivia, Tok: tokNewline(6), From: 6, To: 7}
	seq := []*Node{imp, nlAfter, nlAfter2}
	for _, c := range seq {
		c.Parent = root
	}
	for _, c := range imp.Children {
		c.Parent = imp
	}

	// 插入位置：跳过 package 节点及其后的换行 trivia，到第一个声明前
	insert := -1
	for i, c := range root.Children {
		if c.Kind == NPackage {
			insert = i + 1
			break
		}
	}
	if insert < 0 {
		return
	}
	for insert < len(root.Children) && root.Children[insert].Kind == NTrivia {
		insert++
	}
	root.Children = append(root.Children[:insert], append(seq, root.Children[insert:]...)...)
}

// cloneIdent 复制一个标识符叶（含 Name/TextOverride），供同一名字多处出现时用。
func cloneIdent(n *Node) *Node {
	c := &Node{Kind: n.Kind, Tok: n.Tok, Name: n.Name, From: n.From, To: n.To}
	if n.TextOverride != nil {
		setText(c, *n.TextOverride)
	}
	return c
}

// trimEdgeSpaces 去掉首尾紧邻的纯空格 trivia（保留换行与内部空格）。
func trimEdgeSpaces(cs []*Node) []*Node {
	start, end := 0, len(cs)
	for start < end && isSpaceTrivia(cs[start]) {
		start++
	}
	for end > start && isSpaceTrivia(cs[end-1]) {
		end--
	}
	return cs[start:end]
}

func isSpaceTrivia(n *Node) bool {
	return n != nil && n.Kind == NTrivia && n.Tok.Kind == compiler.Space
}

func firstNonTrivia(cs []*Node) *Node {
	for _, c := range cs {
		if c.Kind != NTrivia {
			return c
		}
	}
	return nil
}

// isDeclNode 判断是否为带名字、受 pubonly 约束的声明节点。
// func/var/type/field 的名字按同一套规则降级（无 pub 大写 → p_，pub 消除关键字）。
func isDeclNode(k NodeKind) bool {
	return k == NFunc || k == NVar || k == NType || k == NField
}

// lowerPub 实现 pubonly 语义，一次遍历收集 + 一次遍历改写：
//   - 有 pub 的声明：名字提升为大写，pub 关键字叶标记 Dropped（其后空格保留）
//   - 无 pub 的大写声明：名字 + 引用加 p_ 前缀
//   - 小写声明：原样
//
// 相对 compiler 的 buildCaseMap：这里从树的声明节点直接读 IsPub/Name，无需 Bindings
// side table；引用改写也在同一棵树遍历中完成，不靠 emit 阶段按文本查 caseMap（那会因
// pub 提升与无 pub 大写同名而冲突，需 NoLower 补丁——树上按节点判定天然无此问题）。
func lowerPub(root *Node) {
	privateNames := map[string]bool{}
	pubNames := map[string]bool{}

	// 第一遍：从声明节点收集私有名 / pub 名
	walk(root, func(n *Node) bool {
		if !isDeclNode(n.Kind) {
			return true
		}
		d := declNameNode(n)
		if d == nil {
			return true
		}
		if n.IsPub {
			pubNames[d.Name] = true
		} else if isUpperStart(d.Name) {
			privateNames[d.Name] = true
		}
		return true
	})

	// 第二遍：改写声明名、消除 pub 关键字、改写引用
	walk(root, func(n *Node) bool {
		switch {
		case isDeclNode(n.Kind):
			d := declNameNode(n)
			if d == nil {
				return true
			}
			if n.IsPub {
				setText(d, upperFirst(n.Name))
			} else if privateNames[d.Name] {
				setText(d, "p_"+d.Name)
			}
			if n.IsPub {
				// pub 关键字 Dropped，其后 trivia（空格）保留 → 产物前导空格，
				// 与 compiler 里 pub 被 Skip、space token 仍在的字节表现一致。
				for _, c := range n.Children {
					if c.Kind == NKeyword && c.Tok.Text == "pub" {
						c.Dropped = true
					}
				}
			}
		case n.Kind == NIdent:
			if isDeclName(n) {
				return true // 声明名已在上面处理
			}
			if pubNames[n.Name] {
				setText(n, upperFirst(n.Name))
			} else if privateNames[n.Name] {
				setText(n, "p_"+n.Name)
			}
		}
		return true
	})
}

// declNameNode 返回声明节点的标识符子节点（名字）。
func declNameNode(n *Node) *Node {
	for _, c := range n.Children {
		if c.Kind == NIdent && c.Name != "" {
			return c
		}
	}
	return nil
}

// isDeclName 判断标识符节点是否是其父声明的名字节点。
func isDeclName(n *Node) bool {
	if n.Parent == nil || !isDeclNode(n.Parent.Kind) {
		return false
	}
	return declNameNode(n.Parent) == n
}

func setText(n *Node, text string) {
	if n == nil {
		return
	}
	n.TextOverride = &text
}

func isUpperStart(s string) bool {
	if s == "" {
		return false
	}
	r := []rune(s)
	return strings.ToUpper(string(r[:1])) == string(r[:1]) && strings.ToLower(string(r[:1])) != string(r[:1])
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	return strings.ToUpper(string(r[:1])) + string(r[1:])
}

// ---------------------------------------------------------------------------
// union 降级（代码生成型 tree-to-tree 变换）
//
// 产物格式（与 compiler.Compile 字节对齐）：
//   - 所有类型位置 A|B → any（union 节点整段塌缩为 any 叶，含 trivia 的位置保持）
//   - 仅函数参数的联合注入入口守卫：插在函数体 '{' 之后，多个参数按声明顺序合并
//     成一段，段首一个换行；每个守卫形如：
//         switch p.(type) {
//             case A, B:
//             default:
//                 panic("gx: Func: p expects A|B, got a non-matching type")
//          }
//
// 该 pass 必须在 pubonly 之前：panic 消息用原始函数名（如 Show，非 p_Show）。
// ---------------------------------------------------------------------------

// unionGuard 描述一个联合参数的守卫信息。
type unionGuard struct {
	param     string   // 参数名
	members   []string // 联合成员文本（用于 case 与 panic 消息）
	funcName  string   // 所属函数名（原始名，pub 降级前）
	block     *Node    // 函数体 NBlock，守卫插入目标
	braceFrom int      // 函数体 '{' 的 From，作为生成 token 的锚点
}

// lowerUnion 主流程：先收集守卫（擦除前），再擦除所有 union → any，最后注入守卫。
func lowerUnion(root *Node) {
	var guards []unionGuard
	// 1) 收集：遍历每个函数，找参数 NParen 的联合，绑定「参数名 → union」。
	walk(root, func(n *Node) bool {
		if n.Kind != NFunc {
			return true
		}
		fnName := n.Name
		if fnName == "" {
			fnName = "anonymous"
		}
		var params, body *Node
		for _, c := range n.Children {
			if c.Kind == NParen && params == nil {
				params = c
			}
			if c.Kind == NBlock && body == nil {
				body = c
			}
		}
		if params == nil || body == nil {
			return true
		}
		braceFrom := blockBraceFrom(body)
		// 参数列表里每个 NUnion：往前找共享类型的所有参数名（a, b int|string）。
		for i, c := range params.Children {
			if c.Kind != NUnion {
				continue
			}
			members := unionMembers(c)
			if len(members) < 2 {
				continue
			}
			for _, pname := range paramNamesBefore(params, i) {
				guards = append(guards, unionGuard{
					param: pname, members: members, funcName: fnName,
					block: body, braceFrom: braceFrom,
				})
			}
		}
		return true
	})

	// 2) 擦除所有 union 节点为 any（参数/返回值/var/字段一视同仁）。
	var unions []*Node
	walk(root, func(n *Node) bool {
		if n.Kind == NUnion {
			unions = append(unions, n)
		}
		return true
	})
	for _, u := range unions {
		anyId := &Node{Kind: NIdent, Tok: tokIdent("any", u.From), From: u.From, To: u.To}
		anyId.Name = "any"
		replaceSelf(u, anyId)
	}

	// 3) 注入守卫：按函数体聚合，从后往前插入避免区间漂移（树上无下标，仅顺序稳定）。
	if len(guards) == 0 {
		return
	}
	byBlock := map[*Node][]unionGuard{}
	var order []*Node
	for _, g := range guards {
		if _, ok := byBlock[g.block]; !ok {
			order = append(order, g.block)
		}
		byBlock[g.block] = append(byBlock[g.block], g)
	}
	for _, blk := range order {
		gs := byBlock[blk]
		block := buildUnionGuardBlock(gs)
		// 插到 '{' 之后（'{' 是 NBlock 的第一个 NPunct 子节点）。
		braceIdx := -1
		for i, c := range blk.Children {
			if c.Kind == NPunct && c.Text() == "{" {
				braceIdx = i
				break
			}
		}
		if braceIdx < 0 {
			continue
		}
		tail := append([]*Node{}, blk.Children[braceIdx+1:]...)
		for _, n := range block {
			n.Parent = blk
		}
		blk.Children = append(append(append([]*Node{}, blk.Children[:braceIdx+1]...), block...), tail...)
	}
}

// blockBraceFrom 返回块节点 '{' 的 From。
func blockBraceFrom(blk *Node) int {
	for _, c := range blk.Children {
		if c.Kind == NPunct && c.Text() == "{" {
			return c.From
		}
	}
	return blk.From
}

// unionMembers 提取联合节点的成员文本（跳过 trivia 与 '|'，拼标识符/符号）。
func unionMembers(u *Node) []string {
	var members []string
	var cur strings.Builder
	for _, c := range u.Children {
		if c.Kind == NTrivia {
			continue
		}
		if c.Kind == NPunct && c.Text() == "|" {
			if cur.Len() > 0 {
				members = append(members, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteString(c.Text())
	}
	if cur.Len() > 0 {
		members = append(members, cur.String())
	}
	return members
}

// paramNamesBefore 从参数列表里 union 节点的位置往前，收集共享该类型的所有参数名。
// 例如 (a, b int|string) 中 union 前是 b、逗号、a，返回 ["a","b"]（声明顺序）。
func paramNamesBefore(params *Node, unionIdx int) []string {
	var names []string
	for j := unionIdx - 1; j >= 0; j-- {
		c := params.Children[j]
		if c.Kind == NTrivia {
			continue
		}
		if c.Kind == NPunct && c.Text() == "," {
			continue
		}
		if c.Kind == NIdent {
			names = append(names, c.Text())
			continue
		}
		// 遇到 '(' 或其它类型节点则停止。
		break
	}
	// 逆序收集，翻转为声明顺序。
	for i, j := 0, len(names)-1; i < j; i, j = i+1, j-1 {
		names[i], names[j] = names[j], names[i]
	}
	return names
}

// buildUnionGuardBlock 为一个函数体的所有联合参数生成守卫 token 节点序列。
func buildUnionGuardBlock(gs []unionGuard) []*Node {
	p := gs[0].braceFrom
	var out []*Node
	leaf := func(k NodeKind, tok compiler.Token) *Node {
		return &Node{Kind: k, Tok: tok, From: p, To: p + 1}
	}
	// 段首换行（整个守卫段一个）。
	out = append(out, leaf(NTrivia, tokNewline(p)))
	for _, g := range gs {
		// switch <param>.(type) {
		out = append(out,
			leaf(NIdent, tokIdent("switch", p)), leaf(NTrivia, tokSpace(" ", p)),
			leaf(NIdent, tokIdent(g.param, p)), leaf(NPunct, tokOp(".", p)),
			leaf(NPunct, tokOp("(", p)), leaf(NIdent, tokIdent("type", p)),
			leaf(NPunct, tokOp(")", p)), leaf(NTrivia, tokSpace(" ", p)),
			leaf(NPunct, tokOp("{", p)), leaf(NTrivia, tokNewline(p)),
		)
		// case A, B, C:
		out = append(out, leaf(NTrivia, tokSpace("    ", p)), leaf(NIdent, tokIdent("case", p)), leaf(NTrivia, tokSpace(" ", p)))
		for i, m := range g.members {
			if i > 0 {
				out = append(out, leaf(NPunct, tokOp(",", p)), leaf(NTrivia, tokSpace(" ", p)))
			}
			out = append(out, leaf(NIdent, tokIdent(m, p)))
		}
		out = append(out, leaf(NPunct, tokOp(":", p)), leaf(NTrivia, tokNewline(p)))
		// default: panic("gx: Func: p expects A|B, got a non-matching type")
		msg := "gx: " + g.funcName + ": " + g.param + " expects " + strings.Join(g.members, "|") + ", got a non-matching type"
		out = append(out,
			leaf(NTrivia, tokSpace("    ", p)), leaf(NIdent, tokIdent("default", p)),
			leaf(NPunct, tokOp(":", p)), leaf(NTrivia, tokNewline(p)),
			leaf(NTrivia, tokSpace("        ", p)), leaf(NIdent, tokIdent("panic", p)),
			leaf(NPunct, tokOp("(", p)), leaf(NLit, tokString(strconv.Quote(msg), p)),
			leaf(NPunct, tokOp(")", p)), leaf(NTrivia, tokNewline(p)),
		)
		out = append(out, leaf(NTrivia, tokSpace(" ", p)), leaf(NPunct, tokOp("}", p)), leaf(NTrivia, tokNewline(p)))
	}
	return out
}

// ---------------------------------------------------------------------------
// question 降级（语句级 tree-to-tree 变换：`f(args)?` → 取错 + 提前 return）
//
// 产物格式（与 compiler.Compile 字节对齐，见 compiler/question.go）：
//   赋值形式：  data , __gx_err_N := fetch(s)\nif __gx_err_N != nil {\n
//               [    ]return <零值>, __gx_err_N\n}\n
//   语句形式：  _, __gx_err_N := save()   （tuple）或 __gx_err_N := save()（单 error）
//
// N 是 `?` 的原始 token 下标（节点 QMarkFrom），与编译器一致。
// 零值按【当前函数】返回签名中除末尾 error 外的每个类型生成，与编译器 questionZero 一致。
// 被调函数形态（tuple/single-error/unknown）从树内函数表查，用于决定赋值左值形式。
// ---------------------------------------------------------------------------

// qShape 是被调函数返回形态（对应 compiler.questionCalleeShape）。
type qShape int

const (
	qUnknownShape   qShape = iota // 签名查不到（外部/方法）：宽松按 tuple 处理
	qTupleShape                   // (T, error)
	qSingleErrShape               // 单 error
	qVoidShape                    // 无返回值
)

// collectFuncSigs 从树收集函数名 → 返回类型列表（按声明顺序）。
// 返回列表来自 NResultList（括号元组）或单类型节点（parseType 结果）。
func collectFuncSigs(root *Node) map[string][]string {
	sigs := map[string][]string{}
	walk(root, func(n *Node) bool {
		if n.Kind != NFunc || n.Name == "" {
			return true
		}
		var results []string
		for _, c := range n.Children {
			if c.Kind == NResultList {
				results = resultListTypes(c)
				break
			}
		}
		if results == nil {
			// 单返回类型：函数体前的最后一个非 trivia、非 paren、非 block 子节点。
			for _, c := range n.Children {
				if c.Kind == NTrivia || c.Kind == NParen || c.Kind == NBlock || c.Kind == NKeyword || c.Kind == NIdent {
					continue
				}
				results = resultTypesFrom(c)
				break
			}
		}
		sigs[n.Name] = results
		return true
	})
	return sigs
}

// resultListTypes 从括号返回列表提取类型文本序列（跳过 trivia 与逗号）。
func resultListTypes(n *Node) []string {
	var out []string
	for _, c := range n.Children {
		if c.Kind == NTrivia || (c.Kind == NPunct && c.Text() == ",") {
			continue
		}
		if c.Kind == NPunct && (c.Text() == "(" || c.Text() == ")") {
			continue
		}
		out = append(out, nodeText(c))
	}
	return out
}

// resultTypesFrom 从单个类型节点提取类型文本（标识符或联合→首成员）。
func resultTypesFrom(n *Node) []string {
	if n == nil {
		return nil
	}
	return []string{nodeText(n)}
}

// nodeText 返回节点输出文本（内部节点拼所有非 trivia 叶）。
func nodeText(n *Node) string {
	if len(n.Children) == 0 {
		return n.Text()
	}
	var b strings.Builder
	for _, c := range n.Children {
		if c.Kind == NTrivia {
			continue
		}
		b.WriteString(nodeText(c))
	}
	return b.String()
}

// shapeFromResults 由返回类型列表判定被调函数形态。
func shapeFromResults(results []string) qShape {
	if len(results) == 0 {
		return qVoidShape
	}
	if len(results) == 1 && results[0] == "error" {
		return qSingleErrShape
	}
	if len(results) >= 2 && results[len(results)-1] == "error" {
		return qTupleShape
	}
	return qUnknownShape
}

// questionCalleeName 从语句的调用节点提取被调函数名（最后一段标识符）。
// stmt 的右值里含 NCall；取 NCall 的第一个子节点（selector 链末段或标识符）文本。
func questionCalleeName(stmt *Node) string {
	var call *Node
	walk(stmt, func(n *Node) bool {
		if n.Kind == NCall {
			call = n
			return false
		}
		return true
	})
	if call == nil || len(call.Children) == 0 {
		return ""
	}
	head := call.Children[0]
	if head.Kind == NSelector && len(head.Children) > 0 {
		// selector 链取最后一段标识符
		name := ""
		walk(head, func(n *Node) bool {
			if n.Kind == NIdent {
				name = n.Name
			}
			return true
		})
		return name
	}
	return head.Name
}

// enclosingFuncResults 返回语句所属函数的返回类型列表。从语句向上找 NFunc。
func enclosingFuncResults(stmt *Node, sigs map[string][]string) []string {
	for a := stmt.Parent; a != nil; a = a.Parent {
		if a.Kind == NFunc {
			if r, ok := sigs[a.Name]; ok {
				return r
			}
		}
	}
	return nil
}

// lowerQuestion 主流程：对所有 HasQuestion 语句做语句级 desugar。
func lowerQuestion(root *Node) {
	sigs := collectFuncSigs(root)
	var sites []*Node
	walk(root, func(n *Node) bool {
		if (n.Kind == NAssign || n.Kind == NExprStmt) && n.HasQuestion {
			sites = append(sites, n)
		}
		return true
	})
	// 从后往前替换（按树遍历顺序，父节点替换不影响尚未处理的兄弟节点指针）。
	for i := len(sites) - 1; i >= 0; i-- {
		desugarQuestion(sites[i], sigs)
	}
}

// desugarQuestion 把一条 `?` 语句展开成「取错赋值 + if 提前 return」节点序列。
func desugarQuestion(stmt *Node, sigs map[string][]string) {
	n := stmt.QMarkFrom
	errVar := "__gx_err_" + strconv.Itoa(n)
	results := enclosingFuncResults(stmt, sigs)
	if len(results) == 0 || results[len(results)-1] != "error" {
		// 无法传播（非 error 结尾）——保守保留原语句（与 compiler 报错不同，切片只覆盖合法形态）。
		return
	}
	callee := questionCalleeName(stmt)
	shape := shapeFromResults(sigs[callee])
	_, _ = callee, shape

	// 提取调用表达式子节点（NCall）与赋值左值。
	var callNode *Node
	walk(stmt, func(x *Node) bool {
		if x.Kind == NCall {
			callNode = x
			return false
		}
		return true
	})
	if callNode == nil {
		return
	}

	// ① 取错赋值语句的头部叶子。
	var head []*Node
	leaf := func(k NodeKind, tok compiler.Token) *Node {
		return &Node{Kind: k, Tok: tok, From: n, To: n + 1}
	}
	if stmt.Kind == NAssign {
		// 赋值形式：left , err := call。左值原文已含其后空格 trivia，直接接 ','，
		// 与 compiler 的 `in[lhsFrom:lhsTo] + ","` 一致（lhsTo 到赋值符前，含尾部空格）。
		lhs := append([]*Node{}, stmtLhsLeaves(stmt)...)
		head = append(head, lhs...)
		head = append(head,
			leaf(NPunct, tokOp(",", n)),
			leaf(NTrivia, tokSpace(" ", n)), leaf(NIdent, tokIdent(errVar, n)),
			leaf(NTrivia, tokSpace(" ", n)), leaf(NPunct, tokOp(":=", n)),
			leaf(NTrivia, tokSpace(" ", n)))
	} else if shape == qSingleErrShape {
		// 语句形式 + 单 error：err := call
		head = append(head,
			leaf(NIdent, tokIdent(errVar, n)), leaf(NTrivia, tokSpace(" ", n)),
			leaf(NPunct, tokOp(":=", n)), leaf(NTrivia, tokSpace(" ", n)))
	} else {
		// 语句形式 + tuple/unknown：_, err := call
		head = append(head,
			leaf(NIdent, tokIdent("_", n)), leaf(NPunct, tokOp(",", n)),
			leaf(NTrivia, tokSpace(" ", n)), leaf(NIdent, tokIdent(errVar, n)),
			leaf(NTrivia, tokSpace(" ", n)), leaf(NPunct, tokOp(":=", n)),
			leaf(NTrivia, tokSpace(" ", n)))
	}

	// 调用表达式：深拷贝调用子树（避免与原文共享父指针），并用原文 trivia 保留。
	callClone := cloneSubtree(callNode)
	head = append(head, callClone)
	// 调用后换行（编译器 tokNewline）。
	head = append(head, leaf(NTrivia, tokNewline(n)))

	// ② if err != nil { 节点（构造为 NIf，Children 是叶子序列，printer 逐叶输出）。
	guard := &Node{Kind: NIf, From: n, To: n + 1}
	guard.Children = append(guard.Children,
		leaf(NIdent, tokIdent("if", n)), leaf(NTrivia, tokSpace(" ", n)),
		leaf(NIdent, tokIdent(errVar, n)), leaf(NTrivia, tokSpace(" ", n)),
		leaf(NPunct, tokOp("!=", n)), leaf(NTrivia, tokSpace(" ", n)),
		leaf(NIdent, tokIdent("nil", n)), leaf(NTrivia, tokSpace(" ", n)),
		leaf(NPunct, tokOp("{", n)), leaf(NTrivia, tokNewline(n)))

	// ③ return 参数：当前函数除末尾 error 外各返回位的零值 + err。
	//    复杂类型零值需要在块首插入 var 声明（decls），这里一并构造。
	var retArgs []*Node
	var decls []*Node
	seq := n
	for r := 0; r < len(results)-1; r++ {
		z, d := questionZeroNodes(results[r], seq)
		decls = append(decls, d...)
		if len(retArgs) > 0 {
			retArgs = append(retArgs, leaf(NPunct, tokOp(",", n)), leaf(NTrivia, tokSpace(" ", n)))
		}
		retArgs = append(retArgs, z...)
		seq++
	}
	if len(retArgs) > 0 {
		retArgs = append(retArgs, leaf(NPunct, tokOp(",", n)), leaf(NTrivia, tokSpace(" ", n)))
	}
	retArgs = append(retArgs, leaf(NIdent, tokIdent(errVar, n)))

	guard.Children = append(guard.Children, decls...)
	guard.Children = append(guard.Children,
		leaf(NTrivia, tokSpace("    ", n)), leaf(NIdent, tokIdent("return", n)),
		leaf(NTrivia, tokSpace(" ", n)))
	guard.Children = append(guard.Children, retArgs...)
	guard.Children = append(guard.Children,
		leaf(NTrivia, tokNewline(n)), leaf(NPunct, tokOp("}", n)), leaf(NTrivia, tokNewline(n)))
	for _, c := range guard.Children {
		c.Parent = guard
	}
	head = append(head, guard)

	replaceSelfWithMany(stmt, head)
}

// stmtLhsLeaves 返回赋值语句左值部分的叶子（赋值符之前），保留原文 trivia 顺序。
func stmtLhsLeaves(stmt *Node) []*Node {
	var out []*Node
	for _, c := range stmt.Children {
		if c.Kind == NAssign && c.Tok.Text != "" && isAssignOpText(c.Tok.Text) {
			break
		}
		out = append(out, cloneSubtree(c))
	}
	// 左值尾部可能有空格 trivia（如 `data `）——保留。
	return out
}

func isAssignOpText(s string) bool {
	switch s {
	case "=", ":=", "+=", "-=", "*=", "/=", "%=":
		return true
	}
	return false
}

// questionZeroNodes 按类型生成 return 零值叶子与可选 var 声明叶子。
// 与 compiler.questionZero 一致：基础类型用字面量，指针/切片/map/chan/func/any 用 nil，
// 复杂/未知类型用 `var __gx_z_N T` 声明 + 变量名。
func questionZeroNodes(typ string, seq int) (value, decl []*Node) {
	leaf := func(k NodeKind, tok compiler.Token) *Node {
		return &Node{Kind: k, Tok: tok, From: seq, To: seq + 1}
	}
	switch typ {
	case "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64",
		"uintptr", "byte", "rune", "float32", "float64", "complex64", "complex128":
		return []*Node{leaf(NLit, tokNumber("0", seq))}, nil
	case "string":
		return []*Node{leaf(NLit, tokString(`""`, seq))}, nil
	case "bool":
		return []*Node{leaf(NIdent, tokIdent("false", seq))}, nil
	case "error":
		return []*Node{leaf(NIdent, tokIdent("nil", seq))}, nil
	}
	t := strings.TrimSpace(typ)
	if strings.HasPrefix(t, "*") || strings.HasPrefix(t, "[]") || strings.HasPrefix(t, "map[") ||
		strings.HasPrefix(t, "chan ") || strings.HasPrefix(t, "func(") || t == "any" || t == "interface{}" {
		return []*Node{leaf(NIdent, tokIdent("nil", seq))}, nil
	}
	z := "__gx_z_" + strconv.Itoa(seq)
	decl = []*Node{
		leaf(NTrivia, tokSpace("    ", seq)), leaf(NIdent, tokIdent("var", seq)),
		leaf(NTrivia, tokSpace(" ", seq)), leaf(NIdent, tokIdent(z, seq)),
		leaf(NTrivia, tokSpace(" ", seq)), leaf(NIdent, tokIdent(t, seq)),
		leaf(NTrivia, tokNewline(seq)),
	}
	return []*Node{leaf(NIdent, tokIdent(z, seq))}, decl
}

// cloneSubtree 深拷贝一个子树（含 TextOverride/Name/语义标记），父指针-safe。
func cloneSubtree(n *Node) *Node {
	if n == nil {
		return nil
	}
	c := *n
	c.Children = make([]*Node, 0, len(n.Children))
	for _, ch := range n.Children {
		cc := cloneSubtree(ch)
		cc.Parent = &c
		c.Children = append(c.Children, cc)
	}
	return &c
}
