package frontast

// 降级 passes：在语法树上完成 GX → Go 的语义改写。每个 pass 只遍历树、读节点语义、
// 改节点，不触碰 token 下标、不做全局 side-table 反查——这是前端 AST 相对 token-transform
// 的核心改进。
//
// 本垂直切片已实现的 pass：
//   - pubonly：无 pub 大写声明 → p_ 前缀；pub 声明 → 大写导出、消除 pub 关键字
//   - sig（代码生成型 tree-to-tree）：sig 声明 → var + Signal.New + import 注入；
//     sig 读写调用化。产物含新语句/新 import，全程在树上构造子树，无 token 下标补丁。
//
// 后续阶段（不在本切片）：union 的 switch 守卫注入、其余 transform。
//
// 每个 pass 用对拍测试（Lower vs compiler.Compile）保证字节等价。

import (
	"strings"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// Lower 依次执行所有已实现的降级 pass。
func Lower(root *Node) *Node {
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
		if n.Kind != NFunc && n.Kind != NVar {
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
		switch n.Kind {
		case NFunc, NVar:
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
		case NIdent:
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
	if n.Parent == nil || (n.Parent.Kind != NFunc && n.Parent.Kind != NVar) {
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
