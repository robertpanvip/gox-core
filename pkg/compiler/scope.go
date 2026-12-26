// scope.go —— AST 语义地基：词法作用域 + 符号绑定（AST 升级阶段5 前置）
//
// 为什么需要它：之前的 EmitCtx 把整棵树里所有 sig 名字扫进一个 map[string]bool，
// 判 sig 只读「名字在不在这个集合」。这在遮蔽场景下全错：
//
//	sig n = 0; func f(n int) { n = 5 }   // 参数遮蔽，n 不是 sig
//	sig n = 0; func f() { n := 1; n=5 }  // 局部遮蔽，n 不是 sig
//
// 本文件在【不修改树结构】的前提下，给每个标识符节点挂上 Bind——按词法作用域解析
// 到的声明实体。声明名叶 Bind 指向自身声明，引用叶 Bind 指向最近的同名声明。
// 于是「遍历到节点就知道它是什么」有事实依据：n.Bind.IsSig() / n.Bind.Type。
//
// 覆盖的作用域：文件(package) / 函数(参数+receiver+命名返回值) / 函数字面量 /
// 嵌套块 / if / for(含 init 与 range 变量) / switch / case / select。
// struct 字段单独建按类型名索引的字段表，选择器尾部按 receiver 类型查表——
// 不再按字段名全局匹配。
//
// 与 View 一样是只读旁挂：resolve 在 Parse 后跑一次，不参与打印，round-trip 无损。
package compiler

import (
	"sort"
	"sync/atomic"
)

// BindKind 是名字绑定类别。
type BindKind int

const (
	BUnknown    BindKind = iota
	BVar                 // var / let / := 声明
	BSig                 // sig 声明（响应式信号）
	BParam               // 函数/方法/lambda 参数
	BRecv                // 方法接收者
	BResult              // 命名返回值
	BField               // struct 字段
	BConst               // 常量
	BFunc                // 函数/方法名
	BType                // 类型名
	BTypeParam           // 泛型类型参数
	BImport              // import 别名
	BEnumMember          // enum 成员（包级可见，裸名引用如 Green）
)

func (k BindKind) String() string {
	switch k {
	case BVar:
		return "var"
	case BSig:
		return "sig"
	case BParam:
		return "param"
	case BRecv:
		return "recv"
	case BResult:
		return "result"
	case BField:
		return "field"
	case BConst:
		return "const"
	case BFunc:
		return "func"
	case BType:
		return "type"
	case BTypeParam:
		return "typeparam"
	case BImport:
		return "import"
	case BEnumMember:
		return "enummember"
	}
	return "unknown"
}

// Binding 是一个名字的声明实体。声明名叶与所有解析到它的引用叶共享同一指针。
type Binding struct {
	Name  string
	Kind  BindKind
	Decl  *Node    // 声明所在节点（NVar / NFunc / NField / ...）
	Type  TypeInfo // 声明的规范化类型（sig 已包成 Signal[T]）
	Scope *Scope   // 声明所在作用域
	Sig   bool     // 是否响应式信号（BSig 或 sig 字段）

	// DeclFrom 是本绑定在词法上「生效」的 token 下标：引用位置 >= 它时才能看到本绑定。
	// 局部变量/短声明/const 的生效点是其声明语句结束（Decl.To）；包级声明与函数参数/
	// receiver/命名返回值/import/类型参数在整个作用域内可见，用 -1 表示「始终可见」。
	// declFromSet 标记是否已计算，避免 attach 多次（如 fragment body 投影）时覆盖 -1。
	DeclFrom    int
	declFromSet bool

	// Pkg 是跨包语义旁挂（见 analyze_project.go）。BImport 绑定指向被导入的包；
	// 顶层导出绑定指向其所属包。单文件 Parse 时为 nil，不影响既有行为。
	Pkg *Package
}

// IsSig 报告该绑定是否为 sig。遮蔽的关键：引用叶 Bind 指向遮蔽声明，
// 其 Sig 为 false，于是 sig 判定自然为 false。
func (b *Binding) IsSig() bool { return b != nil && b.Sig }

// Scope 是词法作用域。Lookup 沿 Parent 链由内向外查找，天然实现遮蔽。
type Scope struct {
	Parent *Scope
	Owner  *Node               // 引入该作用域的节点（NFile/NFunc/NBlock/...）
	Names  map[string]*Binding // 本层声明（最终绑定表，供 emit/跨文件消费者使用）
	// decls 记录本层每个名字按顺序登记的全部绑定（含遮蔽链）。resolveRefs 据此
	// 按引用源码位置选择「声明前可见」的绑定，修复声明前引用被后续局部声明遮蔽、
	// 以及短声明 RHS 被自身 LHS 遮蔽的问题。Names 始终保存最后一个绑定，语义不变。
	decls map[string][]*Binding
}

func newScope(parent *Scope, owner *Node) *Scope {
	return &Scope{Parent: parent, Owner: owner, Names: map[string]*Binding{}, decls: map[string][]*Binding{}}
}

// Lookup 从本层向外查找名字，返回最近的绑定（最终绑定表，遮蔽语义）。
// 注意：这是「位置无关」查询，供 emit/诊断/跨文件等消费者使用；引用解析请用 LookupAt。
func (s *Scope) Lookup(name string) *Binding {
	for cur := s; cur != nil; cur = cur.Parent {
		if b := cur.Names[name]; b != nil {
			return b
		}
	}
	return nil
}

// LookupAt 按引用位置 pos 查找可见绑定：每层取「DeclFrom <= pos」中最后登记者。
// 若某层有同名声明但其生效点都晚于 pos（声明前引用），则跳过该层继续向外查找——
// 这正是 Go 词法作用域「局部变量从声明结束处生效」的语义。
// 位置信息不可用时（numFrom<=0，手工构造的 AST）退化为 Lookup，保持零回归。
func (s *Scope) LookupAt(name string, pos int) *Binding {
	for cur := s; cur != nil; cur = cur.Parent {
		list := cur.decls[name]
		if len(list) == 0 {
			continue
		}
		// 从后往前找第一个在 pos 处已生效的绑定（最近的可见声明）。
		for i := len(list) - 1; i >= 0; i-- {
			b := list[i]
			if b.DeclFrom <= pos {
				return b
			}
		}
		// 本层有同名声明但生效点都晚于 pos（声明前引用）：跳过本层继续向外。
	}
	return nil
}

// record 把绑定按声明顺序登记到本层的 decls 链。
func (s *Scope) record(b *Binding) {
	if s.decls == nil {
		s.decls = map[string][]*Binding{}
	}
	s.decls[b.Name] = append(s.decls[b.Name], b)
}

// insert 在本层登记绑定。同一作用域内先声明者优先（:= 复用已有变量，不改类型）。
func (s *Scope) insert(b *Binding) *Binding {
	if old := s.Names[b.Name]; old != nil {
		return old
	}
	s.Names[b.Name] = b
	s.record(b)
	return b
}

// insertShadow 保留：短声明 `:=` 的遮蔽语义已由 insert 正确覆盖——
// insert 仅查本层 Names，本层无同名即创建新绑定（遮蔽外层 sig），
// 本层已有同名则复用原绑定（Go 短变量声明复用规则，不制造重复 Binding 身份）。
// 此函数不再被 collectShortVarDecl 调用，保留以免破坏既有调用点。
func (s *Scope) insertShadow(b *Binding) *Binding {
	s.Names[b.Name] = b
	s.record(b)
	return b
}

// Resolver 是一次解析的结果。nodeScope 记录每个节点所处的查找作用域；
// fieldTable 按「类型名 → 字段名」索引 struct 字段，供选择器尾部精确查表。
type Resolver struct {
	File        *Scope
	nodeScope   map[*Node]*Scope
	fieldTable  map[string]map[string]*Binding
	methodTable map[string]map[string]*Binding // receiver 类型名 → 方法名 → BFunc 绑定（属性/方法判定的事实源）
	// typeUnderlying 记录 `type T Base` / `type T = Base` 的底层类型文本，供 For key
	// 的 comparable 判定递归查具名别名（对齐 compiler.isComparableType 查 type 声明）。
	typeUnderlying map[string]string
	declLeaves     map[*Node]bool // 声明名叶集合：生成期据此跳过「声明位置」的读调用化
	// lambdaScope 记录每个 NLambda 的参数作用域（collect 时创建），供
	// Lambda body 子树解析复用（body 已在 Children 中，与参数同层 adopted）。
	lambdaScope map[*Node]*Scope

	// collectVisits 记录每个节点在 collect 阶段被收集的次数，供不变量测试断言
	// 「每个 AST 节点恰好 collect 一次」。第三轮把 body 纳入 Children 后，主树
	// collect 会递归进入 body；旧的 resolveLambdaBodyBlocks 不得再对同一节点二次收集。
	collectVisits map[*Node]int

	// ambiguities 记录嵌入字段提升的歧义：key 为 "typeName.member"，value 为
	// 同层全部候选绑定（>=2）。MemberBinding 在歧义时返回 nil，不随机选一个；
	// 诊断与 IDE 查询据此报「ambiguous selector」（评审 P1-B）。
	ambiguities map[string][]*Binding

	// noNewVarDecls 记录「同一作用域重复 := 且未引入任何新变量」的 NAssign 节点。
	// Go 规则：短变量声明至少需要一个新变量；全部 LHS 已在本层存在时非法
	// （no new variables on left side of :=）。collectShortVarDecl 在 collect 阶段
	// 按源码顺序填充作用域时判定，诊断通道据此报 no-new-variables（只读旁路）。
	noNewVarDecls map[*Node]bool

	// project 是跨包语义入口（见 analyze_project.go）。单文件 Parse 时为 nil；
	// 被 Project.Link 接管后指向所属项目，使本文件查不到的符号/成员能跨包解析。
	project *Project
	pkg     *Package // 本文件所属包（Link 后填入）
}

// resolveCountForTest 是测试专用计数钩子：resolveTree 每次全量解析 +1，
// 供「一次编译恰好一次 Resolve」等回归测试断言（见 frontend_context_test.go）。
// 用 atomic 原因：该计数写在生产热路径，LSP 诊断 worker 与主循环可并发编译；
// 普通 int 的 ++ 会被 -race 判定为 data race（评审 P1-2）。
var resolveCountForTest atomic.Int64

// Resolve 对整棵树做一次名字解析，把结果挂到每个标识符叶的 Node.Bind。
// 幂等：已有 Bind 的声明名叶不会被覆盖。
//
// 共享缓存：若 root 已挂前端上下文（经 ParseContext / resolveTree 处理过），
// 直接返回已缓存的 Resolver，不再重复全量解析——Emitter / Diagnose 等消费者
// 因此共享同一实例（见 frontend_context.go）。
func Resolve(root *Node) *Resolver {
	if root == nil {
		return nil
	}
	if ctx := CtxOf(root); ctx != nil && ctx.Resolver != nil {
		return ctx.Resolver
	}
	return resolveTree(root)
}

// resolveTree 执行全量解析并把结果挂到 root 的前端上下文上（供后续共享）。
func resolveTree(root *Node) *Resolver {
	resolveCountForTest.Add(1)
	r := &Resolver{
		nodeScope:      map[*Node]*Scope{},
		fieldTable:     map[string]map[string]*Binding{},
		methodTable:    map[string]map[string]*Binding{},
		typeUnderlying: map[string]string{},
		declLeaves:     map[*Node]bool{},
		lambdaScope:    map[*Node]*Scope{},
		collectVisits:  map[*Node]int{},
		ambiguities:    map[string][]*Binding{},
		noNewVarDecls:  map[*Node]bool{},
	}
	fs := newScope(nil, root)
	r.File = fs
	r.nodeScope[root] = fs
	r.collect(root, fs, false)
	// 【AST 第五轮】Lambda body 子树已在 NLambda.Children 中，collect 主树递归
	// 会统一进入 body 建作用域与收集声明；旧的 resolveLambdaBodyBlocks 独立
	// collect + resolveRefsIn 已移除（对同一批节点二次收集，见 lambda_scope_unify_test.go）。
	r.collectMethods(root)
	r.collectAnonymousStructs(root)
	r.resolveRefs(root)
	// 名字解析完成后立刻做递归类型推断：省略返回类型的函数、var x = fn() 的
	// 非字面量初值都在这里定下来，并旁挂回树（见 infer.go）。
	InferTypes(root, r)
	if root.Parent == nil {
		// 仅在真正的文件根上挂载：CtxOf 经 Parent 反查，子树根不挂以免劫持共享上下文。
		root.feCtx = &FrontendContext{Root: root, Resolver: r}
	}
	return r
}

// ScopeOf 返回节点所处的查找作用域。
func (r *Resolver) ScopeOf(n *Node) *Scope {
	if r == nil || n == nil {
		return nil
	}
	return r.nodeScope[n]
}

// LookupFrom 从节点所处作用域向外查找名字。
func (r *Resolver) LookupFrom(n *Node, name string) *Binding {
	if s := r.ScopeOf(n); s != nil {
		return s.Lookup(name)
	}
	return nil
}

// ResolveOf 返回节点所属树的解析器。Parse 时已解析，这里直接复用挂载在根节点上
// 的共享 Resolver（frontend_context.go）——供上层「遍历到节点就查类型/sig」使用，
// 不再依赖名字猜测。仅当树未经解析时才补做一次全量 Resolve。
func ResolveOf(n *Node) *Resolver {
	if n == nil {
		return nil
	}
	root := n
	for root.Parent != nil {
		root = root.Parent
	}
	if ctx := root.feCtx; ctx != nil && ctx.Resolver != nil {
		return ctx.Resolver
	}
	return resolveTree(root)
}

// TypeOfRef 返回标识符引用按作用域解析后的声明类型。遮蔽时返回遮蔽声明的类型，
// 而非外层同名 sig 的类型——这是「在函数里知道 n 是什么」的权威查询。
func (r *Resolver) TypeOfRef(n *Node) TypeInfo {
	if n == nil || n.Bind == nil {
		return TypeInfo{Kind: TUnknown, Unknown: true}
	}
	return n.Bind.Type
}

// FieldBinding 按 receiver 类型名精确查 struct 字段绑定（属性）。
// 单文件表查不到且已被 Project.Link 接管时，回退到所属包的合并字段表。
func (r *Resolver) FieldBinding(typeName, field string) *Binding {
	if r == nil || typeName == "" {
		return nil
	}
	if b := r.fieldTable[typeName][field]; b != nil {
		return b
	}
	if r.pkg != nil {
		return r.pkg.FieldBinding(typeName, field)
	}
	return nil
}

// MethodBinding 按 receiver 类型名精确查方法绑定。
// 命中即为「a.b 的 b 是方法」，其 Kind 恒为 BFunc；未命中说明不是该类型的方法。
// 单文件表查不到且已被 Project.Link 接管时，回退到所属包的合并方法表。
func (r *Resolver) MethodBinding(typeName, method string) *Binding {
	if r == nil || typeName == "" {
		return nil
	}
	if b := r.methodTable[typeName][method]; b != nil {
		return b
	}
	if r.pkg != nil {
		return r.pkg.MethodBinding(typeName, method)
	}
	return nil
}

// MemberBinding 按 receiver 类型名查选择器尾字段：先字段（属性）后方法，
// 都找不到时再沿嵌入字段（promoted field/method）递归查找。
// 返回的 Binding.Kind 是区分「属性 vs 方法」的事实依据：BField → 属性，BFunc → 方法。
func (r *Resolver) MemberBinding(typeName, name string) *Binding {
	return r.memberBinding(typeName, name, nil)
}

func (r *Resolver) memberBinding(typeName, name string, seen map[string]bool) *Binding {
	if typeName == "" {
		return nil
	}
	var ambig map[string][]*Binding
	if r.ambiguities != nil {
		ambig = r.ambiguities
	}
	if b := memberBindingInTablesDetailed(r.fieldTable, r.methodTable, typeName, name, seen, ambig); b != nil {
		return b
	}
	// 包级合并表兜底（同包跨文件定义的字段/方法）。
	if r.pkg != nil {
		if b := memberBindingInTablesDetailed(r.pkg.fieldTable, r.pkg.methodTable, typeName, name, seen, ambig); b != nil {
			return b
		}
	}
	// 跨包兜底：类型名在别的文件里声明（如 models.User 传播成裸 User），
	// 用项目的全局类型索引定位所属包，再查该包的成员表。
	if r.project != nil {
		if owner := r.project.typeOwner(typeName); owner != nil && owner != r.pkg {
			if b := memberBindingInTablesDetailed(owner.fieldTable, owner.methodTable, typeName, name, seen, ambig); b != nil {
				return b
			}
		}
	}
	return nil
}

// AmbiguousMember 返回类型 typeName 的成员 name 是否存在嵌入提升歧义，
// 以及同层全部候选绑定（供诊断与 IDE 查询消费）。无歧义返回 nil。
func (r *Resolver) AmbiguousMember(typeName, name string) []*Binding {
	if r == nil || r.ambiguities == nil {
		return nil
	}
	return r.ambiguities[typeName+"."+name]
}

// memberBindingInTables 在给定的字段/方法表里按类型名查成员，含嵌入字段提升递归。
// 抽出为通用函数，供单文件 Resolver 与跨包 Package 共用同一套语义。
// 歧义语义（评审 P1-B）：同一嵌入层级有多个候选时按 Go 规则判为歧义，返回 nil，
// 不依赖 map 遍历顺序随机选一个；歧义候选可通过 Detailed 变体收集供诊断使用。
func memberBindingInTables(fieldTable, methodTable map[string]map[string]*Binding, typeName, name string, seen map[string]bool) *Binding {
	return memberBindingInTablesDetailed(fieldTable, methodTable, typeName, name, seen, nil)
}

// memberBindingInTablesDetailed 是带歧义收集的查询实现。
// ambig 非 nil 时，每个歧义 key（"typeName.name"）记录全部候选绑定。
//
// Go 提升成员规则：
//   - 直接字段/方法优先，命中即返回（最浅层）。
//   - 同层嵌入字段里若多个都能提升出 name → 歧义，返回 nil（而非任选）。
//   - 递归深度自然由层级保证：本层所有嵌入字段都是同一深度，逐个递归后再汇总。
//   - seen 防环；用副本传递，避免不同嵌入分支互相污染可达性。
func memberBindingInTablesDetailed(fieldTable, methodTable map[string]map[string]*Binding, typeName, name string, seen map[string]bool, ambig map[string][]*Binding) *Binding {
	if typeName == "" {
		return nil
	}
	if b := fieldTable[typeName][name]; b != nil {
		return b
	}
	if b := methodTable[typeName][name]; b != nil {
		return b
	}
	if seen == nil {
		seen = map[string]bool{}
	}
	if seen[typeName] {
		return nil
	}

	// 收集嵌入字段候选（同层）。按 key 排序保证处理顺序确定（结果不依赖 map 迭代序）。
	embKeys := make([]string, 0, len(fieldTable[typeName]))
	for emb := range fieldTable[typeName] {
		embKeys = append(embKeys, emb)
	}
	sort.Strings(embKeys)

	branchSeen := make(map[string]bool, len(seen)+1)
	for k, v := range seen {
		branchSeen[k] = v
	}
	branchSeen[typeName] = true

	var candidates []*Binding
	for _, emb := range embKeys {
		if emb == name {
			continue
		}
		if _, ok := fieldTable[emb]; !ok {
			if _, ok := methodTable[emb]; !ok {
				continue
			}
		}
		fb := fieldTable[typeName][emb]
		if fb == nil || fb.Kind != BField {
			continue
		}
		// 每个嵌入分支用独立 seen 副本，避免分支间互相遮蔽可达性。
		bs := make(map[string]bool, len(branchSeen))
		for k, v := range branchSeen {
			bs[k] = v
		}
		if b := memberBindingInTablesDetailed(fieldTable, methodTable, emb, name, bs, ambig); b != nil {
			candidates = append(candidates, b)
		}
	}
	switch len(candidates) {
	case 0:
		return nil
	case 1:
		return candidates[0]
	default:
		// 同层多个候选：歧义。去重后记录，返回 nil。
		uniq := dedupBindings(candidates)
		if ambig != nil && len(uniq) > 1 {
			ambig[typeName+"."+name] = uniq
		}
		return nil
	}
}

// dedupBindings 按 Binding 指针去重，保持首次出现顺序。
func dedupBindings(bs []*Binding) []*Binding {
	seen := map[*Binding]bool{}
	out := make([]*Binding, 0, len(bs))
	for _, b := range bs {
		if b == nil || seen[b] {
			continue
		}
		seen[b] = true
		out = append(out, b)
	}
	return out
}

// ---------------------------------------------------------------------------
// Pass 1：建作用域 + 收集声明（自顶向下）
// ---------------------------------------------------------------------------

// collect 递归建作用域并登记声明。adopted 表示该 NBlock 被父函数接管作用域
// （Go 中参数与函数体顶层声明同层，函数体块不额外建一层）。
func (r *Resolver) collect(n *Node, scope *Scope, adopted bool) {
	if n == nil {
		return
	}
	if r.collectVisits != nil {
		r.collectVisits[n]++
	}
	r.collectDecl(n, scope)

	childScope := scope
	switch n.Kind {
	case NFunc, NFuncLit:
		// 函数/函数字面量引入新作用域：参数、receiver、命名返回值登记于此。
		childScope = newScope(scope, n)
		r.collectFuncBindings(n, childScope)
	case NBlock:
		if !adopted {
			childScope = newScope(scope, n)
		}
	case NIf, NSwitch, NSelect, NCase:
		childScope = newScope(scope, n)
		r.collectStmtInit(n, childScope)
	case NFor:
		childScope = newScope(scope, n)
		for _, c := range n.Children {
			if c.Kind == NForHeader {
				r.collectForInit(c, childScope)
			}
		}
	case NLambda:
		childScope = newScope(scope, n)
		r.lambdaScope[n] = childScope
		r.collectLambdaParams(n, childScope)
	case NAssign:
		// for 头部的 init/range NAssign（`for i := 0; ...` / `for k, v := range xs`）
		// 已由 NFor 分支的 collectForInit 按结构化 AssignView 登记进循环作用域；
		// 遍历继续下探到该子节点时若再走 collectShortVarDecl，会因「本层已有同名」
		// 误判为 no-new-variables（range 循环变量全部命中）。凡父节点是 NForHeader
		// 的 NAssign 一律跳过，交给 collectForInit 独立负责。
		if n.Parent == nil || n.Parent.Kind != NForHeader {
			// 普通语句块里的短声明 `x := v`：登记左侧标识符为遮蔽变量（非 sig），
			// 覆盖外层同名 sig，使后续引用不再读调用化（对齐 compiler 遮蔽语义）。
			r.collectShortVarDecl(n, childScope)
		}
	}

	for _, c := range n.Children {
		r.nodeScope[c] = childScope
		// 函数体 / Lambda body block 与参数同层，标记 adopted 避免重复建层。
		// 【AST 第五轮】Lambda body 已在 Children：它必须以 adopted=true 进入
		// 上面 NLambda case 建的参数作用域（childScope），从而与 collectLambdaParams
		// 登记的参数同层；旧的 resolveLambdaBodyBlocks 因此不再需要。
		cAdopted := (n.Kind == NFunc || n.Kind == NFuncLit || n.Kind == NLambda) && c.Kind == NBlock
		r.collect(c, childScope, cAdopted)
	}
}

// isComputedBinding 判定 var/let 声明是否为派生信号 `x = Signal.computed(...)` /
// `x = Signal.Computed(...)`。前缀大小写无关：`signal.computed(...)` 同样成立
// （官方语法糖已放开小写前缀，与 emit_external 的 isSignalSugarPrefix 同口径）。
// 对齐 compiler.computedAssignTarget：右侧首个值的调用接收者必须是 Signal/signal
// 占位前缀、方法名 computed/Computed。只读 View/Children，不改树。
func isComputedBinding(n *Node, v *VarView) bool {
	if n == nil || v == nil || len(v.Values) == 0 {
		return false
	}
	call := v.Values[0]
	if call == nil || call.Kind != NCall {
		return false
	}
	cv, ok := call.View.(*CallView)
	if !ok || cv.Callee == nil || cv.Callee.Kind != NSelector {
		return false
	}
	sel, ok := cv.Callee.View.(*SelectorView)
	if !ok || sel.Base == nil || sel.Base.Kind != NIdent {
		return false
	}
	// 前缀占位包名：大写 Signal / 小写 signal 均为语法糖（大小写无关）。
	if sel.Base.Name != "Signal" && sel.Base.Name != "signal" {
		return false
	}
	name := sel.Field.Name
	return name == "computed" || name == "Computed"
}

// collectDecl 登记节点自身声明的名字（不含函数参数，那在 collectFuncBindings）。
func (r *Resolver) collectDecl(n *Node, scope *Scope) {
	switch n.Kind {
	case NVar:
		v, _ := n.View.(*VarView)
		if v == nil {
			return
		}
		t := TypeOf(n)
		kind := BVar
		isSig := n.IsSig
		// let/var x = Signal.computed(...) 派生信号：compiler.collectSignalVars 把
		// computed 赋值目标也登记为信号（BkComputed），读时补 ()。这里等价地把该
		// 声明的 binding 标为 Sig，使裸读（含 JSX getter、block lambda 散叶）补 ()。
		// 声明名位置由 IsDeclName 保护、显式调用由 CallConverted/Callee 保护，不会二次包裹。
		if !isSig && isComputedBinding(n, v) {
			isSig = true
			kind = BSig
		}
		if isSig {
			kind = BSig
		}
		for _, leaf := range v.Names {
			if leaf == nil {
				continue
			}
			b := &Binding{Name: leaf.Name, Kind: kind, Decl: n, Type: t, Scope: scope, Sig: isSig}
			r.attach(leaf, scope.insert(b))
		}
	case NConst:
		for _, c := range n.Children {
			if c.Kind == NIdent && c.Name != "" {
				b := &Binding{Name: c.Name, Kind: BConst, Decl: n, Type: TypeOf(c), Scope: scope}
				r.attach(c, scope.insert(b))
				break
			}
		}
	case NFunc:
		fv, _ := n.View.(*FuncView)
		if fv != nil && fv.Name != nil && fv.Name.Name != "" {
			b := &Binding{Name: fv.Name.Name, Kind: BFunc, Decl: n, Type: TypeOf(n), Scope: scope}
			r.attach(fv.Name, scope.insert(b))
		}
	case NType:
		tv, _ := n.View.(*TypeView)
		if tv != nil && tv.Name != nil && tv.Name.Name != "" {
			b := &Binding{Name: tv.Name.Name, Kind: BType, Decl: n, Scope: scope}
			r.attach(tv.Name, scope.insert(b))
			if tv.Kind == "struct" {
				r.collectStructFields(n, tv)
			} else if tv.Underlying != nil {
				// 具名底层类型（type ID int / type IDs []int / type M map[K]V）：
				// 记下表层名 → 底层类型文本，供 comparable 递归。
				r.typeUnderlying[tv.Name.Name] = TypeOf(tv.Underlying).String()
			}
			// 泛型类型参数在类型体内可见。
			if tv.TypeParams != nil {
				for _, tp := range projectTypeParams(tv.TypeParams) {
					if tp.Name != nil {
						b := &Binding{Name: tp.Name.Name, Kind: BTypeParam, Decl: n, Scope: scope}
						r.attach(tp.Name, scope.insert(b))
					}
				}
			}
		}
	case NImport:
		for _, c := range n.Children {
			if c.Kind == NIdent && c.Name != "" {
				b := &Binding{Name: c.Name, Kind: BImport, Decl: n, Scope: scope}
				r.attach(c, scope.insert(b))
				break
			}
		}
	case NEnum:
		// enum 成员（Red/Green/Blue）包级可见，裸名引用可解析。
		// 成员名叶是 NEnumMember 下的标识符；Decl 指向 enum 声明节点，
		// 使 gxcore 位置查询能定位到成员声明锚点。
		for _, mem := range n.Children {
			if mem.Kind != NEnumMember {
				continue
			}
			for _, leaf := range mem.Children {
				if leaf.Kind == NIdent && leaf.Name != "" {
					b := &Binding{Name: leaf.Name, Kind: BEnumMember, Decl: n, Scope: scope}
					r.attach(leaf, scope.insert(b))
					break
				}
			}
		}
	case NDestructure:
		for _, name := range n.DsNames {
			for _, c := range n.Children {
				if c.Kind == NIdent && c.Name == name && c.Bind == nil {
					b := &Binding{Name: name, Kind: BVar, Decl: n, Scope: scope}
					r.attach(c, scope.insert(b))
					break
				}
			}
		}
		// 短声明 `n := v` 由 collectShortVarDecl 统一处理（带声明位置语义与同作用域复用），
		// 此处不再重复收集，避免产生两个 Binding 或覆盖类型推断结果。
	}
}

// firstNode 返回切片首节点（空则 nil），供短声明从右值推断类型。
func firstNode(ns []*Node) *Node {
	if len(ns) == 0 {
		return nil
	}
	return ns[0]
}

// collectStructFields 建「类型名 → 字段名」表，字段签名按 f.IsSig 精确记录。
func (r *Resolver) collectStructFields(typeNode *Node, tv *TypeView) {
	fields := r.fieldTable[tv.Name.Name]
	if fields == nil {
		fields = map[string]*Binding{}
		r.fieldTable[tv.Name.Name] = fields
	}
	for _, f := range tv.Fields {
		fv, _ := f.View.(*FieldView)
		if fv == nil {
			continue
		}
		// 同行多名字（A, B int）每个名字都登记同一字段类型；嵌入字段（io.Reader）
		// 以其类型末段名登记，供 promoted 成员查找。
		names := fv.Names
		if len(names) == 0 && fv.Name != nil {
			names = []*Node{fv.Name}
		}
		if f.IsEmbedded && fv.Type != nil && len(names) == 0 {
			// 嵌入字段：取类型文本末段（io.Reader → Reader，*T → T）。
			tn := typeKey(TypeOf(fv.Type))
			if tn == "" {
				tn = fv.Type.Text()
			}
			if nm := lastIdentText(tn); nm != "" {
				names = []*Node{fv.Type}
				b := &Binding{Name: nm, Kind: BField, Decl: f, Type: TypeOf(fv.Type)}
				fields[nm] = b
			}
		}
		ft := TypeOf(f)
		for _, nm := range names {
			if nm == nil || nm.Name == "" {
				continue
			}
			b := &Binding{Name: nm.Name, Kind: BField, Decl: f, Type: ft, Sig: f.IsSig}
			fields[nm.Name] = b
			r.attach(nm, b)
		}
	}
}

// lastIdentText 取限定名/类型的最后一段标识符（io.Reader → Reader，*T → T）。
// 从后向前扫出末尾连续的标识符字节（字母/数字/下划线/UTF-8 高位字节）。
func lastIdentText(s string) string {
	i := len(s)
	for i > 0 {
		c := s[i-1]
		if c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c >= 0x80 {
			i--
			continue
		}
		break
	}
	return s[i:]
}

// collectMethods 建「receiver 类型名 → 方法名 → BFunc 绑定」表，
// 让选择器尾字段可按 receiver 静态类型判定是方法还是属性。
// 覆盖两种声明形态：
//   - func (t T) Inc() ... / func (t *T) Inc() ...  → NFunc + FuncView.Recv
//   - type I interface { Foo() }                    → NType(interface) 内的 NMethod
func (r *Resolver) collectMethods(root *Node) {
	walk(root, func(n *Node) bool {
		switch n.Kind {
		case NFunc:
			fv, _ := n.View.(*FuncView)
			if fv == nil || fv.Recv == nil || fv.Name == nil || fv.Name.Name == "" {
				return true
			}
			// receiver 类型名取 receiver 括号首个参数的类型，统一去指针 '*'。
			for _, pv := range projectParams(fv.Recv) {
				if pv.Type == nil {
					continue
				}
				recv := derefTypeName(TypeOf(pv.Type))
				if recv == "" {
					continue
				}
				b := &Binding{Name: fv.Name.Name, Kind: BFunc, Decl: n, Scope: r.File}
				r.methodPut(recv, fv.Name.Name, b)
				break
			}
		case NType:
			tv, _ := n.View.(*TypeView)
			if tv == nil || tv.Name == nil || tv.Name.Name == "" {
				return true
			}
			// interface 方法：NMethod 是散叶签名（无结构化 Results），返回类型由推断兜底。
			for _, m := range tv.Methods {
				if m == nil || m.Name == "" {
					continue
				}
				b := &Binding{Name: m.Name, Kind: BFunc, Decl: m, Scope: r.File}
				r.methodPut(tv.Name.Name, m.Name, b)
				// 接口方法名叶补绑定（仅挂叶，不入包级作用域——接口方法名
				// 跨接口可重复，非包级符号）。emit 期 identName→boundPrivateName
				// 据此保护私有方法名不被同名 pub 符号的全局映射污染
				// （如 TextEditing.text 与 EditorState.text 并存时 text 被错误大写）。
				for _, c := range m.Children {
					if c != nil && c.Kind == NIdent && c.Name == m.Name {
						r.attach(c, b)
						break
					}
				}
			}
		}
		return true
	})
}

func (r *Resolver) methodPut(typeName, name string, b *Binding) {
	methods := r.methodTable[typeName]
	if methods == nil {
		methods = map[string]*Binding{}
		r.methodTable[typeName] = methods
	}
	methods[name] = b
}

// collectAnonymousStructs 为匿名 struct{...} 类型按【结构文本】建字段表，
// 使 `x := struct{ inner struct{ v int } }{}; x.inner.v` 这类链式选择能逐段解析。
// 内层匿名 struct 同样登记（递归 walk 会覆盖每个 NStructType 节点）。
func (r *Resolver) collectAnonymousStructs(root *Node) {
	walk(root, func(n *Node) bool {
		if n.Kind != NStructType {
			return true
		}
		key := typeKey(TypeOf(n))
		if key == "" {
			return true
		}
		fields := r.fieldTable[key]
		if fields == nil {
			fields = map[string]*Binding{}
			r.fieldTable[key] = fields
		}
		// 从 struct body（NBlock）逐字段登记。
		var body *Node
		for _, c := range n.Children {
			if c.Kind == NBlock {
				body = c
				break
			}
		}
		if body == nil {
			return true
		}
		for _, f := range body.Children {
			if f.Kind != NField {
				continue
			}
			fv, _ := f.View.(*FieldView)
			if fv == nil || fv.Name == nil || fv.Name.Name == "" {
				continue
			}
			fields[fv.Name.Name] = &Binding{Name: fv.Name.Name, Kind: BField, Decl: f, Type: TypeOf(f), Sig: f.IsSig}
		}
		return true
	})
}

// collectFuncBindings 把 receiver / 参数 / 命名返回值登记进函数作用域。
func (r *Resolver) collectFuncBindings(fn *Node, scope *Scope) {
	if fn.Kind == NFunc {
		fv, _ := fn.View.(*FuncView)
		if fv == nil {
			return
		}
		if fv.TypeParams != nil {
			for _, tp := range fv.TypeParamsList {
				if tp.Name != nil {
					b := &Binding{Name: tp.Name.Name, Kind: BTypeParam, Decl: fn, Scope: scope}
					r.attach(tp.Name, scope.insert(b))
				}
			}
		}
		if fv.Recv != nil {
			r.collectParamParen(fv.Recv, BRecv, fn, scope)
		}
		if fv.Params != nil {
			r.collectParamParen(fv.Params, BParam, fn, scope)
		}
		if fv.Results != nil {
			r.collectResultNames(fv.Results, fn, scope)
		}
		return
	}
	// 函数字面量：参数括号是首个 NParen。
	for _, c := range fn.Children {
		if c.Kind == NParen {
			r.collectParamParen(c, BParam, fn, scope)
			break
		}
	}
}

func (r *Resolver) collectParamParen(paren *Node, kind BindKind, decl *Node, scope *Scope) {
	for _, pv := range projectParams(paren) {
		if pv.Name == nil || pv.Name.Name == "" {
			continue
		}
		b := &Binding{Name: pv.Name.Name, Kind: kind, Decl: decl, Type: TypeOf(pv.Type), Scope: scope}
		r.attach(pv.Name, scope.insert(b))
	}
}

// collectResultNames 识别命名返回值 `(n int, err error)`：显著子节点中
// 相邻的 NIdent + 类型节点，前者是名字。匿名返回 `(int, error)` 不登记。
func (r *Resolver) collectResultNames(results *Node, decl *Node, scope *Scope) {
	sig := significantChildren(results)
	for i := 0; i+1 < len(sig); i++ {
		if sig[i].Kind != NIdent || sig[i].Name == "" {
			continue
		}
		if !isTypeKind(sig[i+1].Kind) {
			continue
		}
		b := &Binding{Name: sig[i].Name, Kind: BResult, Decl: decl, Type: TypeOf(sig[i+1]), Scope: scope}
		r.attach(sig[i], scope.insert(b))
		i++ // 跳过类型节点
	}
}

// collectForInit 解析 for header 散叶中的 `n := ...` / `for k, v := range ...`，
// 把 := 之前的所有 NIdent 登记为循环作用域内的变量（遮蔽外层同名 sig）。
func (r *Resolver) collectForInit(h *Node, scope *Scope) {
	// 【AST P1-3】结构化优先：ForInit 是承载 `i := 0` / `i, v := range xs` 的 NAssign
	// 子树，用其 AssignView.LHS 登记变量（IsRange 的 range 左侧同理）。
	if init := h.ForInit; init != nil {
		if av, ok := init.View.(*AssignView); ok {
			for _, lhs := range av.LHS {
				if lhs.Kind == NIdent && lhs.Name != "" {
					b := &Binding{Name: lhs.Name, Kind: BVar, Decl: init, Scope: scope, DeclFrom: init.To, declFromSet: true}
					r.attach(lhs, scope.insert(b))
				}
			}
			return
		}
	}
	// 回退：手工构造的树（无 ForInit/AssignView），沿用旧散叶扫描。
	sig := significantChildren(h)
	eq := -1
	for i, c := range sig {
		if (c.Kind == NPunct || c.Kind == NAssign) && c.Text() == ":=" {
			eq = i
			break
		}
	}
	if eq < 0 {
		return
	}
	end := shortDeclEndNode(sig, eq, h)
	for i := 0; i < eq; i++ {
		if sig[i].Kind == NIdent && sig[i].Name != "" {
			b := &Binding{Name: sig[i].Name, Kind: BVar, Decl: h, Scope: scope, DeclFrom: end, declFromSet: true}
			r.attach(sig[i], scope.insert(b))
		}
	}
}

// shortDeclEndNode 定位短声明 `:=` 的生效锚点：优先取 `:=` 所在的 NAssign 节点
// （其 To 即整条短声明语句的结束）；散叶回退时取 RHS 最末节点的 To。
// 生效锚点用于给短声明绑定打上 DeclFrom——RHS 引用位于其之前，故按位置语义
// 看不到新变量、自然回退到外层（sig），LHS 遮蔽后的引用位于其后则用新变量。
func shortDeclEndNode(sig []*Node, eq int, fallback *Node) (end int) {
	if eq >= 0 && eq < len(sig) && sig[eq].Kind == NAssign {
		return sig[eq].To
	}
	if eq >= 0 && eq < len(sig) {
		return sig[eq].To
	}
	if fallback != nil {
		return fallback.To
	}
	return -1
}

// collectShortVarDecl 处理语句块中的 `x := v` / `a, b := pair()` 短声明：
// 把 := 左侧标识符登记为当前作用域的普通变量（Sig=false），遮蔽外层同名 sig。
// 只有 NAssign 的顶层 `:=` 才触发；`=` 赋值不登记。
//
// 同作用域复用（第三轮复核 #1）：Go 短变量声明在同一作用域已有同名变量时
// 复用其 Binding（至少声明一个新变量的前提下），而非创建新 Binding；仅当本层
// 不存在同名变量时才新建（此时自然遮蔽外层同名符号，如包级 sig）。scope.insert
// 正是「本层已有则复用、否则新建」的语义，故此处用 insert 而非无条件覆盖的
// insertShadow，保证前后两处 x 的语义身份一致（类型推断 / IDE 跳转 / 引用查找）。
func (r *Resolver) collectShortVarDecl(n *Node, scope *Scope) {
	sig := significantChildren(n)
	eq := -1
	for i, c := range sig {
		if (c.Kind == NPunct || c.Kind == NAssign) && c.Text() == ":=" {
			eq = i
			break
		}
	}
	if eq <= 0 {
		return
	}
	// Go 规则：短变量声明至少需要一个新变量。若本条 := 的全部 LHS 名字都已
	// 在本层 scope.Names 中存在（且有效名字非空），则属于「no new variables on
	// left side of :=」的非法重复声明，记录供诊断通道报 no-new-variables。
	// 注意：只查本层 Names（不含外层）——外层同名时本层 insert 会新建遮蔽绑定，
	// 是新变量，合法；内层块同理有独立 scope。
	lhsCount := 0
	allExisting := true
	for i := 0; i < eq; i++ {
		c := sig[i]
		if c.Kind == NIdent && c.Name != "" && c.Name != "_" {
			lhsCount++
			if scope.Names[c.Name] == nil {
				allExisting = false
			}
		}
	}
	if lhsCount > 0 && allExisting {
		r.noNewVarDecls[n] = true
	}

	// n 本身就是 NAssign 节点，其 To 是整条短声明语句（含 RHS）的结束；
	// RHS 引用位于其之前、后续语句位于其后，正好是词法生效分界。
	end := n.To
	for i := 0; i < eq; i++ {
		c := sig[i]
		if c.Kind == NIdent && c.Name != "" && c.Name != "_" {
			b := &Binding{Name: c.Name, Kind: BVar, Decl: n, Scope: scope, DeclFrom: end, declFromSet: true}
			r.attach(c, scope.insert(b))
		}
	}
}

// collectStmtInit 处理 if/switch/case 头部里的短声明（含被 parser 塞进条件表达式的散叶）。
// 在语句显著叶里找首个 :=，其前紧邻的 NIdent 是本作用域新变量，遮蔽外层同名 sig。
func (r *Resolver) collectStmtInit(n *Node, scope *Scope) {
	sig := significantChildren(n)
	eq := -1
	for i, c := range sig {
		if (c.Kind == NPunct || c.Kind == NAssign) && c.Text() == ":=" {
			eq = i
			break
		}
	}
	if eq <= 0 {
		return
	}
	// 生效锚点用 := 所在的 NAssign 节点（To=短声明结束），而非外层 if/switch 节点：
	// 这样条件体/循环体里的引用（位置在锚点之后）能看到新变量，RHS 引用回退到外层。
	end := shortDeclEndNode(sig, eq, n)
	// 从 := 往前收集紧邻的标识符（支持 `n :=` 与 `a, b :=`）。
	for i := eq - 1; i >= 0 && i >= eq-4; i-- {
		c := sig[i]
		if c.Kind == NIdent && c.Name != "" {
			b := &Binding{Name: c.Name, Kind: BVar, Decl: n, Scope: scope, DeclFrom: end, declFromSet: true}
			r.attach(c, scope.insert(b))
		}
	}
}

// collectLambdaParams 解析 lambda 参数（`x => ...` / `(x, y) => ...`），
// 从 LambdaParams 语义字段的名字按序匹配树中的 NIdent 叶。
func (r *Resolver) collectLambdaParams(n *Node, scope *Scope) {
	lps := n.LambdaParams
	if len(lps) == 0 {
		return
	}
	used := map[int]bool{}
	for _, lp := range lps {
		if lp.Name == "" {
			continue
		}
		walk(n, func(c *Node) bool {
			if c == n || used[c.From] {
				return true
			}
			if c.Kind == NIdent && c.Name == lp.Name {
				b := &Binding{Name: lp.Name, Kind: BParam, Decl: n, Type: TypeOfText(lp.TypeText), Scope: scope}
				r.attach(c, scope.insert(b))
				used[c.From] = true
				return false
			}
			return true
		})
	}
}

// alwaysVisibleKind 报告某类绑定在其作用域内是否【无条件】始终可见（无声明位置约束）：
// 函数/receiver/lambda 参数、命名返回值、类型参数、import、enum 成员。
// 这些绑定一旦进入作用域即对整段作用域可见，DeclFrom 记为 -1。
//
// 其余类别（var/const/type/sig/func/短声明/destructure）是否始终可见取决于
// 声明所在作用域：包级声明（b.Scope == r.File）由 setDeclFrom 单独判为 -1；
// 局部声明一律从声明结束处（b.Decl.To）生效——Go 的局部 const/type 与局部 var
// 一样，声明前引用应回退到外层同名符号，而不是被后续局部声明遮蔽。
func alwaysVisibleKind(k BindKind) bool {
	switch k {
	case BEnumMember, BParam, BRecv, BResult, BTypeParam, BImport:
		return true
	}
	return false
}

// setDeclFrom 计算绑定的生效位置。r.File 已建立后调用。
//   - 始终可见类别、或声明所在作用域就是文件(package)作用域 → -1；
//   - 其余局部绑定 → 声明节点的 To（语句结束处生效），引用位置 >= To 才可见。
func (r *Resolver) setDeclFrom(b *Binding) {
	if b == nil || b.declFromSet {
		return
	}
	b.declFromSet = true
	if alwaysVisibleKind(b.Kind) || (r != nil && b.Scope == r.File) {
		b.DeclFrom = -1
		return
	}
	if b.Decl != nil {
		b.DeclFrom = b.Decl.To
	}
}

// attach 把声明名叶绑到 Binding，并登记为声明位置。
func (r *Resolver) attach(leaf *Node, b *Binding) {
	if leaf == nil || b == nil {
		return
	}
	r.setDeclFrom(b)
	leaf.Bind = b
	r.declLeaves[leaf] = true
}

// IsDeclName 报告节点是否为声明名叶（而非引用）。生成期据此跳过声明位置的读调用化。
// 优先用 Parse 时记录的 declLeaves 集合；树未被解析时退化为「Bind.Decl 指向自身父声明」。
func (r *Resolver) IsDeclName(n *Node) bool {
	if n == nil {
		return false
	}
	if r != nil && r.declLeaves != nil {
		return r.declLeaves[n]
	}
	return n.Bind != nil && n.Bind.Decl != nil
}

// ---------------------------------------------------------------------------
// Pass 2：解析引用（自顶向下）
// ---------------------------------------------------------------------------

// 【AST 第五轮】resolveLambdaBodyBlocks / resolveRefsIn 已移除。
// Lambda body 子树（block 与 expr）已在 NLambda.Children 中：collect 主树递归
// 统一进入 body 建作用域 + 收集声明，resolveRefs 主 walk 统一绑定引用。旧的
// 独立 collect+resolveRefsIn 会对同一批节点二次处理（见 lambda_scope_unify_test.go）。

// compositeKeyBinding 解析具名复合字面量 `T{Field: value}` 里的键标识符到字段绑定。
// 判据：n 的父是 NCompositeLit、n 位于花括号内（非首个子类型位），且其后紧跟 ':'；
// 类型名取字面量的类型锚点（NIdent 或 pkg.NSelector 的尾段）。返回该类型的字段绑定，
// 类型或字段查不到时返回 nil。字段类型来自类型锚点，非按名字全局扫描。
func (r *Resolver) compositeKeyBinding(n *Node) *Binding {
	lit := n.Parent
	if lit == nil || lit.Kind != NCompositeLit || len(lit.Children) == 0 {
		return nil
	}
	// 键后（跳 trivia）必须紧跟 ':'，排除值位置的标识符。
	found := false
	for i, c := range lit.Children {
		if c != n {
			continue
		}
		for j := i + 1; j < len(lit.Children); j++ {
			t := lit.Children[j]
			if isTriviaLeaf(t) {
				continue
			}
			if t.Kind == NPunct && t.Text() == ":" {
				found = true
			}
			break
		}
		break
	}
	if !found {
		return nil
	}
	// 类型锚点：第一个孩子（NIdent 类型名 / NSelector 包限定类型）。
	typeNode := lit.Children[0]
	typeName := ""
	switch typeNode.Kind {
	case NIdent:
		typeName = typeNode.Name
	case NSelector:
		// pkg.T 取尾段 T。
		for i := len(typeNode.Children) - 1; i >= 0; i-- {
			c := typeNode.Children[i]
			if c.Kind == NIdent && c.Name != "" {
				typeName = c.Name
				break
			}
		}
	}
	if typeName == "" {
		return nil
	}
	return r.FieldBinding(typeName, n.Name)
}

// isTriviaLeaf 报告节点是否为 trivia 叶。
func isTriviaLeaf(n *Node) bool {
	return n != nil && n.Kind == NTrivia
}

func (r *Resolver) resolveRefs(root *Node) {
	walk(root, func(n *Node) bool {
		if n.Kind != NIdent || n.Name == "" || n.Bind != nil {
			return true // 声明名叶已在 pass1 绑定
		}
		// 选择器尾部：按 receiver 静态类型查成员表——先字段（属性）后方法。
		// 于是遍历到 a.b 时，b.Bind.Kind 直接告诉我们 b 是属性（BField）还是方法（BFunc）。
		if sel, ok := n.Parent.View.(*SelectorView); ok && sel.Field == n {
			n.Bind = r.MemberBinding(r.typeNameOf(sel.Base), n.Name)
			if n.Bind == nil && sel.Base != nil && sel.Base.Kind == NIdent && sel.Base.Bind == nil {
				// 包限定类型引用 `pkg.T`（如当前编译单元的 main.T）：base 是包名
				// 裸标识符，成员表查不到；词法作用域若有同名类型声明即判为类型引用。
				// 只接受 BType，避免误伤真正的字段访问 miss。
				if s := r.nodeScope[n]; s != nil {
					if b := s.Lookup(n.Name); b != nil && b.Kind == BType {
						n.Bind = b
					}
				}
			}
			return true
		}
		// 散叶 selector 尾部：switch tag / for range 头等位置的控制头表达式未建成
		// NSelector，selector 只是父节点下的散叶（s / . / preedit）。这里按同样的
		// 「前一有效兄弟是 '.'，再前是 base」识别，按 base 静态类型查成员表绑定，
		// 使 sig 字段读能被 emit 识别并补 ()。不改树结构，不影响 Print 恒等。
		if n.Bind == nil {
			if b := r.bindLooseSelectorField(n); b != nil {
				n.Bind = b
				return true
			}
		}
		// 复合字面量键：Person{Name: v} 的 Name 住在 Person 的字段作用域，
		// 不在词法链上。按字面量类型名查字段表（非按名字全局扫描）。
		if b := r.compositeKeyBinding(n); b != nil {
			n.Bind = b
			return true
		}
		if s := r.nodeScope[n]; s != nil {
			// 位置感知查找：引用只能看到在其位置前已生效的声明。这样声明前引用
			// 会跳过后续局部声明、绑定到外层（可能是 sig）；短声明 RHS 同理回退到
			// 外层。位置信息不可用时（手工 AST，From<=0）LookupAt 退化为 Lookup。
			n.Bind = s.LookupAt(n.Name, n.From)
		}
		return true
	})
	// 【AST 第五轮】原 LambdaBodyExpr 的 Bind 拷贝段已移除：expr 子树已在
	// NLambda.Children 中，上面的主 walk 已直接绑定其中标识符（含 sig 读补 ()、
	// pub 改名所需的 Bind），无需再按 token 位置从 Children 拷贝。
}

// derefTypeName 逐层去指针/取具名类型名，用于把 *T / **T 归一到 T。
func derefTypeName(t TypeInfo) string {
	for t.Kind == TPointer && len(t.Elem) > 0 {
		t = t.Elem[0]
	}
	return t.Name
}

// typeKey 返回类型在字段/方法表中的键：具名类型取 Name；匿名结构类型取结构文本。
// 匿名 struct{...} 无名字，但同一结构文本的类型共享成员表（见 collectAnonymousStructs）。
func typeKey(t TypeInfo) string {
	t = derefTypeInfo(t)
	if t.Name != "" {
		return t.Name
	}
	if (t.Kind == TStruct || t.Kind == TInterface) && t.Text != "" {
		return t.Text
	}
	return t.Name
}

func derefTypeInfo(t TypeInfo) TypeInfo {
	for t.Kind == TPointer && len(t.Elem) > 0 {
		t = t.Elem[0]
	}
	return t
}

// typeNameOf 求表达式的静态类型名（受控子集：标识符/链式选择器/调用取返回）。
func (r *Resolver) typeNameOf(n *Node) string {
	if n == nil {
		return ""
	}
	switch n.Kind {
	case NIdent:
		if n.Bind != nil {
			// 指针 receiver（t *T）去 '*' 取元素类型名，与 methodTable/fieldTable 的键对齐。
			if name := derefTypeName(n.Bind.Type); name != "" {
				return name
			}
		}
		// 未解析身份的裸标识符（如包名）——保守返回空，避免误匹配字段表。
		return ""
	case NSelector:
		if v, ok := n.View.(*SelectorView); ok {
			baseType := r.typeNameOf(v.Base)
			if b := r.FieldBinding(baseType, v.Field.Name); b != nil && b.Type.Name != "" {
				return b.Type.Name
			}
		}
	case NCall:
		if v, ok := n.View.(*CallView); ok && v.Callee != nil && v.Callee.Kind == NIdent {
			if v.Callee.Bind != nil && v.Callee.Bind.Kind == BType {
				return v.Callee.Name
			}
		}
	}
	return ""
}

// bindLooseSelectorField 为「散叶 selector」的尾部标识符绑定成员 Binding。
// 控制头（switch tag / for range）里的 selector 未建成 NSelector，只有一个
// NIdent('.') 把 base 与字段分开、三者都是父节点的散叶。识别形态 [base, '.', n]
// （跳过 trivia），按 base 的静态类型查字段/方法表，绑定返回给 n。
// 只在本文件成员表能明确命中时返回，避免误绑外部/未知符号。
func (r *Resolver) bindLooseSelectorField(n *Node) *Binding {
	if n == nil || n.Parent == nil || n.Kind != NIdent || n.Name == "" {
		return nil
	}
	kids := n.Parent.Children
	at := -1
	for i, c := range kids {
		if c == n {
			at = i
			break
		}
	}
	if at < 2 {
		return nil
	}
	// 前一个有效兄弟必须是 '.'
	j := at - 1
	for j >= 0 && kids[j].Kind == NTrivia {
		j--
	}
	if j < 0 || kids[j].Kind != NPunct || kids[j].Tok.Text != "." {
		return nil
	}
	// 再前一个是 base（标识符）
	k := j - 1
	for k >= 0 && kids[k].Kind == NTrivia {
		k--
	}
	if k < 0 || kids[k].Kind != NIdent {
		return nil
	}
	base := kids[k]
	typeName := r.typeNameOf(base)
	if typeName == "" {
		return nil
	}
	return r.MemberBinding(typeName, n.Name)
}
