package gxcore

import (
	"strings"

	"github.com/robertpanvip/gox-core/pkg/compiler"
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// typelink.go —— 基于已有类型信息的轻量类型图（docs/24 §10.14）。
//
// 目标：补齐「跨函数返回值」与「方法调用跨包 receiver」两个编辑器场景：
//   - `t := makeThing()` 的 t 类型由 compiler 语义绑定（frontbindings.FuncResult）推断；
//   - `var t f.Thing; t.DoWork()` 的 DoWork 需跨包解析到 f 包的 pub 方法声明。
//
// 原则：不重造类型检查器。变量/函数返回类型直接取 compiler 语义绑定 Type /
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
	sig     string // 规范化签名（参数类型序列 + 返回类型），供 implements 精确匹配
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

// buildTypeIndex 从联合 AST 建类型/方法索引。名字锚点取 compiler 声明名叶，
// 保证 Definition/Rename 的编辑区间与声明名严格一致。
func buildTypeIndex(g *wsGroup) *wsTypeIndex {
	idx := &wsTypeIndex{
		types:   map[string]*typeDeclInfo{},
		methods: map[string]map[string]*methodInfo{},
	}

	// 第一遍：类型声明（NType → TypeView.Kind/Name）。
	frontWalk(g.q.root, func(n *compiler.Node) bool {
		if n.Kind != compiler.NType {
			return true
		}
		v, ok := n.View.(*compiler.TypeView)
		if !ok || v.Name == nil || v.Name.Name == "" {
			return true
		}
		name := v.Name.Name
		kind := v.Kind
		if kind == "" {
			kind = "alias"
		}
		as, ae, ok := frontNameRange(n)
		if !ok {
			return true
		}
		idx.types[name] = &typeDeclInfo{
			key:     typeKey{pkg: g.identity, name: name},
			kind:    kind,
			anchor:  as,
			end:     ae,
			fileLoc: g.fileLoc(as),
			endLoc:  g.fileLoc(ae),
			methods: map[string]*methodInfo{},
			fields:  map[string]string{},
		}
		if kind == "alias" {
			start, end := frontByteRange(n)
			if start >= 0 {
				idx.types[name].aliasTo = aliasTargetOf(g.src, start, end)
			}
		}
		return true
	})

	// 第二遍：方法声明。两种形态：
	//   (a) 接口内方法（NMethod，父链最近 NType kind=interface）；
	//   (b) 具名 receiver 方法（NFunc 带 FuncView.Recv）。
	frontWalk(g.q.root, func(n *compiler.Node) bool {
		switch n.Kind {
		case compiler.NMethod:
			leaf := frontNameLeaf(n)
			if leaf == nil || leaf.Name == "" {
				return true
			}
			name := leaf.Name
			pub := frontIsPub(n)
			if td := frontEnclosingInterface(n, idx); td != nil {
				start, end, ok := frontNameRange(n)
				if !ok {
					return true
				}
				// NMethod（接口方法）为散叶 AST，签名统一走 compiler.MethodSignature
				// （签名规则的唯一权威，与具名方法结构化投影逐字节同口径）。
				fs, fe := frontByteRange(n)
				mi := &methodInfo{
					key:     methodKey{recv: td.key, name: name},
					recv:    td.key,
					name:    name,
					sig:     compiler.MethodSignature(g.src, fs, fe, name),
					anchor:  start,
					end:     end,
					fileLoc: g.fileLoc(start),
					endLoc:  g.fileLoc(end),
					pub:     pub,
					role:    RoleFunction,
				}
				td.methods[name] = mi
				idx.addMethod(mi)
			}
		case compiler.NFunc:
			v, ok := n.View.(*compiler.FuncView)
			if !ok || v.Recv == nil || v.Name == nil || v.Name.Name == "" {
				return true
			}
			name := v.Name.Name
			recvName := frontReceiverTypeName(g.src, v.Recv)
			if recvName == "" {
				return true
			}
			as, ae, ok := frontNameRange(n)
			if !ok {
				return true
			}
			// P2-B：具名方法签名直接由结构化 FuncView（ParamsList/Results）投影，
			// 不再 Tokenize 整个方法声明（格式与 token 版逐字节同口径）。
			sig := structuredMethodSignature(v)
			if sig == "" {
				// 缺口兜底：结构化信息不全（手工构造的树等）回退统一 token 提取。
				fs, fe := frontByteRange(n)
				sig = compiler.MethodSignature(g.src, fs, fe, name)
			}
			mi := &methodInfo{
				key:     methodKey{recv: typeKey{pkg: g.identity, name: recvName}, name: name},
				recv:    typeKey{pkg: g.identity, name: recvName},
				name:    name,
				sig:     sig,
				anchor:  as,
				end:     ae,
				fileLoc: g.fileLoc(as),
				endLoc:  g.fileLoc(ae),
				pub:     frontIsPub(n),
				role:    RoleFunction,
			}
			idx.addMethod(mi)
		}
		return true
	})

	// 第三遍：struct 字段（字段名 → 类型文本），供链式 receiver `b.inner.Method()`。
	frontWalk(g.q.root, func(n *compiler.Node) bool {
		if n.Kind != compiler.NField {
			return true
		}
		v, ok := n.View.(*compiler.FieldView)
		if !ok || v.Name == nil || v.Name.Name == "" {
			return true
		}
		owner := frontEnclosingTypeName(n)
		if owner == "" || idx.types[owner] == nil {
			return true
		}
		// P2-B：优先直接打印结构化 FieldView.Type 类型子树（保留源码 trivia，
		// 与旧 token 拼接逐字节同口径且天然跳过结构标签与 pub/sig 修饰），
		// 不再重新 Tokenize 字段源码。
		if v.Type != nil {
			if typ := strings.TrimSpace(compiler.Print(v.Type)); typ != "" {
				idx.types[owner].fields[v.Name.Name] = typ
				return true
			}
		}
		// 缺口兜底：类型子树缺失/不可打印时回退 token 提取；该缺口待建树期
		// 补结构化后单独评估移除。
		start, end := frontByteRange(n)
		if start < 0 || end > len(g.src) {
			return true
		}
		toks := syntaxapi.New(g.src[start:end]).AllTokens()
		if len(toks) < 2 {
			return true
		}
		// 按字段名文本定位锚点，取其后的 token 作为类型文本，跳过修饰符/空白/换行。
		nameAt := -1
		for ti, t := range toks {
			if t.Kind == syntaxapi.Ident && t.Text == v.Name.Name {
				nameAt = ti
				break
			}
		}
		if nameAt < 0 {
			return true
		}
		var b strings.Builder
		for _, t := range toks[nameAt+1:] {
			if t.Kind == syntaxapi.Newline {
				break
			}
			if t.Kind == syntaxapi.Space {
				b.WriteString(" ")
				continue
			}
			if t.Kind == syntaxapi.Ident && (t.Text == "pub" || t.Text == "sig") {
				continue
			}
			b.WriteString(t.Text)
		}
		if typ := strings.TrimSpace(b.String()); typ != "" {
			idx.types[owner].fields[v.Name.Name] = typ
		}
		return true
	})
	return idx
}

// structuredMethodSignature 从结构化 FuncView 投影规范化签名 "(int,string)->bool"，
// 与 token 版 methodSignature 输出逐字节同口径（implements 跨路径比对依赖一致）。
// 结构化信息不全（参数/结果子树缺节点）时返回空串，由调用方回退 token 提取。
func structuredMethodSignature(v *compiler.FuncView) string {
	if v == nil {
		return ""
	}
	params := make([]string, 0, len(v.ParamsList))
	for _, pv := range v.ParamsList {
		if pv.Type == nil {
			return ""
		}
		t := compiler.TypeOf(pv.Type).String()
		if t == "" {
			return ""
		}
		if pv.IsVariadic {
			t = "..." + t
		}
		params = append(params, t)
	}
	if v.Params == nil && len(v.ParamsList) == 0 {
		return "" // 参数括号缺失（非方法形态），交回 token 路径
	}
	return "(" + strings.Join(params, ",") + ")->" + structuredResultText(v.Results)
}

// structuredResultText 从 NResultList 投影结果类型文本：单结果为纯类型文本，
// 多结果为 "(a,b)"（与 token 版 ') 到 '{' 的提取口径一致）；无结果为空串。
func structuredResultText(results *compiler.Node) string {
	if results == nil {
		return ""
	}
	var parts []string
	for _, c := range results.Children {
		// 逗号/括号/trivia 散叶投影为空串，天然被跳过；类型片段/联合类型投影出文本。
		if t := compiler.TypeOf(c).String(); t != "" {
			parts = append(parts, t)
		}
	}
	if len(parts) == 0 {
		return compiler.TypeOf(results).String()
	}
	if len(parts) == 1 {
		return parts[0]
	}
	return "(" + strings.Join(parts, ",") + ")"
}

// methodSignature 是测试与兼容用的薄封装；签名规则的唯一权威实现在
// compiler.MethodSignature（gxcore 侧不再维护第二套 token 签名解析）。
func methodSignature(src string, start, end int, name string) string {
	return compiler.MethodSignature(src, start, end, name)
}

// frontEnclosingInterface 沿 compiler 父链找最近的 interface 类型声明，返回其 typeInfo。
// 遇到 NFunc/NMethod 之外即停（避免在函数体里把嵌套方法误判为接口方法）。
func frontEnclosingInterface(n *compiler.Node, idx *wsTypeIndex) *typeDeclInfo {
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Kind != compiler.NType {
			continue
		}
		v, ok := p.View.(*compiler.TypeView)
		if !ok || v.Kind != "interface" || v.Name == nil {
			return nil
		}
		if td := idx.types[v.Name.Name]; td != nil {
			return td
		}
		return nil
	}
	return nil
}

// frontEnclosingTypeName 沿 compiler 父链找最近的 NType 声明名（字段名归属）。
func frontEnclosingTypeName(n *compiler.Node) string {
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Kind != compiler.NType {
			continue
		}
		if v, ok := p.View.(*compiler.TypeView); ok && v.Name != nil {
			return v.Name.Name
		}
	}
	return ""
}

// frontReceiverTypeName 从 receiver 括号节点的字节范围文本提取接收者类型名，
// 复用与 receiverTypeName 相同的 token 规则（剥变量名、剥泛型、coreTypeText 归一）。
//
// 缺口说明（P2-B）：receiver 括号由 parseParenGroup 建为散叶透传（NParen），无
// 结构化类型子树可投影（FieldView.Type / FuncView.ParamsList 那样的命名别名不
// 存在），因此这里保留 token 提取；待建树期为 receiver 括号补结构化子树后，
// 可改为 TypeOf(recvTypeNode).String() 并删除本函数的 token 逻辑（单独评估）。
func frontReceiverTypeName(src string, recv *compiler.Node) string {
	start, end := frontByteRange(recv)
	if start < 0 || end > len(src) || start >= end {
		return ""
	}
	toks := syntaxapi.New(src[start:end]).AllTokens()
	meaningful := make([]syntaxapi.Token, 0, len(toks))
	for _, t := range toks {
		if t.Kind == syntaxapi.Space || t.Kind == syntaxapi.Newline || t.Kind == syntaxapi.Comment {
			continue
		}
		meaningful = append(meaningful, t)
	}
	// 形态：`(` ident(var) type-expr `)`。变量名为 '(' 后首个非 _ 的 Ident。
	varName := -1
	for i, t := range meaningful {
		if t.Kind == syntaxapi.Ident && t.Text != "_" {
			varName = i
			break
		}
	}
	if varName < 0 || varName+1 >= len(meaningful) {
		return ""
	}
	var typ strings.Builder
	for _, t := range meaningful[varName+1:] {
		if t.Text == ")" || t.Text == "{" {
			break
		}
		typ.WriteString(t.Text)
	}
	return coreTypeText(typ.String())
}

// aliasTargetOf 从 `type A = B` 声明文本取别名目标类型文本 B；无 '=' 返回空串
// （`type A int` 是定义新类型，不是别名）。
func aliasTargetOf(src string, start, end int) string {
	if start < 0 || end > len(src) || start >= end {
		return ""
	}
	toks := syntaxapi.New(src[start:end]).AllTokens()
	for i, t := range toks {
		if t.Text == "=" && i+1 < len(toks) {
			var b strings.Builder
			for _, nt := range toks[i+1:] {
				if nt.Kind == syntaxapi.Newline {
					break
				}
				b.WriteString(nt.Text)
			}
			return strings.TrimSpace(b.String())
		}
	}
	return ""
}

func (idx *wsTypeIndex) addMethod(mi *methodInfo) {
	if idx.methods[mi.recv.name] == nil {
		idx.methods[mi.recv.name] = map[string]*methodInfo{}
	}
	idx.methods[mi.recv.name][mi.name] = mi
}

// coreTypeText 把复杂类型文本归一为可查类型表的构造子名，使 resolveTypeRefDepth
// 能解析泛型实例/容器类型。规则可叠加、递归：
//
//	*T / []T / [N]T               → T
//	chan T / <-chan T / chan<- T  → T
//	map[K]V                       → V（成员导航按值类型语义）
//	Box[int] / f.Box[int]         → Box / f.Box（去类型实参，保留限定名）
//	func(...)                     → ""（不可解析）
//
// 普通类型名（Thing、f.Thing、内置类型）原样返回，由调用方查表决定是否存在。
// 泛型实参本身若也是复杂类型（如 map[K][]T、Box[map[K]V]）由递归处理。
func coreTypeText(typeText string) string {
	t := strings.TrimSpace(typeText)
	if t == "" {
		return ""
	}
	for {
		switch {
		case strings.HasPrefix(t, "func("):
			return ""
		case strings.HasPrefix(t, "*"):
			t = strings.TrimSpace(t[1:])
		case strings.HasPrefix(t, "[]"):
			t = strings.TrimSpace(t[2:])
		case strings.HasPrefix(t, "<-chan"):
			t = strings.TrimSpace(strings.TrimPrefix(t, "<-chan"))
		case strings.HasPrefix(t, "chan<-"):
			t = strings.TrimSpace(strings.TrimPrefix(t, "chan<-"))
		case strings.HasPrefix(t, "chan ") || strings.HasPrefix(t, "chan\t"):
			t = strings.TrimSpace(t[4:])
		case strings.HasPrefix(t, "map") && len(t) > 3 && t[3] == '[':
			close := matchingBracket(t, 3)
			if close < 0 {
				return ""
			}
			t = strings.TrimSpace(t[close+1:])
		case t[0] == '[':
			// 定长数组 [N]T：去 [N] 取 T。
			close := matchingBracket(t, 0)
			if close < 0 {
				return ""
			}
			t = strings.TrimSpace(t[close+1:])
		default:
			// 去类型实参后缀：Box[int]、f.Box[map[K]V]（保留限定名）。
			if i := strings.Index(t, "["); i >= 0 {
				close := matchingBracket(t, i)
				if close >= 0 && strings.TrimSpace(t[close+1:]) == "" {
					t = strings.TrimSpace(t[:i])
				}
			}
			return t
		}
		if t == "" {
			return ""
		}
	}
}

// matchingBracket 返回 s[open] 的 '[' 所配对的 ']' 下标（支持嵌套），无配对返回 -1。
func matchingBracket(s string, open int) int {
	if open < 0 || open >= len(s) || s[open] != '[' {
		return -1
	}
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// resolveTypeRef 把绑定里的类型文本解析为 (package, typeName)。
// 支持 `T`、`*T`、`[]T`、`f.T`、点导入裸名，并展开 `type A = B` 别名；
// 泛型实例/容器类型先经 coreTypeText 归一（§10.21）。
func (w *Workspace) resolveTypeRef(g *wsGroup, typeText string, off int) *typeKey {
	return w.resolveTypeRefDepth(g, typeText, off, map[typeKey]bool{})
}

func (w *Workspace) resolveTypeRefDepth(g *wsGroup, typeText string, off int, seen map[typeKey]bool) *typeKey {
	// 复杂类型文本（指针/切片/数组/map/chan/泛型实例）先归一到可查表的构造子名，
	// 再按原有 identity/别名逻辑解析。详见 coreTypeText。
	t := coreTypeText(typeText)
	if t == "" {
		return nil
	}
	var key *typeKey
	if i := strings.LastIndex(t, "."); i >= 0 {
		alias := strings.TrimSpace(t[:i])
		name := strings.TrimSpace(t[i+1:])
		pkg := ""
		if bd := g.q.Sema.bindings.ResolveAt(alias, syntaxapi.Pos{Offset: off}); bd != nil && bd.ImportPath != "" {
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
	bd := g.q.Sema.bindings.ResolveAt(name, syntaxapi.Pos{Offset: nameOff})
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
// 接收者类型来自 compiler 语义绑定 Type（已覆盖跨函数返回值推断），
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

// methodCallRefsTo 遍历所有 group 的 NCall（选择器调用），收集解析到同一方法声明的调用点。
func (w *Workspace) methodCallRefsTo(target *methodInfo) []FileRange {
	out := []FileRange{}
	for _, g := range w.groups {
		frontWalk(g.q.root, func(n *compiler.Node) bool {
			if n.Kind != compiler.NCall {
				return true
			}
			v, ok := n.View.(*compiler.CallView)
			if !ok || v.Callee == nil || v.Callee.Kind != compiler.NSelector {
				return true
			}
			sv, ok := v.Callee.View.(*compiler.SelectorView)
			if !ok || sv.Field == nil || sv.Field.Name != target.name {
				return true
			}
			off := sv.Field.Tok.Pos.Offset
			ct := w.resolveMethodCall(g, off)
			if ct != nil && ct.info == target {
				out = append(out, FileRange{Start: g.fileLoc(ct.selStart), End: g.fileLoc(ct.selEnd)})
			}
			return true
		})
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
