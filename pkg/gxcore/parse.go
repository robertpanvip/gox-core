package gxcore

import (
	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// builder 持有建树过程的游标与可变状态。
type builder struct {
	toks  []compiler.Token // 去空白/注释后的有效 token（保留原始 Pos）
	src   string
	utf16 []int // 字节偏移 → UTF-16 code unit 前缀表，add 时 O(1) 查询
	nodes []Node
}

// significant 过滤横向空白与 EOF，但保留 Newline——它是 GX 的隐式语句结束符
// （Go 的 automatic semicolon insertion），parseDeclarations/simpleDecl/statement
// 都依赖它作为边界。注释也保留，由 parser 显式产出 NComment 节点。
func significant(toks []compiler.Token) []compiler.Token {
	out := make([]compiler.Token, 0, len(toks))
	for _, t := range toks {
		if t.Kind == compiler.Space || t.Kind == compiler.EOF {
			continue
		}
		out = append(out, t)
	}
	return out
}

// Parse 把 GX 源码解析为统一层级 AST。
//
// 这是结构解析（非转译）：识别声明边界、块、表达式形态，建立带稳定 nodeId 的父子树。
// 不调用 compiler 的语义分析——那是 semantics.go 的职责。错误输入不返回 error，
// 而是产出 NErrorElement 节点并尽量继续，保证编辑中间态不崩（对齐 GoParserTest 的容错用例）。
func Parse(src string) *AST {
	toks := significant(compiler.New(src).AllTokens())
	b := &builder{
		toks:  toks,
		src:   src,
		utf16: utf16Prefix(src),
		nodes: make([]Node, 0, len(toks)+8),
	}
	rootID := childNodeID(0, NFile, "", 0)
	root := Node{
		ID: rootID, Kind: NFile, Parent: -1,
		Start: 0, End: len(src), StartUTF16: 0, EndUTF16: utf16Offset(src),
	}
	b.nodes = append(b.nodes, root)
	b.parseDeclarations(0, 0, len(toks))
	// 区间闭包：结构节点的区间必须包含其整棵子树。
	// 个别 parser 分支（如 parseFunc 用 endOf(matchBraceFrom) 只算到 '{'）会让父节点
	// end 小于子节点 end，破坏 PSI/PsiBuilder 要求的严格嵌套（START/END 栈式配对）。
	// add 保证子节点下标 > 父节点，倒序一遍即可自底向上把子树区间并入父节点。
	closeNodeRanges(b.nodes)
	a := &AST{
		Nodes: b.nodes, Src: src,
		byID:    make(map[NodeID]int, len(b.nodes)),
		byStart: make(map[int]int, len(b.nodes)),
	}
	for i := range a.Nodes {
		a.byID[a.Nodes[i].ID] = i
		// 同偏移取后加入者（更内层/更具体）：PARAMETER 的 IDENT_EXPR 覆盖 PARAMETER。
		a.byStart[a.Nodes[i].Start] = i
	}
	return a
}

// closeNodeRanges 做区间闭包：保证每个父节点的区间包含其所有子树。
//
// 背景：结构 parser 的个别分支把父节点 end 算得过短（如 parseFunc 的
// endOf(matchBraceFrom) 只到 '{'），导致父 end < 子 end，破坏 PsiBuilder 所需的
// 严格嵌套。add 保证子节点下标恒 > 父节点，因此倒序遍历时子树的区间已闭包完成，
// 只需把每个节点的区间并入其直接父节点即可，一遍 O(n) 收敛。
//
// 只调整区间端点，不碰 NodeID（ID 只由 parent/kind/name/ordinal 决定），故稳定 id 不变。
func closeNodeRanges(nodes []Node) {
	for i := len(nodes) - 1; i >= 0; i-- {
		n := &nodes[i]
		p := n.Parent
		if p < 0 || p >= i {
			continue
		}
		pn := &nodes[p]
		// 并集：Start 取更小，End 取更大（byte 与 UTF-16 两套同步）
		if n.Start < pn.Start {
			pn.Start = n.Start
		}
		if n.End > pn.End {
			pn.End = n.End
		}
		if n.StartUTF16 < pn.StartUTF16 {
			pn.StartUTF16 = n.StartUTF16
		}
		if n.EndUTF16 > pn.EndUTF16 {
			pn.EndUTF16 = n.EndUTF16
		}
	}
}

// isKeyword 判断 token 是否为标识符关键字。
func (b *builder) is(i int, text string) bool {
	return i < len(b.toks) && b.toks[i].Kind == compiler.Ident && b.toks[i].Text == text
}

// isOp 判断 token 是否为运算符/标点。
func (b *builder) isOp(i int, text string) bool {
	return i < len(b.toks) && b.toks[i].Kind == compiler.Operator && b.toks[i].Text == text
}

// add 追加一个子节点并挂到父节点下。
func (b *builder) add(parent int, kind NodeKind, name string, start, end int, named, decl bool) int {
	idx := len(b.nodes)
	var ordinal int
	for _, ci := range b.nodes[parent].Children {
		c := &b.nodes[ci]
		if c.Kind == kind && c.Name == name {
			ordinal++
		}
	}
	id := childNodeID(b.nodes[parent].ID, kind, name, ordinal)
	b.nodes = append(b.nodes, Node{
		ID: id, Kind: kind, Name: name,
		Start: start, End: end,
		StartUTF16: utf16AtTable(b.utf16, start), EndUTF16: utf16AtTable(b.utf16, end),
		Parent: parent, Named: named, IsDeclaration: decl,
	})
	b.nodes[parent].Children = append(b.nodes[parent].Children, idx)
	return idx
}

// parseDeclarations 解析 [lo, hi) 范围内的顶层/块内声明序列。
func (b *builder) parseDeclarations(parent int, lo, hi int) {
	for i := lo; i < hi; {
		t := b.toks[i]
		switch {
		case t.Kind == compiler.Newline:
			i++ // 隐式语句分隔符，跳过
		case t.Kind == compiler.Comment:
			b.add(parent, NComment, "", t.Pos.Offset, t.Pos.Offset+len(t.Text), false, false)
			i++
		case b.is(i, "package"):
			i = b.parsePackage(parent, i, hi)
		case b.is(i, "import"):
			i = b.parseImport(parent, i, hi)
		case b.is(i, "pub") && i+1 < hi && b.is(i+1, "func"):
			i = b.parseFunc(parent, i, hi, true)
		case b.is(i, "func"):
			i = b.parseFunc(parent, i, hi, false)
		case b.is(i, "type") || (b.is(i, "pub") && i+1 < hi && b.is(i+1, "type")):
			// pub type X ...：parseType 仍从 `type` 起解析（其内部按 i+1 取类型名），
			// 解析完把 PUB_MODIFIER 挂到新建的 TYPE_DECL 上，供跨包导出识别。
			pubType := b.is(i, "pub")
			typeStart := i
			if pubType {
				typeStart = i + 1
			}
			pubOff := b.toks[i].Pos.Offset // pub 的字节起点（非 pub 时不用）
			declBefore := len(b.nodes)
			i = b.parseType(parent, typeStart, hi)
			if pubType {
				for k := declBefore; k < len(b.nodes); k++ {
					if b.nodes[k].Kind == NTypeDecl && b.nodes[k].Parent == parent {
						b.add(k, NPubModifier, "pub", pubOff, pubOff+3, false, false)
						break
					}
				}
			}
		case b.is(i, "enum") || (b.is(i, "pub") && i+1 < hi && b.is(i+1, "enum")):
			i = b.parseEnum(parent, i, hi)
		case b.is(i, "var"):
			i = b.parseSimpleDecl(parent, i, hi, NVarDecl, "var")
		case b.is(i, "const"):
			i = b.parseSimpleDecl(parent, i, hi, NConstDecl, "const")
		case b.is(i, "sig"):
			i = b.parseSimpleDecl(parent, i, hi, NSignalDecl, "sig")
		case b.is(i, "let"):
			i = b.parseSimpleDecl(parent, i, hi, NLetDecl, "let")
		case b.is(i, "if"):
			i = b.parseIf(parent, i, hi)
		case b.is(i, "for"):
			i = b.parseFor(parent, i, hi)
		case t.Kind == compiler.JSX: // 顶层直接出现的 JSX（return <div/> 的表达式部分另处理）
			i = b.parseJSXToken(parent, i)
		default:
			// 语句级表达式：识别 := / = / 调用 / is / ? 等。
			i = b.parseStatement(parent, i, hi)
		}
	}
}

func (b *builder) parsePackage(parent, i, hi int) int {
	start := b.toks[i].Pos.Offset
	j := i + 1
	name := ""
	if j < hi && b.toks[j].Kind == compiler.Ident {
		name = b.toks[j].Text
		j++
	}
	end := b.toks[j-1].Pos.Offset + len(b.toks[j-1].Text)
	b.add(parent, NPackageClause, name, start, end, false, false)
	return j
}

func (b *builder) parseImport(parent, i, hi int) int {
	start := b.toks[i].Pos.Offset
	// 支持 import "x" 与 import ( ... ) 两种。
	if i+1 < hi && b.isOp(i+1, "(") {
		j := b.matchParen(i+1, hi, "(", ")")
		list := b.add(parent, NImportList, "", start, b.endOf(j), false, false)
		k := i + 2
		for k < j {
			if b.toks[k].Kind == compiler.String {
				b.add(list, NImportSpec, unquote(b.toks[k].Text), b.toks[k].Pos.Offset,
					b.toks[k].Pos.Offset+len(b.toks[k].Text), false, false)
			}
			k++
		}
		return j + 1
	}
	j := i + 1
	// alias 可为标识符（含 _），也可为点导入的 `.`（Operator）。
	if j < hi && (b.toks[j].Kind == compiler.Ident || b.isOp(j, ".")) {
		j++
	}
	if j < hi && b.toks[j].Kind == compiler.String {
		b.add(parent, NImportSpec, unquote(b.toks[j].Text), start,
			b.toks[j].Pos.Offset+len(b.toks[j].Text), false, false)
		j++
	}
	return j
}

func (b *builder) parseFunc(parent, i, hi int, pub bool) int {
	start := b.toks[i].Pos.Offset
	j := i
	if pub {
		j++ // 跳过 pub
	}
	j++ // 跳过 func
	kind := NFunctionDecl
	// receiver: func (r T) name(...)
	recvStart, recvEnd := -1, -1
	if j < hi && b.isOp(j, "(") {
		kind = NMethodDecl
		endBrace := b.matchParen(j, hi, "(", ")")
		recvStart, recvEnd = b.toks[j].Pos.Offset, b.endOf(endBrace)
		j = endBrace + 1
	}
	name := ""
	nameOff, nameEnd := -1, -1
	if j < hi && b.toks[j].Kind == compiler.Ident {
		name = b.toks[j].Text
		nameOff, nameEnd = b.toks[j].Pos.Offset, b.toks[j].Pos.Offset+len(name)
		j++
	}
	fn := b.add(parent, kind, name, start, b.endOf(b.matchBraceFrom(j, hi)), true, true)
	// 函数名标识符锚点：Start=标识符偏移，与 compiler.Binding.DeclPos 对齐（语义绑定用）。
	if nameOff >= 0 {
		b.add(fn, NIdentExpr, name, nameOff, nameEnd, true, false)
	}
	if pub {
		b.add(fn, NPubModifier, "pub", start, b.toks[i].Pos.Offset+3, false, false)
	}
	if kind == NMethodDecl {
		b.add(fn, NReceiver, "", recvStart, recvEnd, false, false)
	}
	// signature: params + optional result
	if j < hi && b.isOp(j, "(") {
		endBrace := b.matchParen(j, hi, "(", ")")
		sig := b.add(fn, NSignature, "", b.toks[j].Pos.Offset, b.endOf(endBrace), false, false)
		params := b.add(sig, NParameterList, "", b.toks[j].Pos.Offset, b.endOf(endBrace), false, false)
		b.parseParams(params, j+1, endBrace)
		j = endBrace + 1
		// result: 直到 { 之前的结果类型
		resStart := j
		brace := b.matchBraceFrom(j, hi)
		if brace > j {
			for k := j; k < brace; k++ {
				if b.toks[k].Kind == compiler.Ident || b.isOp(k, "*") || b.isOp(k, "[") || b.isOp(k, "|") {
					b.add(sig, NResultList, "", b.toks[resStart].Pos.Offset, b.endOf(brace-1), false, false)
					break
				}
			}
		}
		j = brace
	}
	// body
	if j < hi && b.isOp(j, "{") {
		endBrace := b.matchBrace(j, hi)
		blk := b.add(fn, NBlock, "", b.toks[j].Pos.Offset, b.endOf(endBrace), false, false)
		b.parseDeclarations(blk, j+1, endBrace)
		j = endBrace + 1
	}
	return j
}

func (b *builder) parseType(parent, i, hi int) int {
	start := b.toks[i].Pos.Offset
	j := i + 1
	name := ""
	if j < hi && b.toks[j].Kind == compiler.Ident {
		name = b.toks[j].Text
		j++
	}
	// 泛型类型 type X[T any] struct {...}：跳过类型参数列表 [..]，使后续
	// struct/interface 判定与字段/方法解析照常进行（§10.21）。
	if j < hi && b.isOp(j, "[") {
		if close := b.matchParen(j, hi, "[", "]"); close > j {
			j = close + 1
		}
	}
	// type X struct {...} / interface {...} / <other-type>
	if j < hi && (b.is(j, "struct") || b.is(j, "interface")) {
		isStruct := b.is(j, "struct")
		kind := NInterfaceType
		if isStruct {
			kind = NStructType
		}
		brace := b.matchBraceFrom(j, hi)
		decl := b.add(parent, NTypeDecl, name, start, b.endOf(brace), true, true)
		if name != "" {
			b.add(decl, NIdentExpr, name, b.toks[i+1].Pos.Offset,
				b.toks[i+1].Pos.Offset+len(name), true, false)
		}
		spec := b.add(decl, NTypeSpec, name, start, b.endOf(brace), true, true)
		typ := b.add(spec, kind, "", b.toks[j].Pos.Offset, b.endOf(brace), false, false)
		if b.isOp(brace, "{") {
			endBrace := b.matchBrace(brace, hi)
			k := brace + 1
			pubMember := false
			pubOff := -1
			for k < endBrace {
				if b.toks[k].Kind == compiler.Newline {
					k++
					continue
				}
				// pub 修饰符：interface 方法可加 pub；struct 字段理论上也可。
				// 必须挂到方法节点上——跨包可见性判定依赖 NPubModifier 子节点。
				if b.is(k, "pub") {
					pubMember = true
					pubOff = b.toks[k].Pos.Offset
					k++
					continue
				}
				// sig 修饰符（§11.1 struct sig 字段）：`sig name TYPE`。
				// sig 是响应式修饰符，不是字段名——必须跳过它，让下一个
				// 标识符成为字段名，否则字段表会解析成 name="sig"、
				// type="name TYPE"，补全/悬停/跳转会把修饰符当成成员。
				if isStruct && b.is(k, "sig") {
					k++
					continue
				}
				if b.toks[k].Kind == compiler.Ident {
					fnameTok := k
					fname := b.toks[k].Text
					// interface 内的方法（后跟 '('）用 NMethodDecl，其余用 NFieldDecl。
					fkind := NFieldDecl
					if !isStruct && k+1 < endBrace && b.isOp(k+1, "(") {
						fkind = NMethodDecl
					}
					fend := k + 1
					for fend < endBrace && !b.isOp(fend, ";") && b.toks[fend].Kind != compiler.Newline {
						fend++
					}
					member := b.add(typ, fkind, fname, b.toks[fnameTok].Pos.Offset,
						b.endOf(fend-1), true, true)
					if pubMember && pubOff >= 0 {
						b.add(member, NPubModifier, "pub", pubOff, pubOff+3, false, false)
					}
					pubMember, pubOff = false, -1
					k = fend + 1
				} else {
					k++
				}
			}
			return endBrace + 1
		}
		return brace + 1
	}
	// 简单类型别名 type X = Y
	end := j
	for end < hi && !b.isOp(end, ";") && b.toks[end].Kind != compiler.Newline {
		end++
	}
	td := b.add(parent, NTypeDecl, name, start, b.endOf(end-1), true, true)
	if name != "" {
		b.add(td, NIdentExpr, name, b.toks[i+1].Pos.Offset,
			b.toks[i+1].Pos.Offset+len(name), true, false)
	}
	return end + 1
}

func (b *builder) parseEnum(parent, i, hi int) int {
	start := b.toks[i].Pos.Offset
	j := i
	pub := b.is(j, "pub")
	if pub {
		j++
	}
	j++ // enum
	name := ""
	if j < hi && b.toks[j].Kind == compiler.Ident {
		name = b.toks[j].Text
		j++
	}
	brace := b.matchBraceFrom(j, hi)
	decl := b.add(parent, NEnumDecl, name, start, b.endOf(brace), true, true)
	if pub {
		b.add(decl, NPubModifier, "pub", start, b.toks[i].Pos.Offset+3, false, false)
	}
	if b.isOp(brace, "{") {
		endBrace := b.matchBrace(brace, hi)
		k := brace + 1
		for k < endBrace {
			if b.toks[k].Kind == compiler.Ident {
				b.add(decl, NEnumMember, b.toks[k].Text, b.toks[k].Pos.Offset,
					b.toks[k].Pos.Offset+len(b.toks[k].Text), true, true)
			}
			k++
		}
		return endBrace + 1
	}
	return j
}

func (b *builder) parseSimpleDecl(parent, i, hi int, kind NodeKind, kw string) int {
	start := b.toks[i].Pos.Offset
	j := i + 1
	name := ""
	if j < hi && b.toks[j].Kind == compiler.Ident {
		name = b.toks[j].Text
		j++
	}
	end := j
	for end < hi && !b.isOp(end, ";") && b.toks[end].Kind != compiler.Newline {
		end++
	}
	n := b.add(parent, kind, name, start, b.endOf(end-1), name != "", name != "")
	if name != "" {
		b.add(n, NIdentExpr, name, b.toks[i+1].Pos.Offset,
			b.toks[i+1].Pos.Offset+len(name), true, false)
	}
	// 类型标注：名字之后、`=` 之前是类型位置（如 `var _ *T` 的 `*T`）。为其中的
	// 类型标识符建引用节点，使光标落在类型名或前缀 `*` 上能解析到类型声明
	// （对标 gopls definition/nearby.txt）。此前类型标注完全未建节点，`*` 会命中
	// 覆盖整行的声明名。compiler.Bind 已为 type 声明建 BkType 绑定且 ResolveAt
	// 能在类型位置解析，故这里只补 AST 节点，不触碰编译器语义。
	eq := b.findOp(j, end, "=")
	typeHi := end
	if eq >= 0 {
		typeHi = eq
	}
	b.parseTypeAnnotationRefs(n, j, typeHi)

	// 右值：= 之后的部分做表达式结构识别（call/template/JSX/error-prop 等）。
	if eq >= 0 {
		b.parseExprRange(n, eq+1, end)
	}
	return end + 1
}

// parseTypeAnnotationRefs 为声明的类型标注建 NIdentExpr 引用节点（语义层据此建
// ref→def 边）。扫描 [lo,hi) 内每个有效类型标识符并建节点，覆盖复合类型：
//   - *T / []T / [N]T → T
//   - pkg.T          → T（跳过包别名 pkg，其后的 '.' 表明是限定名）
//   - map[K]V        → K 与 V 都建节点（§10.21）
//   - chan T / <-chan T / chan<- T → T
//   - Box[int]       → 构造子 Box 与实参 int 都建节点（§10.21）
//
// 旧实现只取「最后一个」标识符，`map[K]V` 只覆盖 V、泛型 `Box[int]` 只覆盖
// int（构造子 Box 无节点，光标落在 Box 上只能靠 nearby 侥幸跳转、rename/
// references 不完整）。现按标识符逐个建节点，跳过关键字与包别名。
//
// 节点范围精确覆盖类型名本身（不含 `*` 前缀）——references/rename 的编辑范围
// 必须落在标识符上，否则 rename `var b *T` 会把 `*T` 整段替换而丢失指针语义。
// 光标落在 `*` 上的 nearby 跳转由 Query.nodeAt 的邻近查找单独处理。
// 内置类型（int/string/…）也建节点，但语义层无声明可解析，Definition 自然 miss。
func (b *builder) parseTypeAnnotationRefs(parent, lo, hi int) {
	for k := lo; k < hi; k++ {
		tk := b.toks[k]
		if tk.Kind != compiler.Ident || tk.Text == "_" || isKeyword(tk.Text) {
			continue
		}
		// map / chan 是类型构造关键字（未收录进 isKeyword），跳过。
		if tk.Text == "map" || tk.Text == "chan" {
			continue
		}
		// 后跟 '.' 的标识符是包别名（f.Thing 的 f），跳过——语义层由
		// workspace 的跨包 selector 解析，不需在其上建本地类型引用。
		if k+1 < hi && b.isOp(k+1, ".") {
			continue
		}
		start := tk.Pos.Offset
		b.add(parent, NIdentExpr, tk.Text, start, start+len(tk.Text), true, false)
	}
}

// parseParams 为参数列表建 NParameter + NIdentExpr（名字锚点，供语义绑定）。
// 参数间以 ',' 分隔；每段第一个 Ident 视为参数名。
func (b *builder) parseParams(parent, lo, hi int) {
	segStart := lo
	for k := lo; k <= hi; k++ {
		if k < hi && !b.isOp(k, ",") && b.toks[k].Kind != compiler.Newline {
			continue
		}
		if k > segStart {
			for m := segStart; m < k && m < hi; m++ {
				if b.toks[m].Kind == compiler.Ident {
					name := b.toks[m].Text
					pn := b.add(parent, NParameter, name, b.toks[segStart].Pos.Offset,
						b.endOf(k-1), true, true)
					b.add(pn, NIdentExpr, name, b.toks[m].Pos.Offset,
						b.toks[m].Pos.Offset+len(name), true, false)
					break
				}
			}
		}
		segStart = k + 1
	}
}

// findOp 在 [lo,hi) 找第一个匹配 text 的 operator token，返回下标或 -1。
func (b *builder) findOp(lo, hi int, text string) int {
	for k := lo; k < hi; k++ {
		if b.isOp(k, text) {
			return k
		}
	}
	return -1
}

func (b *builder) parseIf(parent, i, hi int) int {
	start := b.toks[i].Pos.Offset
	j := i + 1
	// 条件直到 {
	brace := b.matchBraceFrom(j, hi)
	cond := b.add(parent, NIfStmt, "", start, b.endOf(brace), false, false)
	// is 类型守卫
	for k := j; k < brace; k++ {
		if b.is(k, "is") {
			b.add(cond, NTypeGuard, "", b.toks[k].Pos.Offset, b.endOf(brace-1), false, false)
			break
		}
	}
	if brace < hi && b.isOp(brace, "{") {
		endBrace := b.matchBrace(brace, hi)
		blk := b.add(cond, NBlock, "", b.toks[brace].Pos.Offset, b.endOf(endBrace), false, false)
		b.parseDeclarations(blk, brace+1, endBrace)
		return endBrace + 1
	}
	return brace
}

func (b *builder) parseFor(parent, i, hi int) int {
	start := b.toks[i].Pos.Offset
	j := i + 1
	// for header 可含分号（`for i:=0; i<10; i++`），matchBraceFrom 遇分号即停，
	// 会把 body 丢掉。这里用 for 专用匹配：跳过 header 分号，只在同一行内找 `{`。
	brace := b.matchForBrace(j, hi)
	end := brace
	if brace < hi && b.isOp(brace, "{") {
		end = b.matchBrace(brace, hi)
	}
	stmt := b.add(parent, NForStmt, "", start, b.endOf(end), false, false)
	// for 关键字锚点：供控制流高亮定位（对标 gopls highlight.txt 的 forDecl）。
	b.add(stmt, NIdentExpr, "for", start, b.endOf(i), true, false)
	if brace < hi && b.isOp(brace, "{") {
		blk := b.add(stmt, NBlock, "", b.toks[brace].Pos.Offset, b.endOf(end), false, false)
		b.parseDeclarations(blk, brace+1, end)
		return end + 1
	}
	return brace
}

// matchForBrace 为 for header 专用：从 i 起跳过表达式与分号，在同一行内找第一个
// `{` 并配平；遇换行仍未找到则返回换行下标（无 body）。与普通 matchBraceFrom
// 的区别仅在于不把 `;` 当语句边界。
func (b *builder) matchForBrace(i, hi int) int {
	for k := i; k < hi; k++ {
		if b.isOp(k, "{") {
			return k
		}
		if b.toks[k].Kind == compiler.Newline {
			return k
		}
	}
	return hi
}

func (b *builder) parseStatement(parent, i, hi int) int {
	t := b.toks[i]
	start := t.Pos.Offset
	// 找到语句边界（; 或换行）。
	end := i + 1
	for end < hi && !b.isOp(end, ";") && b.toks[end].Kind != compiler.Newline {
		end++
	}
	// 控制流跳转语句：break/continue 建命名锚点，供控制流高亮关联到最近包围的
	// for（对标 gopls highlight.txt）。它们是关键字（isKeyword=true），不会被
	// parseExprRange 当变量引用，故此处显式建 Named 锚点。
	if t.Kind == compiler.Ident && (t.Text == "break" || t.Text == "continue") {
		b.add(parent, NIdentExpr, t.Text, start, b.endOf(i), true, false)
		return end + 1
	}
	// := 短声明
	for k := i; k < end; k++ {
		if b.isOp(k, ":=") && k > i {
			name := b.toks[k-1].Text
			n := b.add(parent, NShortVarDecl, name, start, b.endOf(end-1), true, true)
			b.add(n, NIdentExpr, name, b.toks[k-1].Pos.Offset,
				b.toks[k-1].Pos.Offset+len(name), true, false)
			b.parseExprRange(n, k+1, end)
			return end + 1
		}
	}
	// 普通表达式语句
	b.parseExprRange(parent, i, end)
	return end + 1
}

// parseExprRange 在 [lo,hi) 内做表达式级结构识别：call/selector/lambda/error-prop/
// template/JSX/is-guard/union。只在结构层标注，不解析表达式语义（那是 semantics.go）。
func (b *builder) parseExprRange(parent, lo, hi int) {
	expr := b.add(parent, NExpr, "", b.toks[lo].Pos.Offset, b.endOf(hi-1), false, false)
	for k := lo; k < hi; k++ {
		tk := b.toks[k]
		// 每个标识符都建 NIdentExpr 锚点（语义绑定用 ResolveAt(name, offset)）。
		// 关键字（return/if/is 等）与类型名不建，避免误绑。
		if tk.Kind == compiler.Ident && !isKeyword(tk.Text) && !isTypeName(tk.Text) {
			b.add(expr, NIdentExpr, tk.Text, tk.Pos.Offset,
				tk.Pos.Offset+len(tk.Text), true, false)
		}
		switch {
		case tk.Kind == compiler.Ident && k+1 < hi && b.isOp(k+1, "("):
			b.add(expr, NCallExpr, tk.Text, tk.Pos.Offset, b.endOf(b.matchParen(k+1, hi, "(", ")")), true, false)
		case b.is(k, "is"):
			b.add(expr, NTypeGuard, "", tk.Pos.Offset, tk.Pos.Offset+2, false, false)
		case b.isOp(k, "=>"):
			b.add(expr, NLambdaExpr, "", tk.Pos.Offset, tk.Pos.Offset+2, false, false)
		case b.isOp(k, "?"):
			b.add(expr, NErrorProp, "", tk.Pos.Offset, tk.Pos.Offset+1, false, false)
		case b.isOp(k, "|"):
			b.add(expr, NUnionType, "", tk.Pos.Offset, tk.Pos.Offset+1, false, false)
		case tk.Kind == compiler.Template:
			b.parseTemplate(expr, k)
		case tk.Kind == compiler.JSX:
			b.parseJSXTokenAt(expr, k)
		}
	}
}

// isKeyword 判断是否为 GX/Go 关键字（不作为引用锚点）。
func isKeyword(s string) bool {
	switch s {
	case "return", "if", "else", "for", "range", "func", "type", "var", "const",
		"enum", "sig", "let", "pub", "import", "package", "is", "struct", "interface",
		"go", "defer", "switch", "case", "default", "break", "continue", "nil", "true", "false":
		return true
	}
	return false
}

// isTypeName 判断是否为内建类型名（不作为变量引用锚点）。
func isTypeName(s string) bool {
	switch s {
	case "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64",
		"float32", "float64", "string", "bool", "byte", "rune", "any", "error":
		return true
	}
	return false
}

func (b *builder) parseTemplate(parent, i int) {
	t := b.toks[i]
	n := b.add(parent, NTemplateExpr, "", t.Pos.Offset, t.Pos.Offset+len(t.Text), false, false)
	// ${...} 插值：在原文上扫 ${ 配对 }，建 INTERPOLATION 节点。
	text := t.Text
	base := t.Pos.Offset
	for k := 0; k+1 < len(text); k++ {
		if text[k] == '$' && text[k+1] == '{' {
			depth, e := 1, k+2
			for e < len(text) && depth > 0 {
				if text[e] == '{' {
					depth++
				} else if text[e] == '}' {
					depth--
				}
				e++
			}
			b.add(n, NInterpolation, "", base+k, base+e, false, false)
			k = e - 1
		}
	}
}

func (b *builder) parseJSXToken(parent, i int) int {
	n := b.add(parent, NJSXElement, "", b.toks[i].Pos.Offset,
		b.toks[i].Pos.Offset+len(b.toks[i].Text), false, false)
	b.parseJSXInto(n, b.toks[i].Text, b.toks[i].Pos.Offset)
	return i + 1
}

func (b *builder) parseJSXTokenAt(parent, i int) {
	b.parseJSXToken(parent, i)
}

// parseJSXInto 对一个 JSX token 的原文做轻量结构分解（属性/文本/For 指令）。
// JSX 在 lexer 中是整块 token，这里只做结构级标注，不解析表达式语义。
func (b *builder) parseJSXInto(parent int, text string, base int) {
	tag := jsxTagName(text)
	if tag == "For" {
		b.nodes[parent].Kind = NJSXFor
	}
	for k := 0; k < len(text); k++ {
		if text[k] == '<' && k+1 < len(text) && text[k+1] != '/' && text[k+1] != '>' {
			// 子标签内部：跳过（整块 token 内嵌套标签以文本形态呈现）
		}
		// 属性 name= 或 name?=
		if isIdentByte(text[k]) && (k == 0 || !isIdentByte(text[k-1])) {
			e := k
			for e < len(text) && isIdentByte(text[e]) {
				e++
			}
			name := text[k:e]
			if e < len(text) && text[e] == '=' {
				b.add(parent, NJSXAttribute, name, base+k, base+e+1, true, false)
			}
			k = e - 1
		}
	}
	// 文本内容：> 与 < 之间的非空文本
	for k := 0; k < len(text); k++ {
		if text[k] == '>' {
			s := k + 1
			e := s
			for e < len(text) && text[e] != '<' {
				e++
			}
			chunk := text[s:e]
			if len(chunk) > 0 && !isAllSpace(chunk) {
				b.add(parent, NJSXText, "", base+s, base+e, false, false)
			}
			k = e - 1
		}
	}
}

// --- 括号配平辅助（容错：未闭合时返回 hi，不越界）---

func (b *builder) matchParen(i, hi int, open, closeTok string) int {
	if i >= hi || !b.isOp(i, open) {
		return i
	}
	depth := 0
	for k := i; k < hi; k++ {
		if b.isOp(k, open) {
			depth++
		} else if b.isOp(k, closeTok) {
			depth--
			if depth == 0 {
				return k
			}
		}
	}
	return hi // 未闭合，容错到末尾
}

func (b *builder) matchBrace(i, hi int) int { return b.matchParen(i, hi, "{", "}") }

// matchBraceFrom 从 i 起找第一个 { 并配平，返回 { 的下标；找不到返回 hi。
func (b *builder) matchBraceFrom(i, hi int) int {
	for k := i; k < hi; k++ {
		if b.isOp(k, "{") {
			return k
		}
		// 遇到语句边界仍未找到 {，视为无体声明。
		if b.isOp(k, ";") || b.toks[k].Kind == compiler.Newline {
			return k
		}
	}
	return hi
}

func (b *builder) endOf(i int) int {
	if i < 0 || i >= len(b.toks) {
		if len(b.toks) > 0 {
			return b.toks[len(b.toks)-1].Pos.Offset + len(b.toks[len(b.toks)-1].Text)
		}
		return 0
	}
	return b.toks[i].Pos.Offset + len(b.toks[i].Text)
}

// --- 小工具 ---

func unquote(s string) string {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return s[1 : len(s)-1]
	}
	return s
}

func isIdentByte(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func isAllSpace(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != ' ' && s[i] != '\t' && s[i] != '\n' && s[i] != '\r' {
			return false
		}
	}
	return true
}

func jsxTagName(text string) string {
	i := 0
	for i < len(text) && (text[i] == '<' || text[i] == '/') {
		i++
	}
	s := i
	for i < len(text) && isIdentByte(text[i]) {
		i++
	}
	return text[s:i]
}
