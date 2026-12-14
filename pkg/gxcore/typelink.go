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
//
// 语义所有权（评审第 4 轮 P1）：kind / 字段类型 / 别名目标 / 方法签名 / 方法归属 /
// 公开性全部由 compiler.Project.TypeSemanticsOf 提供——类型语义的唯一权威实现。
// 本函数只从联合 AST 取「声明名锚点 + 文件坐标」（Workspace 的职责），不再自行
// Tokenize/AST 投影语义事实。索引里的语义字段是 Project 投影的镜像，锚点是本地
// 的编辑器事实；二者同源一致由 TestProjectSemanticsAgreeWithTypeIndex 类对拍锁定。
//
// g.identity 与 Project 的包导入路径一致（NewWorkspace 用同一个 id 调
// AddParsedFile 与设置 g.identity），故 typeKey.pkg 可直接作为 Project 查询键。
func buildTypeIndex(g *wsGroup) *wsTypeIndex {
	idx := &wsTypeIndex{
		types:   map[string]*typeDeclInfo{},
		methods: map[string]map[string]*methodInfo{},
	}
	proj := g.w.project

	// 第一遍：类型声明。锚点取联合 AST；语义（kind/aliasTo）取 Project 投影。
	frontWalk(g.q.root, func(n *compiler.Node) bool {
		if n.Kind != compiler.NType {
			return true
		}
		v, ok := n.View.(*compiler.TypeView)
		if !ok || v.Name == nil || v.Name.Name == "" {
			return true
		}
		name := v.Name.Name
		as, ae, ok := frontNameRange(n)
		if !ok {
			return true
		}
		key := compiler.TypeKey{Package: g.identity, Name: name}
		kind, aliasTo := "other", ""
		if sem := proj.TypeSemanticsOf(key); sem != nil {
			kind = sem.Kind
			aliasTo = sem.AliasTo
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
			aliasTo: aliasTo,
		}
		return true
	})

	// 第二遍：方法声明。锚点取联合 AST；语义（sig/pub/recv/iface）取 Project 投影。
	// 两种形态：(a) 接口内方法 NMethod；(b) 具名 receiver 方法 NFunc。
	frontWalk(g.q.root, func(n *compiler.Node) bool {
		switch n.Kind {
		case compiler.NMethod:
			leaf := frontNameLeaf(n)
			if leaf == nil || leaf.Name == "" {
				return true
			}
			name := leaf.Name
			td := frontEnclosingInterface(n, idx)
			if td == nil {
				return true
			}
			start, end, ok := frontNameRange(n)
			if !ok {
				return true
			}
			sem := proj.TypeSemanticsOf(compiler.TypeKey{Package: g.identity, Name: td.key.name})
			ms := typeSemMethod(sem, name)
			mi := &methodInfo{
				key:     methodKey{recv: td.key, name: name},
				recv:    td.key,
				name:    name,
				sig:     methodSemSig(ms),
				anchor:  start,
				end:     end,
				fileLoc: g.fileLoc(start),
				endLoc:  g.fileLoc(end),
				pub:     methodSemPub(ms),
				role:    RoleFunction,
			}
			td.methods[name] = mi
			idx.addMethod(mi)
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
			sem := proj.TypeSemanticsOf(compiler.TypeKey{Package: g.identity, Name: recvName})
			ms := typeSemMethod(sem, name)
			rk := typeKey{pkg: g.identity, name: recvName}
			if ms != nil {
				rk = typeKey{pkg: ms.Recv.Package, name: ms.Recv.Name}
			}
			mi := &methodInfo{
				key:     methodKey{recv: rk, name: name},
				recv:    rk,
				name:    name,
				sig:     methodSemSig(ms),
				anchor:  as,
				end:     ae,
				fileLoc: g.fileLoc(as),
				endLoc:  g.fileLoc(ae),
				pub:     methodSemPub(ms),
				role:    RoleFunction,
			}
			idx.addMethod(mi)
		}
		return true
	})

	// 第三遍：struct 字段类型文本取 Project 投影（供链式 receiver `b.inner.Method()`）。
	// 多名字字段（A, B int）逐个投影（评审第 5 轮 P1-3）。
	frontWalk(g.q.root, func(n *compiler.Node) bool {
		if n.Kind != compiler.NField {
			return true
		}
		v, ok := n.View.(*compiler.FieldView)
		if !ok {
			return true
		}
		owner := frontEnclosingTypeName(n)
		if owner == "" || idx.types[owner] == nil {
			return true
		}
		names := v.Names
		if len(names) == 0 && v.Name != nil {
			names = []*compiler.Node{v.Name}
		}
		sem := proj.TypeSemanticsOf(compiler.TypeKey{Package: g.identity, Name: owner})
		for _, nm := range names {
			if nm == nil || nm.Name == "" {
				continue
			}
			if ft := typeSemField(sem, nm.Name); ft != "" {
				idx.types[owner].fields[nm.Name] = ft
			}
		}
		return true
	})
	return idx
}

// 以下是对 *compiler.TypeSemantics / *compiler.MethodSemantics 的 nil-safe 取值
// 薄封装，让 buildTypeIndex 在语义缺失（手工构造树、Project 未建模）时零崩溃回退。
func typeSemMethod(s *compiler.TypeSemantics, name string) *compiler.MethodSemantics {
	if s == nil {
		return nil
	}
	return s.Methods[name]
}
func methodSemSig(m *compiler.MethodSemantics) string {
	if m == nil {
		return ""
	}
	return m.Sig
}
func methodSemPub(m *compiler.MethodSemantics) bool {
	return m != nil && m.Pub
}
func typeSemField(s *compiler.TypeSemantics, field string) string {
	if s == nil {
		return ""
	}
	return s.Fields[field]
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

func (idx *wsTypeIndex) addMethod(mi *methodInfo) {
	if idx.methods[mi.recv.name] == nil {
		idx.methods[mi.recv.name] = map[string]*methodInfo{}
	}
	idx.methods[mi.recv.name][mi.name] = mi
}

// coreTypeText 把复杂类型文本归一为可查类型表的构造子名。统一走
// compiler.CoreTypeText（类型文本规范化入口在 compiler 层只有一份）。
func coreTypeText(typeText string) string {
	return compiler.CoreTypeText(typeText)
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

	// 【评审第 7 轮 P1-③ / 第 8 轮 P1-③】语义权威在 compiler.Project：文件级
	// import 身份解析 + 别名链展开（含环检测）全部由 projectTypeKey 完成。
	// Workspace 只保留编辑器职责：表达式→当前文件上下文、类型身份→声明锚点映射。
	if k, ambiguous, hasFU := w.projectTypeKey(g, t, off, seen); k != nil {
		return k
	} else if ambiguous || hasFU {
		// Project 判歧义 → 必须停止，绝不用 fallback 猜第一个；
		// 有 FileUnit 的正常场景 → 语义完全以 Project 为准，Project 未命中即停
		// （fallback 仅服务无 FileUnit 的手工构造树兼容场景，见评审第 8 轮 ③⑤）。
		return nil
	}

	// 回退仅用于【无 FileUnit】的手工构造树 / 未建模文件（Project 未建模）。
	// 身份来源用编辑器绑定；别名展开统一委托 Project——Workspace 不再维护
	// 第二套 alias 语义规则与环检测。点导入裸名回退也必须遵守歧义规则。
	var key *typeKey
	if i := strings.LastIndex(t, "."); i >= 0 {
		alias, name := strings.TrimSpace(t[:i]), strings.TrimSpace(t[i+1:])
		pkg := ""
		if bd := g.q.Sema.bindings.ResolveAt(alias, syntaxapi.Pos{Offset: off}); bd != nil && bd.ImportPath != "" {
			if tg := w.groupForImportPath(bd.ImportPath); tg != nil {
				pkg = tg.identity
			}
		}
		if pkg == "" {
			pkg = alias
		}
		// 锚点映射：Workspace 索引必须含该类型才能继续定位（编辑器职责，保留）。
		if w.types[pkg] == nil || w.types[pkg].types[name] == nil {
			return nil
		}
		key = &typeKey{pkg: pkg, name: name}
	} else {
		name := strings.Trim(t, "[] ")
		// 当前包裸名：锚点映射保留。
		if w.types[g.identity] != nil && w.types[g.identity].types[name] != nil {
			key = &typeKey{pkg: g.identity, name: name}
		} else {
			// dot import 裸名（仅手工构造树兼容）：收集所有命中候选，多包同名
			// 判歧义返回 nil，绝不 break 取第一个（评审第 8 轮 ③：旧回退也
			// 必须遵守歧义规则，与 Project 判定保持一致）。
			var dotHit *wsGroup
			for _, path := range g.dotImports {
				if tg := w.groupForImportPath(path); tg != nil {
					if w.types[tg.identity] != nil && w.types[tg.identity].types[name] != nil {
						if dotHit != nil && dotHit != tg {
							return nil // 多个点导入包命中同名 → 歧义
						}
						dotHit = tg
					}
				}
			}
			if dotHit != nil {
				key = &typeKey{pkg: dotHit.identity, name: name}
			}
		}
	}
	if key == nil {
		return nil
	}

	// 别名链展开统一委托 Project（消除 Workspace 第二套 alias 语义 / 环检测）。
	if w.project != nil {
		final := w.project.ResolveAliasFinal(compiler.TypeKey{Package: key.pkg, Name: key.name})
		fk := typeKey{pkg: final.Package, name: final.Name}
		if seen[fk] {
			return nil
		}
		if idx := w.types[fk.pkg]; idx != nil && idx.types[fk.name] != nil {
			seen[fk] = true
			return &fk
		}
		// Project 无锚点：保留原身份，不退化到旧的 aliasTo 递归（避免第二套语义）。
		return key
	}

	// Project 未建模（手工构造树）：仅为兼容保留旧的索引 aliasTo 递归。
	if seen[*key] {
		return nil
	}
	td := w.types[key.pkg].types[key.name]
	if td != nil && td.aliasTo != "" {
		seen[*key] = true
		return w.resolveTypeRefDepth(w.groupsOr(key.pkg, g), td.aliasTo, td.anchor, seen)
	}
	return key
}

// projectTypeKey 把「当前文件 + 类型表达式」委托给 compiler.Project 解析为最终
// 类型身份（评审第 6 轮 P1-2）。Project 负责文件级 import、TypeKey 身份、别名链
// 展开；本函数只把身份映射回 Workspace 的类型索引键（锚点仍由 Workspace 持有）。
//
// 【评审第 8 轮 P1-③】ambiguous=true 表示 Project 判定多候选歧义（如两个点导入
// 包导出同名类型）。此时调用方【必须】停止解析，不得回退到 Workspace 旧逻辑
// 猜第一个——否则同一表达式在 Project 与 fallback 两条路径得到不同语义。
// hasFU 表示光标能否定位到 Project.FileUnit：正常场景为 true；仅当 false
// （手工构造树 / 未建模文件）时才允许 Workspace 走兼容回退。
func (w *Workspace) projectTypeKey(g *wsGroup, typeText string, off int, seen map[typeKey]bool) (key *typeKey, ambiguous bool, hasFU bool) {
	if w == nil || w.project == nil || g == nil {
		return nil, false, false
	}
	fu := g.fileUnitAt(off)
	if fu == nil {
		return nil, false, false
	}
	hasFU = true
	tk, amb := w.project.ResolveTypeExprStrictEx(fu, typeText)
	if amb {
		return nil, true, true // 歧义：强制停止，禁止 fallback
	}
	if tk == (compiler.TypeKey{}) {
		return nil, false, true // Project 未命中（非歧义）
	}
	// Project 权威展开别名链（带环检测在其内部）。
	final := w.project.ResolveAliasFinal(tk)
	fk := typeKey{pkg: final.Package, name: final.Name}
	if seen[fk] {
		return nil, false, true
	}
	// 只有 Workspace 索引里确实有该类型锚点时才采纳——保证后续字段/方法位置
	// 查询可定位；否则回退既有逻辑。
	idx := w.types[final.Package]
	if idx == nil || idx.types[final.Name] == nil {
		return nil, false, true
	}
	seen[fk] = true
	return &fk, false, true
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
