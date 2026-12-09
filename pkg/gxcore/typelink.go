package gxcore

import (
	"strings"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// typelink.go —— 基于已有类型信息的轻量类型图（docs/24 §10.14）。
//
// 目标：补齐「跨函数返回值」与「方法调用跨包 receiver」两个编辑器场景：
//   - `t := makeThing()` 的 t 类型由 compiler.Bindings 的 FuncResult 推断；
//   - `var t f.Thing; t.DoWork()` 的 DoWork 需跨包解析到 f 包的 pub 方法声明。
//
// 原则：不重造类型检查器。变量/函数返回类型直接取 compiler.Bindings.Type /
// FuncResult（这些已在短变量声明、var 标注、函数调用中推断好了）；本文件只补
// 「类型名 → 方法声明」的映射与调用点反向边，且只认显式 pub 的跨包方法。

type typeKey struct {
	pkg  string
	name string
}

type methodKey struct {
	recv typeKey
	name string
}

type typeDeclInfo struct {
	key     typeKey
	kind    string // interface / struct / alias
	anchor  int
	end     int
	fileLoc FileLoc
	endLoc  FileLoc
	methods map[string]*methodInfo // 接口内声明的方法
	fields  map[string]string      // struct 字段名 → 类型文本（链式 receiver 用）
	aliasTo string                 // `type A = B` 中的 B 类型文本（kind=alias 且为纯别名时）
}

type methodInfo struct {
	key     methodKey
	recv    typeKey
	name    string
	anchor  int
	end     int
	fileLoc FileLoc
	endLoc  FileLoc
	pub     bool
	role    SymbolRole
}

type wsTypeIndex struct {
	types   map[string]*typeDeclInfo
	methods map[string]map[string]*methodInfo // 接收者类型名 → 方法名 → 声明
}

// buildTypeIndex 从联合 AST 建类型/方法索引。名字锚点取已有 NIdentExpr，
// 保证 Definition/Rename 的编辑区间与声明名严格一致。
func buildTypeIndex(g *wsGroup) *wsTypeIndex {
	idx := &wsTypeIndex{
		types:   map[string]*typeDeclInfo{},
		methods: map[string]map[string]*methodInfo{},
	}
	nodes := g.q.AST.Nodes
	children := make([][]int, len(nodes))
	for j := range nodes {
		p := nodes[j].Parent
		if p >= 0 && p < len(nodes) {
			children[p] = append(children[p], j)
		}
	}

	// 第一遍：类型声明。
	for i := range nodes {
		n := &nodes[i]
		if n.Kind != NTypeDecl || n.Name == "" || !n.IsDeclaration {
			continue
		}
		kind := typeKindAt(nodes, children, i)
		as, ae, ok := nameAnchor(nodes, children[i], n.Name)
		if !ok {
			continue
		}
		idx.types[n.Name] = &typeDeclInfo{
			key:     typeKey{pkg: g.identity, name: n.Name},
			kind:    kind,
			anchor:  as,
			end:     ae,
			fileLoc: g.fileLoc(as),
			endLoc:  g.fileLoc(ae),
			methods: map[string]*methodInfo{},
			fields:  map[string]string{},
		}
		if kind == "alias" {
			idx.types[n.Name].aliasTo = aliasTargetOf(g.src, n.Start, n.End)
		}
	}

	// 第二遍：方法声明（具名 receiver 方法 + 接口内方法）。
	for i := range nodes {
		n := &nodes[i]
		if n.Kind != NMethodDecl || n.Name == "" || !n.IsDeclaration {
			continue
		}
		pub := hasPubChild(nodes, children[i])
		if td := enclosingInterface(nodes, n.Parent, idx); td != nil {
			// 接口方法节点本身就是精确锚点（parser 未额外挂 NIdentExpr）。
			mi := &methodInfo{
				key:     methodKey{recv: td.key, name: n.Name},
				recv:    td.key,
				name:    n.Name,
				anchor:  n.Start,
				end:     n.End,
				fileLoc: g.fileLoc(n.Start),
				endLoc:  g.fileLoc(n.End),
				pub:     pub,
				role:    RoleFunction,
			}
			td.methods[n.Name] = mi
			idx.addMethod(mi)
			continue
		}
		recvName := receiverTypeName(g.src, nodes, children[i])
		if recvName == "" {
			continue
		}
		as, ae, ok := nameAnchor(nodes, children[i], n.Name)
		if !ok {
			continue
		}
		mi := &methodInfo{
			key:     methodKey{recv: typeKey{pkg: g.identity, name: recvName}, name: n.Name},
			recv:    typeKey{pkg: g.identity, name: recvName},
			name:    n.Name,
			anchor:  as,
			end:     ae,
			fileLoc: g.fileLoc(as),
			endLoc:  g.fileLoc(ae),
			pub:     pub,
			role:    RoleFunction,
		}
		idx.addMethod(mi)
	}

	// 第三遍：struct 字段（字段名 → 类型文本），供链式 receiver `b.inner.Method()`。
	for i := range nodes {
		n := &nodes[i]
		if n.Kind != NFieldDecl || n.Name == "" || n.Start < 0 || n.End > len(g.src) {
			continue
		}
		owner := enclosingTypeDecl(nodes, n.Parent)
		if owner == "" || idx.types[owner] == nil {
			continue
		}
		toks := compiler.New(g.src[n.Start:n.End]).AllTokens()
		if len(toks) < 2 {
			continue
		}
		// 字段文本形如 `inner f.Thing`：第 0 个 token 是字段名，其后为类型文本。
		var b strings.Builder
		for _, t := range toks[1:] {
			if t.Kind == compiler.Newline {
				break
			}
			b.WriteString(t.Text)
		}
		if typ := strings.TrimSpace(b.String()); typ != "" {
			idx.types[owner].fields[n.Name] = typ
		}
	}
	return idx
}

// enclosingTypeDecl 沿父链找最近的 NTypeDecl 名字。
func enclosingTypeDecl(nodes []Node, parent int) string {
	for p := parent; p >= 0 && p < len(nodes); p = nodes[p].Parent {
		if nodes[p].Kind == NTypeDecl && nodes[p].Name != "" {
			return nodes[p].Name
		}
	}
	return ""
}

// aliasTargetOf 从 `type A = B` 声明文本取别名目标类型文本 B；无 '=' 返回空串
// （`type A int` 是定义新类型，不是别名）。
func aliasTargetOf(src string, start, end int) string {
	if start < 0 || end > len(src) || start >= end {
		return ""
	}
	toks := compiler.New(src[start:end]).AllTokens()
	for i, t := range toks {
		if t.Text == "=" && i+1 < len(toks) {
			var b strings.Builder
			for _, nt := range toks[i+1:] {
				if nt.Kind == compiler.Newline {
					break
				}
				b.WriteString(nt.Text)
			}
			return strings.TrimSpace(b.String())
		}
	}
	return ""
}

// typeKindAt 判定类型声明的底层类别。层级是 NTypeDecl → NTypeSpec →
// (NInterfaceType | NStructType)，需下探一层；早期只看直接子节点会把所有
// interface/struct 误判为 alias（§10.15 修）。
func typeKindAt(nodes []Node, children [][]int, i int) string {
	kind := "alias"
	for _, c := range children[i] {
		switch nodes[c].Kind {
		case NInterfaceType:
			return "interface"
		case NStructType:
			return "struct"
		case NTypeSpec:
			for _, g := range children[c] {
				switch nodes[g].Kind {
				case NInterfaceType:
					return "interface"
				case NStructType:
					return "struct"
				}
			}
		}
	}
	return kind
}

func (idx *wsTypeIndex) addMethod(mi *methodInfo) {
	if idx.methods[mi.recv.name] == nil {
		idx.methods[mi.recv.name] = map[string]*methodInfo{}
	}
	idx.methods[mi.recv.name][mi.name] = mi
}

func nameAnchor(nodes []Node, kids []int, name string) (int, int, bool) {
	for _, c := range kids {
		if c < 0 || c >= len(nodes) {
			continue
		}
		n := &nodes[c]
		if n.Kind == NIdentExpr && n.Name == name {
			return n.Start, n.End, true
		}
	}
	return 0, 0, false
}

func hasPubChild(nodes []Node, kids []int) bool {
	for _, c := range kids {
		if c >= 0 && c < len(nodes) && nodes[c].Kind == NPubModifier {
			return true
		}
	}
	return false
}

// enclosingInterface 沿父链找 NInterfaceType；遇到函数声明则停止（避免在函数体里
// 把嵌套方法误判为接口方法）。
func enclosingInterface(nodes []Node, parent int, idx *wsTypeIndex) *typeDeclInfo {
	for p := parent; p >= 0 && p < len(nodes); p = nodes[p].Parent {
		switch nodes[p].Kind {
		case NFunctionDecl:
			return nil
		case NInterfaceType:
			for q := p; q >= 0 && q < len(nodes); q = nodes[q].Parent {
				if nodes[q].Kind == NTypeDecl && nodes[q].Name != "" {
					if td := idx.types[nodes[q].Name]; td != nil {
						return td
					}
				}
			}
			return nil
		}
	}
	return nil
}

// receiverTypeName 从 NReceiver 的子节点区间取接收者类型名：`(t *Thing)` → Thing。
func receiverTypeName(src string, nodes []Node, kids []int) string {
	for _, c := range kids {
		if c < 0 || c >= len(nodes) || nodes[c].Kind != NReceiver {
			continue
		}
		r := nodes[c]
		if r.Start < 0 || r.End > len(src) {
			continue
		}
		toks := compiler.New(src[r.Start:r.End]).AllTokens()
		last := ""
		for _, t := range toks {
			if t.Kind == compiler.Ident && !isKeyword(t.Text) && !isTypeName(t.Text) {
				last = t.Text
			}
		}
		return last
	}
	return ""
}

// resolveTypeRef 把绑定里的类型文本解析为 (package, typeName)。
// 支持 `T`、`*T`、`[]T`、`f.T`、点导入裸名，并展开 `type A = B` 别名。
func (w *Workspace) resolveTypeRef(g *wsGroup, typeText string, off int) *typeKey {
	return w.resolveTypeRefDepth(g, typeText, off, map[typeKey]bool{})
}

func (w *Workspace) resolveTypeRefDepth(g *wsGroup, typeText string, off int, seen map[typeKey]bool) *typeKey {
	t := strings.TrimSpace(typeText)
	t = strings.TrimLeft(t, "*[] ")
	t = strings.TrimSpace(t)
	if t == "" || strings.HasPrefix(t, "func") {
		return nil
	}
	var key *typeKey
	if i := strings.LastIndex(t, "."); i >= 0 {
		alias := strings.TrimSpace(t[:i])
		name := strings.TrimSpace(t[i+1:])
		pkg := ""
		if bd := g.q.Sema.bindings.ResolveAt(alias, compiler.Pos{Offset: off}); bd != nil && bd.ImportPath != "" {
			if tg := w.groupForImportPath(bd.ImportPath); tg != nil {
				pkg = tg.identity
			}
		}
		if pkg == "" {
			pkg = alias
		}
		if w.types[pkg] == nil || w.types[pkg].types[name] == nil {
			return nil
		}
		key = &typeKey{pkg: pkg, name: name}
	} else {
		name := strings.Trim(t, "[] ")
		if w.types[g.identity] != nil && w.types[g.identity].types[name] != nil {
			key = &typeKey{pkg: g.identity, name: name}
		} else {
			for _, path := range g.dotImports {
				if tg := w.groupForImportPath(path); tg != nil {
					if w.types[tg.identity] != nil && w.types[tg.identity].types[name] != nil {
						key = &typeKey{pkg: tg.identity, name: name}
						break
					}
				}
			}
		}
	}
	if key == nil {
		return nil
	}
	// 展开纯别名（type A = B）：解析到目标类型，带访问集合防环。别名目标文本
	// 在别名声明所在 package 的上下文里解析（f.T 的 import 绑定来自该 group）。
	if seen[*key] {
		return nil
	}
	td := w.types[key.pkg].types[key.name]
	if td != nil && td.aliasTo != "" {
		seen[*key] = true
		dg := w.groups[key.pkg]
		if dg == nil {
			dg = g
		}
		return w.resolveTypeRefDepth(dg, td.aliasTo, td.anchor, seen)
	}
	return key
}

// receiverBeforeDot 取 selector 左侧接收者标识符及其偏移。
func receiverBeforeDot(src string, selStart int) (name string, off int, ok bool) {
	j := selStart - 1
	for j >= 0 && (src[j] == ' ' || src[j] == '\t' || src[j] == '\n') {
		j--
	}
	if j < 0 || src[j] != '.' {
		return "", 0, false
	}
	j--
	for j >= 0 && (src[j] == ' ' || src[j] == '\t' || src[j] == '\n') {
		j--
	}
	e := j + 1
	for j >= 0 && isIdentByte(src[j]) {
		j--
	}
	if e <= j+1 {
		return "", 0, false
	}
	return src[j+1 : e], j + 1, true
}

// receiverTypeKeyAt 解析 selector 点左侧的接收者类型（点偏移 dotPos）。
// 支持三种形态（§10.16）：
//   - `t.M()`         简单变量/参数：Bindings.Type；
//   - `makeThing().M()` 调用链：函数名 → FuncResult；
//   - `b.inner.M()`   字段链：接收者类型 → struct 字段类型表。
func (w *Workspace) receiverTypeKeyAt(g *wsGroup, dotPos int, seen map[typeKey]bool) *typeKey {
	src := g.src
	// 跳过点左侧空白，取紧邻 token 的右端。
	j := dotPos - 1
	for j >= 0 && (src[j] == ' ' || src[j] == '\t' || src[j] == '\n') {
		j--
	}
	if j < 0 {
		return nil
	}
	// 形态2：调用链 `f()` — 点前是 ')'，向左匹配 '(' 取函数名。
	if src[j] == ')' {
		depth := 0
		k := j
		for k >= 0 {
			if src[k] == ')' {
				depth++
			} else if src[k] == '(' {
				depth--
				if depth == 0 {
					break
				}
			}
			k--
		}
		if k < 0 {
			return nil
		}
		// '(' 前是函数名标识符。
		e := k - 1
		for e >= 0 && (src[e] == ' ' || src[e] == '\t') {
			e--
		}
		s := e
		for s >= 0 && isIdentByte(src[s]) {
			s--
		}
		if s >= e {
			return nil
		}
		fname := src[s+1 : e+1]
		ret := g.q.Sema.bindings.FuncResult(fname)
		if ret == "" {
			return nil
		}
		return w.resolveTypeRefDepth(g, ret, s+1, seen)
	}
	// 形态1/3：点前是标识符（字段名或变量名）。
	e := j + 1
	s := j
	for s >= 0 && isIdentByte(src[s]) {
		s--
	}
	s++ // 跳回标识符首字节
	if s >= e {
		return nil
	}
	name := src[s:e]
	nameOff := s
	// 形态3：标识符左侧还有点（`b.inner` 的 inner）→ 字段链。
	k := s - 1
	for k >= 0 && (src[k] == ' ' || src[k] == '\t') {
		k--
	}
	if k >= 0 && src[k] == '.' {
		recvKey := w.receiverTypeKeyAt(g, k, seen)
		if recvKey == nil {
			return nil
		}
		idx := w.types[recvKey.pkg]
		if idx == nil || idx.types[recvKey.name] == nil {
			return nil
		}
		fieldType := idx.types[recvKey.name].fields[name]
		if fieldType == "" {
			return nil
		}
		return w.resolveTypeRefDepth(w.groupsOr(recvKey.pkg, g), fieldType, nameOff, seen)
	}
	// 形态1：简单变量/参数。
	bd := g.q.Sema.bindings.ResolveAt(name, compiler.Pos{Offset: nameOff})
	if bd == nil || bd.Type == "" {
		return nil
	}
	return w.resolveTypeRefDepth(g, bd.Type, nameOff, seen)
}

// groupsOr 取 pkg 对应 group，缺省回退 g。
func (w *Workspace) groupsOr(pkg string, g *wsGroup) *wsGroup {
	if dg := w.groups[pkg]; dg != nil {
		return dg
	}
	return g
}

type methodTarget struct {
	info     *methodInfo
	selStart int
	selEnd   int
}

// resolveMethodCall 把光标处 `recv.Method(` 解析到方法声明。
// 接收者类型来自 compiler.Bindings.Type（已覆盖跨函数返回值推断），
// 方法声明来自 typeIndex（已覆盖接口方法与跨包 pub 方法）。
func (w *Workspace) resolveMethodCall(g *wsGroup, off int) *methodTarget {
	if g == nil || off < 0 || off >= len(g.src) {
		return nil
	}
	name, ss, se, ok := bareIdentAt(g.src, off)
	if !ok || !prevNonSpaceIsDot(g.src, ss) {
		return nil
	}
	p := se
	for p < len(g.src) && (g.src[p] == ' ' || g.src[p] == '\t') {
		p++
	}
	if p >= len(g.src) || g.src[p] != '(' {
		return nil
	}
	// 点位置：ss 前 skipping 空白即为 '.'。
	dot := ss - 1
	for dot >= 0 && (g.src[dot] == ' ' || g.src[dot] == '\t') {
		dot--
	}
	key := w.receiverTypeKeyAt(g, dot, map[typeKey]bool{})
	if key == nil {
		return nil
	}
	idx := w.types[key.pkg]
	if idx == nil || idx.methods[key.name] == nil {
		return nil
	}
	mi := idx.methods[key.name][name]
	if mi == nil {
		return nil
	}
	if key.pkg != g.identity && !mi.pub {
		return nil // 私有方法对导入方不可见
	}
	return &methodTarget{info: mi, selStart: ss, selEnd: se}
}

func (w *Workspace) methodDefinition(uri string, line, byteCol int) *FileDef {
	g := w.groupFor(uri)
	if g == nil {
		return nil
	}
	off, ok := g.globalOffset(uri, line, byteCol)
	if !ok {
		return nil
	}
	ct := w.resolveMethodCall(g, off)
	if ct == nil {
		return nil
	}
	mi := ct.info
	return &FileDef{Loc: mi.fileLoc, End: mi.endLoc, Name: mi.name, Role: mi.role}
}

func (w *Workspace) methodReferences(uri string, line, byteCol int) []FileRange {
	g := w.groupFor(uri)
	if g == nil {
		return nil
	}
	off, ok := g.globalOffset(uri, line, byteCol)
	if !ok {
		return nil
	}
	ct := w.resolveMethodCall(g, off)
	if ct == nil {
		return nil
	}
	return w.methodCallRefsTo(ct.info)
}

func (w *Workspace) methodRenameTarget(uri string, line, byteCol int) *FileRenameTarget {
	g := w.groupFor(uri)
	if g == nil {
		return nil
	}
	off, ok := g.globalOffset(uri, line, byteCol)
	if !ok {
		return nil
	}
	ct := w.resolveMethodCall(g, off)
	if ct == nil {
		return nil
	}
	mi := ct.info
	return &FileRenameTarget{
		Name:      mi.name,
		DeclRange: FileRange{Start: mi.fileLoc, End: mi.endLoc},
		RefRanges: w.methodCallRefsTo(mi),
	}
}

// methodCallRefsTo 遍历所有 group 的 NCallExpr，收集解析到同一方法声明的调用点。
func (w *Workspace) methodCallRefsTo(target *methodInfo) []FileRange {
	out := []FileRange{}
	for _, g := range w.groups {
		for i := range g.q.AST.Nodes {
			n := &g.q.AST.Nodes[i]
			if n.Kind != NCallExpr || n.Name != target.name || !prevNonSpaceIsDot(g.src, n.Start) {
				continue
			}
			ct := w.resolveMethodCall(g, n.Start)
			if ct == nil || ct.info != target {
				continue
			}
			out = append(out, FileRange{Start: g.fileLoc(ct.selStart), End: g.fileLoc(ct.selEnd)})
		}
	}
	return out
}

// methodInfoAt 返回光标命中的方法声明（供从声明侧查引用/rename）。
// off 是 g 拼接源码内的字节偏移；各 group 的拼接源码都从 0 计偏移，同名包
// 相同源码的 anchor 会碰撞，故必须限定在光标所属 group 的类型索引内查找。
func (w *Workspace) methodInfoAt(g *wsGroup, off int) *methodInfo {
	if g == nil {
		return nil
	}
	idx := w.types[g.identity]
	if idx == nil {
		return nil
	}
	for _, td := range idx.types {
		for _, mi := range td.methods {
			if mi.anchor <= off && off < mi.end {
				return mi
			}
		}
	}
	for _, mm := range idx.methods {
		for _, mi := range mm {
			if mi.anchor <= off && off < mi.end {
				return mi
			}
		}
	}
	return nil
}
