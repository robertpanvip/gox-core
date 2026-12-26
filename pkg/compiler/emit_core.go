// emitter.go —— 基于只读 AST 树的「节点级旁路生成」范式（用户钦定方向）
//
// 用户的原话设计：遍历到某个 node 时就知道它是什么，读 sig 就加 `()`，
// 写就改成 `name(value)` 的函数调用形式——直接在写的时候改写，不回写输入树。
//
// 与 lower.go 的本质区别：
//   - lower.go：原地改 TextOverride/Dropped/Children，靠叶子序列 + offset 补丁。
//   - Emitter：只读树做一次前序遍历，按节点 Kind 分发到唯一一条输出逻辑，另建
//     字符串；节点自带 From/To + Tok.Pos，sourcemap 天然可得。
//
// 【无规则顺序】每个节点类型只有一条确定逻辑，不存在「规则数组 + 命中即止」，
// 因此没有「这个 pass 放前面还是后面」的问题。pub 改名与 sig 读这类横切变换
// 统一在叶子输出 leafEmitted 里组合（先改名、再决定是否加 `()`）——特性各改各的
// 节点/位置，互不排队。这正是用户直觉的「拿只读树当骨架、直接改写生成文本」。
package compiler

import (
	"sort"
	"strings"
	"unicode"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// EmitCtx 是生成期的语义上下文（只读输入树，不写回树）。
//
// sig 判定直接读标识符节点的 Bind（Parse 已按词法作用域解析，遮蔽天然生效），
// 不用全局名字集合。pub 改名用 pre-pass 收集的 nameCase，声明名与引用联动。
type EmitCtx struct {
	resolver *Resolver

	// imports 是生成期需要注入到 package 之后的 import 行（文件级、去重）。
	imports    []string
	importSeen map[string]bool
	// importPkgs 是源码已 import 的包名集合，避免注入重复 import（对齐 syntax.ReconcileImports）。
	importPkgs map[string]bool

	// nameCase 是 pub 可见性降级的书写名→产物名映射（pre-pass 收集，全局联动）。
	nameCase map[string]string

	// collectionsActive 标记源码是否含链式小写集合方法调用（.map(/.filter(...）。
	// syntax.transformCollections 以此门控全部集合变换，无链调用时 []T 原样保留。
	collectionsActive bool
	// listVars 是声明类型为切片（提升为 list.List）的变量名集合——这些接收者无需再包 list.Of。
	listVars map[string]bool

	// enum 降级注册表（pre-pass 收集，供声明生成与引用改写联动）：
	//   enumTypes   裸类型名 → 降级类型名（Color → p_Color，pub → Color）
	//   enumMembers enum名.成员 → 常量名（Color.Red → p_ColorRed）
	//   enumConsts  拼接常量名 → 降级常量名（ColorRed → p_ColorRed）
	enumTypes   map[string]string
	enumMembers map[string]string
	enumConsts  map[string]string

	// comps 是组件契约表（component→props struct→字段/sig），供强类型组件调用、
	// sig 字段 prop 分档、For item 精确逃逸共用（pre-pass 从 AST 收集）。
	comps map[string]*CompContract

	// privateFields 是本文件私有 struct 字段名 + 方法名（小写开头，排除 nameCase
	// 中的 pub/降级名），供 external 大小写还原保护 selector 右侧的自身私有符号。
	privateFields map[string]bool

	// sigFields 是本文件所有 sig 字段的书写名集合（来自组件契约的 props struct）。
	// JSX 插值里的 `props.xxx` 若为 sig 字段，emit 需补 getter 调用 `()`。
	sigFields map[string]bool

	// signalAlias 是源码已 import 的 runtime/signal 包别名（可能带别名或默认 signal）。
	// 对齐 syntax.ReconcileImports：源码已导入该路径则复用其别名、不重复注入 import；
	// 否则用占位名 Signal 并注入 signalImportLine。空串表示源码未导入。
	signalAlias string

	// --- 默认值整套（对齐 compiler stripDefaults/expandDefaultsByTree/
	// transformObjectLitsWithDefaults/injectApplyDefaultFuncs）---
	// funcDefaults: 函数名 → 参数默认值定义（声明处 =expr 剥离、调用点补缺）。
	funcDefaults map[string]*funcDefaultDef
	// structLayouts: 类型名 → struct 字段顺序 + 默认值布局（对象字面量补全/genD）。
	structLayouts map[string]*structDefaultLayout
	// defaultDrop: emit 期需跳过输出的叶子（声明处 `= expr` 的 '=' 与默认表达式节点）。
	defaultDrop map[*Node]bool
	// pendingGenDFuncs: 需注入到文件末尾的 applyDefaults 函数源码（稳定排序后注入）。
	pendingGenDFuncs []string
	// ptrArgs: 期望 *T 而实参写作裸 T{...} 的复合字面量节点，emit 期补 '&'
	// （对齐 syntax.adaptPtrCompositeArgs）。
	ptrArgs map[*Node]bool
	// rootImports: import path 后缀 → 源码别名（ReconcileImports 复用别名）。
	rootImports map[string]string

	// contractSnap 是同包兄弟文件契约快照（可选注入）。注入后：
	//   - mergeContractSnapshot 把跨文件组件契约并入 comps（<Popover/> 命中 PopoverProps）；
	//   - mergeFieldDefaultsSnapshot 把跨文件 struct 字段默认值并入 structLayouts；
	//   - packageSigs 把跨文件包级 sig 名清单并入，供 isSigRef 在 Bind==nil 时兜底。
	// nil 时完全等价 NewEmitCtx（单文件模式零回归）。
	contractSnap *syntaxapi.ContractSnapshot

	// packageSigs 是同包兄弟文件的包级 sig 名清单（来自 contractSnap.PackageSigs）。
	// 仅在 isSigRef 发现本文件 Bind==nil（名字由兄弟文件声明）时查表补 ()；
	// 本文件有声明（含遮蔽局部变量/参数）时 Bind 优先，不受影响。
	packageSigs map[string]bool

	// packageVoidFuncs 是同包所有文件无返回值顶层函数名清单（来自 contractSnap）。
	// 供 JSX 插值 fragment 的 lambda 返回推断校正：fragment 单独 parse 时看不到
	// 宿主/兄弟文件函数声明，会把调用无返回值函数的箭头误推成有返回值。
	packageVoidFuncs map[string]bool

	// localCompParams 是本文件声明的组件函数 → 首参类型文本。空串表示无参数组件，
	// JSX 调用应生成 Name()；用于校验跨文件契约是否与本文件签名一致。
	localCompParams map[string]string
}

// NewEmitCtx 复用 Parse 时投影好的绑定（若树未解析则补做一次，保证独立可用）。
func NewEmitCtx(root *Node) *EmitCtx {
	return NewEmitCtxWithSnapshot(root, nil)
}

// NewEmitCtxWithSnapshot 在 NewEmitCtx 基础上注入同包兄弟文件契约快照：跨文件组件
// 契约并入 comps、跨文件 struct 字段默认值并入 structLayouts。nil 快照完全等价于
// NewEmitCtx（单文件模式零回归）。这是跨文件组件调用（<Popover/>）命中 struct props
// 契约与默认值补全的入口（对齐 syntax.CompileWithContracts）。
func NewEmitCtxWithSnapshot(root *Node, snap *syntaxapi.ContractSnapshot) *EmitCtx {
	r := resolverFor(root) // 复用 ParseContext 挂载的共享 Resolver（frontend_context.go）
	c := &EmitCtx{
		resolver: r, importSeen: map[string]bool{}, listVars: map[string]bool{},
		enumTypes: map[string]string{}, enumMembers: map[string]string{}, enumConsts: map[string]string{},
		importPkgs:   collectImportPaths(root),
		contractSnap:     snap,
		packageSigs:      map[string]bool{},
		packageVoidFuncs: map[string]bool{},
	}
	// 跨文件包级 sig：兄弟文件声明的 sig 在本文件 Bind 解析不到，靠此清单兜底。
	if snap != nil {
		for name := range snap.PackageSigs {
			c.packageSigs[name] = true
		}
		for name := range snap.PackageVoidFuncs {
			c.packageVoidFuncs[name] = true
		}
	}
	c.nameCase = buildNameCase(root, r)
	// 跨文件顶层声明改名：兄弟文件的 const/var/func（C_BG → p_C_BG）在本文件
	// buildNameCase 收集不到，用快照兜底。本文件已有映射优先（遮蔽零回归）。
	if snap != nil {
		for name, mapped := range snap.NameCase {
			if _, exists := c.nameCase[name]; !exists {
				c.nameCase[name] = mapped
			}
		}
	}
	c.collectionsActive, c.listVars = detectCollections(root)
	c.collectEnums(root)
	c.comps = collectCompContracts(root, r)
	// 跨文件组件契约：把兄弟文件的 comp/props struct/sig 字段并入（本文件优先）。
	mergeContractSnapshot(c.comps, snap)
	c.privateFields = collectExternalPrivateFields(root, c.nameCase)
	// 跨文件包级私有符号并入（本文件优先）：selector 右侧私有成员不做 upperFirst 还原。
	if snap != nil {
		for name := range snap.PrivateMembers {
			c.privateFields[name] = true
		}
	}
	c.sigFields = collectSigFields(c.comps)
	c.signalAlias = collectSignalAlias(root)
	c.rootImports = collectRootImports(root)
	c.collectDefaults(root)
	c.localCompParams = collectLocalCompParams(root)
	// 跨文件字段默认值：把兄弟文件的 struct 字段默认值并入（本文件优先）。
	c.mergeFieldDefaultsSnapshot()
	return c
}

// collectLocalCompParams 收集本文件 func Name(p T) 的首参类型文本（T 为书写名）。
// 与 syntax.collectCompContracts 不同，这里不要求 T 是本文件具名 struct——
// scene.Props 等selector 类型也收集，用于拦截跨文件契约误覆盖本文件组件定义。
func collectLocalCompParams(root *Node) map[string]string {
	out := map[string]string{}
	if root == nil {
		return out
	}
	walk(root, func(n *Node) bool {
		if n.Kind != NFunc {
			return true
		}
		fv, _ := n.View.(*FuncView)
		if fv == nil || fv.Name == nil {
			return true
		}
		if len(fv.ParamsList) == 0 {
			out[fv.Name.Name] = ""
			return true
		}
		p := fv.ParamsList[0]
		if p.Type == nil {
			return true
		}
		out[fv.Name.Name] = strings.TrimSpace(TypeOf(p.Type).String())
		return true
	})
	return out
}

// collectRootImports 建 import path → 别名的映射（ReconcileImports 复用别名）。
// key 同时存完整 path 与各已知后缀，方便按后缀查询。
func collectRootImports(root *Node) map[string]string {
	out := map[string]string{}
	for _, sp := range importSpecs(root) {
		out[sp.path] = sp.alias
		for _, suffix := range pkgSuffixes {
			if strings.HasSuffix(sp.path, suffix) {
				out[suffix] = sp.alias
			}
		}
	}
	return out
}

// buildNameCase 是 pub 可见性降级的 pre-pass：收集"书写名→产物名"映射，对齐
// syntax.buildCaseMap + pub 提升。规则：
//   - pub 声明（Decl.IsPub）且小写开头 → upperFirst（提升导出）；
//   - 无 pub 且大写开头、且会出现在产物的声明 kind → p_ + 名（私有化）；
//   - import 别名、参数/局部、label 等不纳入（Kind/作用域判据）。
//
// 声明名叶与引用叶共享同一书写名，故一张全局映射即可联动改写（与 compiler
// 按名字 emit 时统一替换等价，但在 AST 上按 Bind.Decl 精确判定，不误伤遮蔽）。
func buildNameCase(root *Node, r *Resolver) map[string]string {
	out := map[string]string{}
	if r == nil || r.declLeaves == nil {
		return out
	}
	for leaf := range r.declLeaves {
		if leaf.Kind != NIdent || leaf.Name == "" || leaf.Bind == nil {
			continue
		}
		b := leaf.Bind
		switch b.Kind {
		case BFunc, BType, BVar, BConst, BField:
		default:
			continue // import 别名 / 参数 / 接收者 / 结果 / 类型参数豁免
		}
		decl := b.Decl
		if decl == nil || !isTopLevelDecl(decl) {
			continue
		}
		name := leaf.Name
		upper := isUpperStartName(name)
		// const/var 分组内，Resolver 只登记首个名字叶且 Decl 指向分组节点
		// （IsPub 缺省）。分组内的 pub 是紧邻名字叶前的 NKeyword 兄弟，需在此
		// 补判，否则 pub 常量会被误私有化为 p_ 名。
		isPub := decl.IsPub || groupedLeafHasPubPrefix(leaf)
		if isPub {
			if !upper {
				if _, exists := out[name]; !exists {
					out[name] = upperFirst(name)
				}
			}
			continue // pub 大写本就导出，不改
		}
		if upper {
			if _, exists := out[name]; !exists {
				out[name] = "p_" + name
			}
		}
		// 无 pub 小写原样。
	}
	return out
}

// groupedLeafHasPubPrefix 判断 const/var 分组内的名字叶前面是否紧邻 pub 修饰符。
// 分组声明（const (...)/var (...)）里 pub 以 NKeyword 兄弟挂在名字叶前，而
// Resolver 登记的 Decl 指向分组节点（IsPub=false），故 buildNameCase 需由此
// 补判，避免 pub 常量/变量被误私有化。仅看紧邻的非 trivia 前一个兄弟。
func groupedLeafHasPubPrefix(leaf *Node) bool {
	if leaf.Parent == nil {
		return false
	}
	sibs := leaf.Parent.Children
	idx := -1
	for i, c := range sibs {
		if c == leaf {
			idx = i
			break
		}
	}
	if idx <= 0 {
		return false
	}
	for i := idx - 1; i >= 0; i-- {
		c := sibs[i]
		if c.Kind == NTrivia {
			continue
		}
		return c.Kind == NKeyword && c.Tok.Text == "pub"
	}
	return false
}

// isTopLevelDecl 判断声明是否在文件/包级（可导出/私有化）而非函数体内。
// struct 字段（NType 下）算顶层；函数/函数字面量体内的 var/const/type 不算。
func isTopLevelDecl(n *Node) bool {
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Kind == NFunc || p.Kind == NFuncLit {
			return false
		}
	}
	return true
}

// isUpperStartName 判断名字首字母是否大写（rune 级，对齐 syntax.isUpperStart）。
func isUpperStartName(s string) bool {
	if s == "" {
		return false
	}
	r := []rune(s)
	return unicode.IsUpper(r[0])
}

// needImport 登记一条待注入 import（去重），Emit 收尾统一插入。
func (c *EmitCtx) needImport(line string) {
	if c.importSeen == nil {
		c.importSeen = map[string]bool{}
	}
	if !c.importSeen[line] {
		c.importSeen[line] = true
		c.imports = append(c.imports, line)
	}
}

// needTplImport 注入模板插值所需 import（fmt/strconv），但若源码已导入该包则跳过，
// 避免与源码原有 import 重复（对齐 syntax.ReconcileImports）。别名场景由收尾的
// reconcileImportPrefixes 把生成文本里的默认包前缀改成源码别名，无需在此处理。
func (c *EmitCtx) needTplImport(prefix, line string) {
	// importPkgs 存源码导入的包名（fmt/strconv 等，含标准库无斜杠路径）；
	// srcHasImport 按 path 后缀匹配（/fmt 等）。两者都要查，避免标准库
	// `import "fmt"` 因后缀带斜杠而漏判，导致重复注入 import。
	if c.importPkgs[prefix] {
		return
	}
	if suffix, ok := pkgSuffixes[prefix]; ok && c.srcHasImport(suffix) {
		return
	}
	c.needImport(line)
}

// needSceneImport 注入 scene import，但若源码已导入 scene 包（含别名）则跳过。
func (c *EmitCtx) needSceneImport() {
	if c.importPkgs["scene"] || c.srcHasImport("/runtime/scene") {
		return
	}
	c.needImport(sceneImportLine)
}

// needListImport 注入 list import，但若源码已导入 list 包（含别名）则跳过。
func (c *EmitCtx) needListImport() {
	if c.importPkgs["list"] || c.srcHasImport("/runtime/list") {
		return
	}
	c.needImport(listImportLine)
}

// emitRule 是用户显式扩展钩子：返回 true 表示已自行输出该节点（含子树）。
// 它不参与内置特性的组合——内置逻辑按 Kind 单一分发，无先后顺序。
type emitRule func(n *Node, out *strings.Builder, ctx *EmitCtx) bool

// Emitter 是节点级旁路生成器。内置特性按 Kind 单一分发；extra 仅为用户 AddRule 的覆盖钩子。
type Emitter struct {
	extra []emitRule
	ctx   *EmitCtx

	// forItemParam 是当前 <For> render body 的 item 参数名（信号化语义）。
	// 非空时 jsxExprText 对该标识符的读补 ()（对齐 syntax.forItemParam），
	// 进入/退出 render body 前后保存恢复以支持嵌套 For。
	forItemParam string

	// scopeAnchor 是 JSX 插值查作用域的锚点节点。箭头 `() => <div>` 的 JSX body
	// 被单独 parse 成 NJsx 叶子、源码坐标丢失（Line=0），直接用它 LookupFrom 会
	// 查不到 sig binding。emitLambda 进入 body 前把锚点设为 lambda 节点（坐标
	// 正确），emitJsx 优先用它。纯 emit 期状态，不改树。
	scopeAnchor *Node

	// spans 为主 Emit 路径的 sourcemap 收集器（复用 generate.go 的 SourceSpan）。
	// nil 时零开销、行为与旧 Emit 完全一致；EmitWithMap 会置为非 nil 并在每个
	// 叶子输出点登记「输出区间 → 源码 Pos」映射。
	spans *[]SourceSpan
}

// NewEmitter 创建 emitter。
func NewEmitter(ctx *EmitCtx) *Emitter { return &Emitter{ctx: ctx} }

// AddRule 追加用户自定义生成规则（显式覆盖钩子，优先于内置分发）。
func (e *Emitter) AddRule(r emitRule) { e.extra = append(e.extra, r) }

// Emit 从只读树生成 Go 文本，收尾把登记的 import 统一注入 package 之后。
func (e *Emitter) Emit(root *Node) string {
	return e.emit(root, nil).Text
}

// EmitWithMap 在生成 Go 文本的同时收集 sourcemap span（复用 generate.go 的
// SourceSpan 设施）。spans 仅覆盖叶子输出（标识符/关键字/字面量/标点），这正是
// LSP GoToGx/GxToGo 需要的锚点；编译生成的固定文本（func/.New( 等）映射到触发
// 改写的节点位置。不改变产物文本——Emit 与 EmitWithMap 的 Text 完全一致。
func (e *Emitter) EmitWithMap(root *Node) GenResult {
	var spans []SourceSpan
	return e.emit(root, &spans)
}

// writeLeaf 输出一个叶子的最终文本并登记 sourcemap span。
func (e *Emitter) writeLeaf(n *Node, b *strings.Builder, text string) {
	start := b.Len()
	b.WriteString(text)
	if e.spans == nil || text == "" || n == nil || n.Tok.Pos.Line <= 0 {
		return
	}
	se := n.Tok.Pos
	se.Offset += len(n.Tok.Text)
	se.Col += len(n.Tok.Text)
	*e.spans = append(*e.spans, SourceSpan{
		OutStart: start, OutEnd: b.Len(),
		SrcStart: n.Tok.Pos, SrcEnd: se,
		Origin: n, Generated: text != n.Tok.Text,
	})
}

// emit 是 Emit / EmitWithMap 的共享实现。spans 为 nil 时不采集（零开销）。
func (e *Emitter) emit(root *Node, spans *[]SourceSpan) GenResult {
	e.spans = spans
	var b strings.Builder
	e.emitNode(root, &b)
	body := b.String()
	e.spans = nil
	// applyDefaults 函数（genD…）追加到文件末尾，对齐 syntax.injectApplyDefaultFuncs。
	if len(e.ctx.pendingGenDFuncs) > 0 {
		sort.Strings(e.ctx.pendingGenDFuncs)
		if !strings.HasSuffix(body, "\n") {
			body += "\n"
		}
		body += "\n"
		for _, fn := range e.ctx.pendingGenDFuncs {
			body += fn
		}
	}
	if len(e.ctx.imports) > 0 {
		var delta, at int
		body, delta, at = injectImportsTracked(body, e.ctx.imports)
		shiftSpans(spans, at, delta)
	}
	// ReconcileImports：源码用别名导入 scene/list/strconv/fmt 时，生成引用的默认
	// 前缀改成源码别名（跳过字符串字面量）。signal 走 signalAlias 单独处理。
	aliases := map[string]string{}
	for prefix, suffix := range pkgSuffixes {
		if alias := e.ctx.srcImportAlias(suffix); alias != "" && alias != prefix {
			aliases[prefix] = alias
		}
	}
	body = reconcileImportPrefixes(body, aliases)
	return GenResult{Text: body, Spans: nonNilSpans(spans)}
}

func nonNilSpans(spans *[]SourceSpan) []SourceSpan {
	if spans == nil {
		return nil
	}
	return *spans
}

// shiftSpans 把输出偏移 >= at 的 span 平移 delta（import 注入在 at 处插入文本后）。
func shiftSpans(spans *[]SourceSpan, at, delta int) {
	if spans == nil || delta == 0 {
		return
	}
	for i := range *spans {
		if (*spans)[i].OutStart >= at {
			(*spans)[i].OutStart += delta
		}
		if (*spans)[i].OutEnd >= at {
			(*spans)[i].OutEnd += delta
		}
	}
}

// sortedImports 按 syntax.ReconcileImports 的依赖顺序（list/scene/Signal/strconv/fmt）
// 稳定排序注入的 import 行；未知 import 排在最后，保持相对顺序。
func sortedImports(imports []string) []string {
	rank := func(line string) int {
		switch {
		case strings.Contains(line, "/runtime/list\""):
			return 0
		case strings.Contains(line, "/runtime/scene\""):
			return 1
		case strings.Contains(line, "/runtime/signal\""):
			return 2
		case strings.Contains(line, "\"strconv\""):
			return 3
		case strings.Contains(line, "\"fmt\""):
			return 4
		default:
			return 9
		}
	}
	out := append([]string(nil), imports...)
	sort.SliceStable(out, func(i, j int) bool { return rank(out[i]) < rank(out[j]) })
	return out
}

// injectImportsTracked 与 injectImports 产出一致，但额外返回插入位置 at 与文本增量
// delta，供 sourcemap 平移注入点之后的 span。
func injectImportsTracked(body string, imports []string) (string, int, int) {
	if len(imports) == 0 {
		return body, 0, 0
	}
	imports = sortedImports(imports)
	// 不能用 strings.Index(body, "package ")：包注释里常出现小写
	// `package syscall` 之类文字，会把 import 插进注释块中间，生成非法 Go。
	// 只接受行首（允许缩进）的真实 package 子句。
	pkgIdx := -1
	for off := 0; off < len(body); {
		line := body[off:]
		nl := strings.IndexByte(line, '\n')
		seg := line
		next := len(body)
		if nl >= 0 {
			seg = line[:nl]
			next = off + nl + 1
		}
		trimmed := strings.TrimLeft(seg, " \t")
		if strings.HasPrefix(trimmed, "package ") || strings.HasPrefix(trimmed, "package\t") || trimmed == "package" {
			pkgIdx = off + (len(seg) - len(trimmed))
			break
		}
		off = next
	}
	if pkgIdx < 0 {
		return body, 0, 0
	}
	nl := strings.IndexByte(body[pkgIdx:], '\n')
	if nl < 0 {
		return body, 0, 0
	}
	at := pkgIdx + nl + 1
	var ins strings.Builder
	ins.WriteString("\n")
	for _, imp := range imports {
		ins.WriteString(imp)
		ins.WriteString("\n")
	}
	delta := ins.Len()
	var out strings.Builder
	out.Grow(len(body) + delta)
	out.WriteString(body[:at])
	out.WriteString(ins.String())
	out.WriteString(body[at:])
	return out.String(), at, delta
}

// emitNode 是唯一的分发入口：每个节点走一条确定逻辑，无规则链、无命中即止竞争。
func (e *Emitter) emitNode(n *Node, b *strings.Builder) {
	if n == nil {
		return
	}
	// 声明处默认值剥离（可命中复合节点，不止叶子）。
	if e.ctx.defaultDrop[n] {
		return
	}
	// 用户显式钩子优先（主动覆盖，不参与内置特性顺序）。
	for _, r := range e.extra {
		if r(n, b, e.ctx) {
			return
		}
	}
	// 叶子：统一横切（pub 改名 + sig 读）在此组合。
	if len(n.Children) == 0 {
		// JSX 单 token 叶子：旁挂结构化视图已在 Parse 建好，降级为 scene opcode。
		if n.Kind == NJsx && n.JsxInfo != nil {
			e.emitJsx(n, b)
			return
		}
		// 含 ${...} 的模板先降级为字符串拼接（纯静态反引号原样透传，与 compiler 门控一致）。
		if isTemplateLit(n) && strings.Contains(n.Tok.Text, "${") {
			e.emitTemplate(n, b)
			return
		}
		e.writeLeaf(n, b, e.leafEmitted(n))
		return
	}
	// 结构改写：按 Kind 分发到唯一逻辑；每条自行决定是否接管，不相互排斥顺序。
	switch {
	case n.Kind == NFunc && e.emitFuncInferredReturn(n, b):
		// 省略返回类型的函数：把推断出的类型插到参数表之后（对齐 compiler 的
		// transformFuncReturnInfer）。推断结果旁挂 FuncView.InferredReturn。
		return
	case n.Kind == NVar && n.IsLet && hasTopEq(n):
		e.emitLetDecl(n, b)
		return
	case n.Kind == NVar && n.IsSig:
		e.emitSigDecl(n, b)
		return
	case n.Kind == NField && n.IsSig:
		e.emitSigFieldDecl(n, b)
		return
	case (n.Kind == NAssign || n.Kind == NExprStmt) && n.HasQuestion:
		e.emitQuestion(n, b)
		return
	case n.Kind == NUnion:
		b.WriteString("any")
		return
	case n.Kind == NLambda:
		e.emitLambda(n, b)
		return
	case n.Kind == NDestructure:
		e.emitDestructure(n, b)
		return
	case n.Kind == NEnum:
		e.emitEnum(n, b)
		return
	case n.Kind == NJsx:
		e.emitJsx(n, b)
		return
	case n.Kind == NIf && isTypeGuardIf(n) != nil:
		e.emitTypeGuardIf(n, b)
		return
	case n.Kind == NSliceType && e.ctx.collectionsActive:
		e.emitSliceType(n, b)
		return
	case n.Kind == NCompositeLit && e.ctx.collectionsActive && isSliceCompositeLit(n):
		e.emitSliceCompositeLit(n, b)
		return
	case n.Kind == NCompositeLit && isAnonObjectLit(n) && n.HasInferredType && known(n.InferredType):
		// 匿名对象字面量：建树阶段已把期望类型旁挂到节点，这里只读结果输出类型前缀。
		// 期望类型是外部包限定名（如 app.WindowConfig）时，顶层字段名按 external 口径
		// 大写（title→Title），对齐 syntax.transformCompositeFields；本包类型原样。
		typText := e.coerceAnonStructType(n.InferredType)
		b.WriteString(typText)
		externalType := strings.Contains(typText, ".")
		depth := 0
		for _, c := range n.Children {
			if c.Tok.Text == "{" {
				depth++
			} else if c.Tok.Text == "}" {
				depth--
			}
			if externalType && depth == 1 && c.Kind == NIdent && isLowerStartFront(c.Name) {
				// 字段名（后跟 ':'）→ 大写。
				if fieldFollowedByColon(n, c) {
					b.WriteString(upperFirst(c.Name))
					continue
				}
			}
			e.emitNode(c, b)
		}
		return
	case n.Kind == NCompositeLit && e.emitCompositeLitWithDefaults(n, b):
		// 具名 struct 字面量：缺失字段补全 + sig 字段包装 + genD（对齐 compiler 默认值整套）。
		return
	case n.Kind == NCompositeLit && e.emitExternalCompositeLit(n, b):
		// 外部包类型复合字面量的字段名还原（对齐 syntax.transformCompositeFields）。
		return
	case n.Kind == NCall && e.emitCallWithDefaults(n, b):
		// 调用点补缺失的尾部默认参数（对齐 syntax.expandDefaultsByTree）。
		return
	case n.Kind == NCall && e.ctx.collectionsActive && e.emitChainCall(n, b):
		return
	case n.Kind == NSelector && e.enumMemberConst(n) != "":
		b.WriteString(e.enumMemberConst(n))
		return
	case n.Kind == NSelector && e.ctx.collectionsActive && chainSelectorUpper(n) != "":
		e.emitChainSelector(n, b)
		return
	case n.Kind == NBlock && n.Parent != nil && n.Parent.Kind == NFunc && len(funcUnionParams(n.Parent)) > 0:
		e.emitUnionGuardBlock(n, b)
		return
	case n.Kind == NAssign && isSigAssignNode(n, e.ctx):
		e.emitSigAssign(n, b)
		return
	case n.Kind == NExprStmt && e.emitSigIncDec(n, b):
		// sig 后自增/自减：`count++` 由 parser 建成 NExprStmt→NIncDec
		// （Name=++/--, Children=[操作数, op 叶]），这里直接消费节点发射
		// `count(count() + 1)`，不再扫描父块相邻散叶（AST 第六轮）。
		return
	case n.Kind == NSelector && isSigSelectorRead(n, e.ctx):
		e.emitSigSelector(n, b)
		return
	case n.Kind == NSelector:
		// 普通 selector：右侧字段按外部符号大小写口径还原（对齐 syntax.transformExternal）。
		e.emitExternalSelector(n, b)
		return
	}
	// 默认：递归 Children（叶子横切在 leafEmitted 生效）。
	// 调用参数括号跨行时，Go 要求末参后有尾逗号。只有【最后一个】NParen 子节点
	// 才是实参括号（如 f(x)/obj.f(x)/(((((callee))))(x)）；callee 自身也可能是
	// NParen（多重括号表达式 `((((panic))))(0)`、类型转换调用
	// `(*(*func())(unsafe.Pointer(&x)))()`），这类括号内的 ')' 不参与尾逗号逻辑。
	// 此前对所有 NParen 子节点一律 emitCallParen，导致 callee 括号里第一个 ')' 之后
	// 的闭括号被吞（`((((panic))))` → `((((panic)`，生成非法 Go）。
	callParenIdx := -1
	if n.Kind == NCall {
		for i, c := range n.Children {
			if c.Kind == NParen {
				callParenIdx = i
			}
		}
	}
	for ci, c := range n.Children {
		if ci == callParenIdx {
			e.emitCallParen(c, b)
			continue
		}
		e.emitNode(c, b)
	}
}

// emitCallParen 发射调用参数括号；当参数区含换行且末个有效参数后没有逗号时，
// 在 ')' 之前补尾逗号（避免 `f(\n  func(){}\n)` 这种 Go 语法错误）。
func (e *Emitter) emitCallParen(paren *Node, b *strings.Builder) {
	ch := paren.Children
	closeIdx := -1
	for i, c := range ch {
		if c.Kind == NPunct && c.Text() == ")" {
			closeIdx = i
			break
		}
	}
	if closeIdx < 0 {
		for _, c := range ch {
			e.emitNode(c, b)
		}
		return
	}
	// 参数区 [1, closeIdx) 是否跨行、是否已有尾逗号。
	multiline := false
	lastSig := -1
	for i := 1; i < closeIdx; i++ {
		c := ch[i]
		if c.Kind == NTrivia {
			if strings.Contains(c.Tok.Text, "\n") {
				multiline = true
			}
			continue
		}
		lastSig = i
	}
	hasTrailingComma := lastSig >= 0 && ch[lastSig].Kind == NPunct && ch[lastSig].Text() == ","
	for i := 0; i < closeIdx; i++ {
		e.emitNode(ch[i], b)
		// 逗号紧跟末个有效参数之后（换行 trivia 之前），Go 多行参数表才合法。
		if multiline && i == lastSig && !hasTrailingComma {
			b.WriteString(",")
		}
	}
	e.emitNode(ch[closeIdx], b)
}

// leafEmitted 返回单个叶子的最终文本，两条横切在此【组合】（先改名、再定 sig 读）：
//   - pub 修饰符叶（顶层 NKeyword / 字段位 NIdent）→ 空串（丢弃，保留 trivia）；
//   - 标识符 → 先按 nameCase 改名，再按 Bind 决定是否加 `()`（声明名/CallConverted 除外）。
//
// 这样 sig 变量 `sig Count` 的读会生成 `p_Count()`：pub 改名与 sig 读都生效，
// 与规则顺序无关——这正是单一分发要消除的问题。
// identFollowedByComma 判断标识符后（跳 trivia）紧跟 ','。
// 用于区分字段名的 pub（`pub, priv T`）与 pub 修饰符。
func identFollowedByComma(n *Node) bool {
	if n.Parent == nil {
		return false
	}
	seen := false
	for _, sib := range n.Parent.Children {
		if sib == n {
			seen = true
			continue
		}
		if !seen || sib.Kind == NTrivia {
			continue
		}
		return sib.Kind == NPunct && sib.Tok.Text == ","
	}
	return false
}

func (e *Emitter) leafEmitted(n *Node) string {
	// 默认值声明处的 `= expr` 段：编译后剥离（stripDefaults / collectAndStripFieldDefaults），
	// 只跳过输出、不改树，Print 恒等。
	if e.ctx.defaultDrop[n] {
		return ""
	}
	text := n.Tok.Text
	if n.Kind == NKeyword && text == "pub" {
		return ""
	}
	// followedByDot 判断标识符后（跳 trivia）紧跟 '.'。pkg.Type / map[chan<- pkg.T]
	// 里的包名是散叶标识符，绝不能被 sig 读调用化成 pkg()（os/signal 的
	// map[chan<- os.Signal] 曾因此生成 os().Signal）。真正的 sig 字段访问是
	// NSelector 节点，走 emitSigSelector 分支，不经过裸标识符路径。
	followedByDot := func(n *Node) bool {
		if n.Parent == nil {
			return false
		}
		seen := false
		for _, sib := range n.Parent.Children {
			if sib == n {
				seen = true
				continue
			}
			if !seen || sib.Kind == NTrivia {
				continue
			}
			return sib.Kind == NPunct && sib.Tok.Text == "."
		}
		return false
	}
	// followedByParen 判断标识符后（跳 trivia）紧跟 '('。手写 Go 风格的 sig 读
	// `tool()` 经散叶透传时没有 NCall 节点（calledCallee 拦不住），若再补 "()"
	// 会产出 tool()() 双重调用；此时调用括号由后续散叶原样输出，一次即可。
	followedByParen := func(n *Node) bool {
		if n.Parent == nil {
			return false
		}
		seen := false
		for _, sib := range n.Parent.Children {
			if sib == n {
				seen = true
				continue
			}
			if !seen || sib.Kind == NTrivia {
				continue
			}
			return sib.Kind == NParen || (sib.Kind == NPunct && sib.Tok.Text == "(")
		}
		return false
	}
	if n.Kind == NIdent {
		if text == "pub" && n.Parent != nil && n.Parent.Kind == NField && !identFollowedByComma(n) {
			// 字段 pub 修饰符。但 `pub, priv any` 中 pub 是字段名（后跟 ','），
			// 是合法 Go 标识符，不能当修饰符剥离（曾生成非法的 `, priv any`）。
			return ""
		}
		// 散叶 selector 右侧（箭头 block lambda body 等平铺 token 流）：
		// 先按 external 口径还原大小写，与真正的 NSelector 分支等价。
		if ext, ok := e.flatSelectorField(n); ok {
			if e.ctx.isSigRef(n) && !n.CallConverted && !e.ctx.resolver.IsDeclName(n) && !calledCallee(n) && !followedByParen(n) {
				ext += "()"
			}
			return ext
		}
		base := e.identName(n)
		if e.ctx.isSigRef(n) && !n.CallConverted && !e.ctx.resolver.IsDeclName(n) && !followedByDot(n) && !calledCallee(n) && !followedByParen(n) {
			base += "()"
		}
		return base
	}
	return text
}

// identName 只做 pub 改名、不加 sig 读——用于声明名、写目标等"非读"位置。
func (e *Emitter) identName(n *Node) string {
	if n == nil {
		return ""
	}
	if n.Kind == NIdent {
		// 包子句的包名标识符是语言关键字位置的固定文本（package main），
		// 不属于任何作用域绑定，绝不参与 pub/nameCase 改名——否则包内某个
		// pub 声明恰好映射到 "main"（如结构体字段 main→Main）时，会把
		// `package main` 污染成 `package Main` 产出非法 Go。
		if n.Parent != nil && n.Parent.Kind == NPackage {
			return n.Name
		}
		// enum 裸引用（类型名 / 拼接常量名）优先于 pub 改名。
		if mapped, ok := e.ctx.enumConsts[n.Name]; ok {
			return mapped
		}
		if mapped, ok := e.ctx.enumTypes[n.Name]; ok {
			return mapped
		}
		// 私有字段保护：nameCase 是全局「书写名→产物名」单值映射，当同一书写名
		// 既用作私有 struct 字段（如 `sig scrollTop`）又用作 pub 方法（如
		// `pub func scrollTop()`）时，pub 声明会把 nameCase[scrollTop] 提升为
		// ScrollTop，进而污染私有字段的声明/读/写，产出「字段与方法同名」的非法
		// Go。此处按标识符自身的绑定声明判名：绑定到非 pub 的字段/声明时保持
		// 书写名，不受被 pub 同名声明污染的全局映射影响。
		if e.boundPrivateName(n) {
			return n.Name
		}
		if mapped, ok := e.ctx.nameCase[n.Name]; ok {
			return mapped
		}
	}
	return n.Name
}

// boundPrivateName 判断标识符是否绑定到一个「非 pub 的本地声明」，其书写名
// 不应被全局 nameCase（可能被同名 pub 声明污染）改写。
// 仅对「存在同名 pub 提升冲突」的名字生效，避免改变正常 pub 降级/提升行为。
func (e *Emitter) boundPrivateName(n *Node) bool {
	b := n.Bind
	if b == nil {
		return false
	}
	// 函数作用域标识符（参数/命名结果）永远保持书写名。它们的
	// Binding.Decl 指向所在函数声明：pub 函数会让下面的 IsPub 检查误判，
	// 把与包级 pub 同名（如 pub 方法 text 与参数 text）的参数错误大写，
	// 且函数体内引用与声明处不一致会直接产出非法 Go。
	// 注意接收者（BRecv）不在此列：接收者名绑定的是类型符号，私有类型
	// 大写无 pub 时必须随类型一起降级为 p_ 名（如 NoopFileDialog →
	// p_NoopFileDialog），保持书写名会产出未定义的裸类型名。
	switch b.Kind {
	case BParam, BResult:
		return true
	}
	if b.Decl == nil || b.Decl.IsPub {
		return false
	}
	// 只有该书写名确实被全局映射【提升为大写导出名】时才保护私有绑定。
	// 关键：不能保护「大写无 pub 被降级为 p_ 名」的情形——那是正常的私有化，
	// 声明处必须输出 p_ 名（如 Name → p_Name），保护会错误地让它保持 Name。
	mapped, ok := e.ctx.nameCase[n.Name]
	if !ok || mapped == n.Name || !isUpperStartName(mapped) {
		return false
	}
	// 字段 / 局部变量 / 参数 / sig 等私有绑定保持书写名；import 别名豁免。
	// BFunc 也纳入：私有方法/函数（如 EditorState.pushUndo）与兄弟文件 pub
	// 同名方法（InputState.pushUndo）经 snap.NameCase 合并后共享映射，私有
	// 侧必须保持小写书写名（Go 允许不同类型/包级同名大小写共存）；大写源
	// 名的 p_ 降级已由上方 isUpperStartName 门禁排除，不受影响。
	switch b.Kind {
	case BField, BVar, BSig, BParam, BRecv, BResult, BConst, BFunc:
		return true
	}
	return false
}

// calledCallee 报告 n 是否作为某 NCall 的 callee（源码显式写了 n(...)）。
// sig 读调用化只补一次：callee 已带实参括号时不再补 ()，否则产出 n()()。
// 与 JSX 路径的 jsxCalledCallee（emit_jsx.go）同一口径。
func calledCallee(n *Node) bool {
	if n == nil || n.Parent == nil {
		return false
	}
	if cv, ok := n.Parent.View.(*CallView); ok && cv.Callee == n {
		return true
	}
	return false
}

// hasTopEq 判断声明节点是否有顶层 '=' 赋值符。
func hasTopEq(n *Node) bool {
	for _, c := range n.Children {
		if c.Kind == NPunct && c.Text() == "=" {
			return true
		}
	}
	return false
}

// ---------- let 声明：let n = e → n := e；let n T = e → var n T = e ----------

// emitLetDecl 逐 Children 改写 let 声明，名字/类型/表达式走 emitNode（横切生效）。
func (e *Emitter) emitLetDecl(n *Node, b *strings.Builder) {
	v, ok := n.View.(*VarView)
	if !ok || len(v.Names) == 0 {
		for _, c := range n.Children {
			e.emitNode(c, b)
		}
		return
	}
	eqIdx := -1
	for i, c := range n.Children {
		if c.Kind == NPunct && c.Text() == "=" {
			eqIdx = i
			break
		}
	}
	if eqIdx < 0 {
		for _, c := range n.Children {
			e.emitNode(c, b)
		}
		return
	}
	for i, c := range n.Children {
		if c.Kind == NKeyword && c.Text() == "let" {
			if v.Type == nil {
				continue
			}
			b.WriteString("var")
			continue
		}
		if i == eqIdx {
			if v.Type == nil {
				b.WriteString(":=")
			} else {
				b.WriteString("=")
			}
			continue
		}
		e.emitNode(c, b)
	}
}

// ---------- sig 声明：sig n = e → var n = Signal.New(e) 等三分支 ----------

// emitTypeText 输出已推断的类型文本。union（A|B）按类型擦除降级为 any；
// 其余类型文本原样输出（推断阶段写入的是规范类型名，如 int/any/[]int）。
func (e *Emitter) emitTypeText(t string) string {
	if strings.Contains(t, "|") {
		return "any"
	}
	// 类型文本走字符串路径（如 lambda 参数/结果类型），不经过 NSelector 的
	// external 大小写还原。GX 源用小写书写外部包导出类型（Signal.owner →
	// Signal.Owner），这里按 import 包别名把 `.` 右侧小写标识符还原为大写。
	toks := syntaxapi.New(t).AllTokens()
	var b strings.Builder
	prevDot := false
	lastIdent := ""
	for _, tk := range toks {
		txt := tk.Text
		if tk.Kind == syntaxapi.Ident && prevDot && isLowerStartFront(txt) && e.ctx.importPkgs[lastIdent] {
			txt = upperFirst(txt)
		}
		b.WriteString(txt)
		if tk.Kind != syntaxapi.Space && tk.Kind != syntaxapi.Newline && tk.Kind != syntaxapi.Comment {
			if txt == "." {
				prevDot = true
			} else {
				if tk.Kind == syntaxapi.Ident {
					lastIdent = txt
				}
				prevDot = false
			}
		}
	}
	return b.String()
}

// ---------- destructure：{ a, b } := rhs → a := rhs.a; b := rhs.b ----------

// itoa 是 strconv.Itoa 的轻量替代（避免为单一用途引入 fmt/strconv 依赖）。
func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	neg := i < 0
	if neg {
		i = -i
	}
	var buf [20]byte
	k := len(buf)
	for i > 0 {
		k--
		buf[k] = byte('0' + i%10)
		i /= 10
	}
	if neg {
		k--
		buf[k] = '-'
	}
	return string(buf[k:])
}

// ---------- sig 读写：读加 ()、写改 name(v) ----------

// leafText 递归拼接子树叶子原文（不套横切），用于写目标等"原样"位置。
func leafText(n *Node) string {
	if n == nil {
		return ""
	}
	if len(n.Children) == 0 {
		return n.Tok.Text
	}
	var s strings.Builder
	for _, c := range n.Children {
		s.WriteString(leafText(c))
	}
	return s.String()
}

// GenerateGoFromTree 是基于只读树的完整生成入口：扫描语义 → 节点级生成 → 输出 Go。
// 树保持不变（Print(root) 仍等于源码原文）。
func GenerateGoFromTree(root *Node) string {
	return NewEmitter(NewEmitCtx(root)).Emit(root)
}
