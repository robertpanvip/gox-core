package compiler

// ast_query.go —— 统一的 AST 位置 / 声明定位工具（跨包共用）。
//
// 背景：gxcore 曾在三处各自实现「Binding → 声明名叶」的下探（frontbindings.
// declOffset、semantics.frontDeclLeaf、query.declLeafOf），加上 compiler 内部
// analyze.declLeafOffset，共四份几乎相同的「Binding.Decl 子树里找同名 NIdent」
// 逻辑；标识符定位也有 frontLeafAt 与 query.leafAtOffset 两份。规则分散易产生
// 行为差异（尤其方法引用产生的新 Binding 实例、参数 Decl 指向整个 NFunc 等边界）。
//
// 本文件把这套规则收敛到 compiler 层，作为唯一权威实现：
//   - FindDeclIdent：Binding → 声明名叶，三层（Bind 指针 → 子树同名 → 全树兜底）；
//   - FindIdentAt：覆盖偏移的最内层标识符叶（无索引场景的全树实现）；
//   - FindNodeRange：声明节点的名字锚点 [start, end)。
//
// gxcore 侧保留薄封装（declOffset / frontDeclLeaf / declLeafOf / frontLeafAt /
// frontNameRange），对外 API 与语义不变；Query.leafAtOffset 继续使用二分索引
// （有索引时 O(log N)），其与 FindIdentAt 的等价性由 leaf_index_test.go 对拍锁定。

// findNamedIdentIn 在 root 子树里找第一个名为 name 的标识符叶（前序，首个命中）。
func findNamedIdentIn(root *Node, name string) *Node {
	var found *Node
	var walk func(*Node) bool
	walk = func(n *Node) bool {
		if found != nil || n == nil {
			return false
		}
		if n.Kind == NIdent && n.Name == name {
			found = n
			return false
		}
		for _, c := range n.Children {
			if !walk(c) {
				return false
			}
		}
		return true
	}
	walk(root)
	return found
}

// findBoundIdentIn 在 root 子树里找 Bind 指针恰为 b、且名为 b.Name 的标识符叶。
func findBoundIdentIn(root *Node, b *Binding) *Node {
	if b == nil {
		return nil
	}
	var found *Node
	var walk func(*Node) bool
	walk = func(n *Node) bool {
		if found != nil || n == nil {
			return false
		}
		if n.Kind == NIdent && n.Name == b.Name && n.Bind == b {
			found = n
			return false
		}
		for _, c := range n.Children {
			if !walk(c) {
				return false
			}
		}
		return true
	}
	walk(root)
	return found
}

// FindDeclIdent 返回绑定对应的声明名叶，是声明定位的唯一权威实现。
//
// 规则（按优先级）：
//  1. b.Decl 子树内找 Bind 指针 == b 的同名叶——普通声明 / 引用共享 Binding 的常见情形；
//  2. 退化在 b.Decl 子树内按名字找——方法引用（f.open）经 methodTable 生成的新
//     Binding 实例指针不同、但 Decl 指向同一声明节点，按名字才能定位；
//  3. 若 b.Decl 为空或子树未命中，且 root 非空，在整棵树按 Bind 指针兜底——
//     兼容个别未挂 Decl 的 Binding。
//
// 找不到返回 nil。root 可传 nil（跳过全树兜底）。
func FindDeclIdent(b *Binding, root *Node) *Node {
	if b == nil {
		return nil
	}
	if b.Decl != nil {
		if leaf := findBoundIdentIn(b.Decl, b); leaf != nil {
			return leaf
		}
		if leaf := findNamedIdentIn(b.Decl, b.Name); leaf != nil {
			return leaf
		}
	}
	if root != nil {
		return findBoundIdentIn(root, b)
	}
	return nil
}

// DeclIdentOffset 返回绑定声明名叶的字节偏移；找不到返回 -1。
// 是 FindDeclIdent 的偏移便捷版，取代各处重复的 declOffset / declLeafOffset。
func DeclIdentOffset(b *Binding, root *Node) int {
	leaf := FindDeclIdent(b, root)
	if leaf == nil {
		return -1
	}
	return leaf.Tok.Pos.Offset
}

// FindIdentAt 返回覆盖 off 的最内层标识符叶（NIdent 且有名）。
// 这是无标识符索引场景的全树实现；有索引时请用 Query.leafAtOffset（二分，等价）。
// 命中规则：off ∈ [start, start+len(text)]，取覆盖它的最短叶（与旧 frontLeafAt 一致）。
func FindIdentAt(root *Node, off int) *Node {
	if off < 0 || root == nil {
		return nil
	}
	var best *Node
	var walk func(*Node)
	walk = func(n *Node) {
		if n == nil {
			return
		}
		if n.Kind == NIdent && n.Name != "" {
			start := n.Tok.Pos.Offset
			end := start + len(n.Text())
			if off >= start && off <= end {
				if best == nil || len(n.Text()) < len(best.Text()) {
					best = n
				}
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(root)
	return best
}

// isDeclModifier 判断标识符叶是否为声明修饰符关键字（pub/sig/let/const/static），
// 供 FindNodeRange 退化路径跳过。
func isDeclModifier(s string) bool {
	switch s {
	case "pub", "sig", "let", "const", "static":
		return true
	}
	return false
}

// FindNodeRange 返回声明节点的名字锚点 [start, end) 字节区间。
// 优先取结构化 View 的名字指针（Func/Type/Field/Var），退化在子树里找第一个
// 非修饰符标识符叶。语义与 gxcore.frontNameRange 一致。
func FindNodeRange(n *Node) (int, int, bool) {
	leaf := DeclNameLeaf(n)
	if leaf == nil {
		return 0, 0, false
	}
	start := leaf.Tok.Pos.Offset
	return start, start + len(leaf.Text()), true
}

// DeclNameLeaf 返回声明节点的名字叶，是名字锚点定位的唯一权威实现。
// 优先取结构化 View 的名字指针（Func/Type/Field/Var），退化在子树里找第一个
// 非修饰符标识符叶。
func DeclNameLeaf(n *Node) *Node {
	if n == nil {
		return nil
	}
	switch v := n.View.(type) {
	case *FuncView:
		if v.Name != nil {
			return v.Name
		}
	case *TypeView:
		if v.Name != nil {
			return v.Name
		}
	case *FieldView:
		if v.Name != nil {
			return v.Name
		}
	case *VarView:
		if len(v.Names) > 0 {
			return v.Names[0]
		}
	}
	var found *Node
	frontWalk(n, func(c *Node) bool {
		if found != nil || c == nil {
			return false
		}
		if c.Kind == NIdent && c.Name != "" && !isDeclModifier(c.Name) {
			found = c
			return false
		}
		return true
	})
	return found
}

// frontWalk 深度优先遍历（内部用，避免依赖 gxcore 的同名 helper）。
func frontWalk(n *Node, fn func(*Node) bool) {
	if n == nil || !fn(n) {
		return
	}
	for _, c := range n.Children {
		frontWalk(c, fn)
	}
}
