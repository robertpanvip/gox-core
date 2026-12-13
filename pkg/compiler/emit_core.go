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
	//   - mergeFieldDefaultsSnapshot 把跨文件 struct 字段默认值并入 structLayouts。
	// nil 时完全等价 NewEmitCtx（单文件模式零回归）。
	contractSnap *syntaxapi.ContractSnapshot

	// localCompParams 是本文件声明的组件函数 → 首参类型文本。用于 JSX 组件调用时
	// 校验跨文件契约是否与本文件签名一致（不一致则回退 scene.Props，对齐 compiler）。
	localCompParams map[string]string
}

// signalImportLine 是 sig 声明降级所需注入的 Signal 包 import（与 compiler 默认 module 一致）。
const signalImportLine = `import Signal "github.com/robertpanvip/gox-core/runtime/signal"`

// NewEmitCtx 复用 Parse 时投影好的绑定（若树未解析则补做一次，保证独立可用）。
func NewEmitCtx(root *Node) *EmitCtx {
	return NewEmitCtxWithSnapshot(root, nil)
}

// NewEmitCtxWithSnapshot 在 NewEmitCtx 基础上注入同包兄弟文件契约快照：跨文件组件
// 契约并入 comps、跨文件 struct 字段默认值并入 structLayouts。nil 快照完全等价于
// NewEmitCtx（单文件模式零回归）。这是跨文件组件调用（<Popover/>）命中 struct props
// 契约与默认值补全的入口（对齐 syntax.CompileWithContracts）。
func NewEmitCtxWithSnapshot(root *Node, snap *syntaxapi.ContractSnapshot) *EmitCtx {
	r := Resolve(root)
	c := &EmitCtx{
		resolver: r, importSeen: map[string]bool{}, listVars: map[string]bool{},
		enumTypes: map[string]string{}, enumMembers: map[string]string{}, enumConsts: map[string]string{},
		importPkgs:   collectImportPaths(root),
		contractSnap: snap,
	}
	c.nameCase = buildNameCase(root, r)
	c.collectionsActive, c.listVars = detectCollections(root)
	c.collectEnums(root)
	c.comps = collectCompContracts(root, r)
	// 跨文件组件契约：把兄弟文件的 comp/props struct/sig 字段并入（本文件优先）。
	mergeContractSnapshot(c.comps, snap)
	c.privateFields = collectExternalPrivateFields(root, c.nameCase)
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
		if fv == nil || fv.Name == nil || len(fv.ParamsList) == 0 {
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

// signalPath 是 runtime/signal 包的稳定后缀（syntax.isSignalImportPath 同口径）。
const signalPathSuffix = "/runtime/signal"

// collectSignalAlias 扫描源码 NImport，返回 runtime/signal 包的实际别名：
// 有显式别名则取别名，否则取路径末段 signal；未导入返回空串。
func collectSignalAlias(root *Node) string {
	out := ""
	if root == nil {
		return out
	}
	walk(root, func(n *Node) bool {
		if n.Kind != NImport {
			return true
		}
		alias, path := "", ""
		for _, c := range n.Children {
			switch c.Kind {
			case NIdent:
				if alias == "" && c.Name != "" {
					alias = c.Name
				}
			case NLit:
				if path == "" && strings.HasPrefix(c.Text(), "\"") {
					path = strings.Trim(c.Text(), "\"`")
				}
			}
		}
		if path != "" && strings.HasSuffix(path, signalPathSuffix) {
			if alias != "" {
				out = alias
			} else {
				out = "signal"
			}
		}
		return true
	})
	return out
}

// signalPrefix 返回生成代码里 Signal 包限定名应使用的别名：
// 源码已导入用其别名（对齐 compiler rename），否则用占位名 Signal（会注入 import）。
func (c *EmitCtx) signalPrefix() string {
	if c.signalAlias != "" {
		return c.signalAlias
	}
	return "Signal"
}

// needSignalImport 登记 Signal import：源码已导入该包时跳过（避免重复），否则注入。
func (c *EmitCtx) needSignalImport() {
	if c.signalAlias != "" {
		return
	}
	c.needImport(signalImportLine)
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
		if decl.IsPub {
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

// isSigRef 判定标识符引用是否绑定到 sig（含 sig 字段），已正确处理遮蔽。
func (c *EmitCtx) isSigRef(n *Node) bool {
	return n != nil && n.Bind != nil && n.Bind.IsSig()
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

	// skipNodes 记录被前驱节点合并发射的后继节点（sig 的 ++/-- 被合并进前驱的
	// NExprStmt 时标记），父级递归遍历到它时直接跳过，避免重复输出裸 `++`。
	skipNodes map[*Node]bool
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
	pkgIdx := strings.Index(body, "package ")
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
	// 被前驱合并发射的后继节点（sig ++/--）直接跳过。
	if e.skipNodes[n] {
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
		typText := e.coerceTypeName(n.InferredType.String())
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
		// sig 后自增/自减：`count++` 被 parser 拆成相邻两个 NExprStmt
		// （ident count + punct ++），这里合并发射 `count(count() + 1)` 并跳过后继。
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
	for _, c := range n.Children {
		// 调用参数括号跨行时，Go 要求末参后有尾逗号。compiler 保留源码换行
		// trivia，若末参（如 lambda/func 字面量）后无逗号则在 ')' 前补一个。
		if n.Kind == NCall && c.Kind == NParen {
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
	if n.Kind == NIdent {
		if text == "pub" && n.Parent != nil && n.Parent.Kind == NField {
			return "" // 字段 pub 修饰符
		}
		// 散叶 selector 右侧（箭头 block lambda body 等平铺 token 流）：
		// 先按 external 口径还原大小写，与真正的 NSelector 分支等价。
		if ext, ok := e.flatSelectorField(n); ok {
			if e.ctx.isSigRef(n) && !n.CallConverted && !e.ctx.resolver.IsDeclName(n) {
				ext += "()"
			}
			return ext
		}
		base := e.identName(n)
		if e.ctx.isSigRef(n) && !n.CallConverted && !e.ctx.resolver.IsDeclName(n) {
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
		// enum 裸引用（类型名 / 拼接常量名）优先于 pub 改名。
		if mapped, ok := e.ctx.enumConsts[n.Name]; ok {
			return mapped
		}
		if mapped, ok := e.ctx.enumTypes[n.Name]; ok {
			return mapped
		}
		if mapped, ok := e.ctx.nameCase[n.Name]; ok {
			return mapped
		}
	}
	return n.Name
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

// emitSigDecl 降级 sig 声明（对齐 syntax.signalExprEnd 三分支），右侧表达式走 emitNode
// （裸 sig 读自动加 ()、大写名自动 pub 改名）。
func (e *Emitter) emitSigDecl(n *Node, b *strings.Builder) {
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
	hasType := v.Type != nil
	skipSpaceAfterEq := false
	for i, c := range n.Children {
		if c.Kind == NKeyword && c.Text() == "sig" {
			b.WriteString("var")
			continue
		}
		if hasType && c == v.Type {
			b.WriteString("any ")
			e.emitNode(c, b)
			continue
		}
		if i == eqIdx {
			if hasType {
				b.WriteString(c.Text())
			} else {
				b.WriteString("= ")
				b.WriteString(e.ctx.signalPrefix())
				b.WriteString(".New(")
				e.ctx.needSignalImport()
				skipSpaceAfterEq = true
			}
			continue
		}
		if skipSpaceAfterEq && c.Kind == NTrivia {
			skipSpaceAfterEq = false
			if strings.TrimSpace(c.Text()) == "" {
				continue
			}
		}
		skipSpaceAfterEq = false
		e.emitNode(c, b)
	}
	if eqIdx >= 0 && !hasType {
		b.WriteString(")")
	} else if eqIdx < 0 {
		b.WriteString(" any")
	}
}

// ---------- struct sig 字段：sig f T → f Signal.Signal[T] ----------

// emitSigFieldDecl 降级 struct 内的 sig 字段声明：丢弃 sig 修饰符、把字段类型包成
// Signal.Signal[T]、登记 Signal import；pub 修饰符/名字/trivia 走 emitNode（pub 横切生效）。
// 字段的读/写调用化（t.f → t.f()、t.f=e → t.f(e)）由叶子/selector 分发按 Bind.Sig 完成，
// 与本声明改写各管各的位置、无顺序依赖。
func (e *Emitter) emitSigFieldDecl(n *Node, b *strings.Builder) {
	v, ok := n.View.(*FieldView)
	if !ok || v.Type == nil {
		for _, c := range n.Children {
			e.emitNode(c, b)
		}
		return
	}
	e.ctx.needSignalImport()
	for _, c := range n.Children {
		// 丢弃 sig 修饰符（NIdent("sig")，位于 NField 内）。
		if c.Kind == NIdent && c.Text() == "sig" {
			continue
		}
		if c == v.Type {
			b.WriteString(e.ctx.signalPrefix())
			b.WriteString(".Signal[")
			e.emitNode(c, b)
			b.WriteString("]")
			continue
		}
		e.emitNode(c, b)
	}
}

// ---------- lambda：x => expr → func(x T) R { return expr } ----------

// emitFuncInferredReturn 处理省略返回类型的函数声明：把 FuncView.InferredReturn
// 推断出的类型文本插到参数表之后、函数体之前（对齐 syntax.transformFuncReturnInfer
// 在 ')' 后插入返回类型的效果）。没有推断结果或本就有显式结果时返回 false 交给默认递归。
func (e *Emitter) emitFuncInferredReturn(n *Node, b *strings.Builder) bool {
	if n.Kind != NFunc || !n.FuncNeedsReturnInfer {
		return false
	}
	v, ok := n.View.(*FuncView)
	if !ok || v == nil || v.Results != nil || !known(v.InferredReturn) {
		return false
	}
	ret := v.InferredReturn.String()
	// 多返回值：内部 Text 是 "int,string"（Elem 承载各项），emit 成 Go 需加括号
	// 并以 ", " 分隔（对齐 syntax.joinResultParts），否则 `func pair() int,string` 非法。
	if v.InferredReturn.Kind == TUnknown && len(v.InferredReturn.Elem) > 1 && !strings.HasPrefix(ret, "(") {
		parts := make([]string, 0, len(v.InferredReturn.Elem))
		for _, t := range v.InferredReturn.Elem {
			parts = append(parts, t.String())
		}
		ret = "(" + strings.Join(parts, ", ") + ")"
	}
	ret = e.coerceTypeName(ret)
	if ret == "" {
		return false
	}
	// 定位参数表括号节点；在其后插入推断类型。
	parenIdx := -1
	for i, c := range n.Children {
		if c.Kind == NParen {
			parenIdx = i
			break
		}
	}
	if parenIdx < 0 {
		return false
	}
	for i, c := range n.Children {
		if i == parenIdx+1 {
			b.WriteString(" ")
			b.WriteString(ret)
		}
		e.emitNode(c, b)
	}
	return true
}

// emitLambda 把箭头函数降级为 Go func 字面量。参数/返回类型在建树阶段已推断回填
// （见 infer_lambda.go），这里只做机械拼装：
//
//	x => x+1          → func(x int) int {return x+1}
//	() => 42          → func() int {return 42}
//	x => { return x } → func(x any) { return x }   （花括号体：无结果、不包 return）
//
// body 表达式走 emitNode，故 sig 读/pub 改名等横切仍生效。
func (e *Emitter) emitLambda(n *Node, b *strings.Builder) {
	// JSX body（尤其 `() => <div>`）被单独 parse、坐标丢失，用 lambda 节点本身
	// 作作用域锚点，保证插值里的 sig/computed 读能被 LookupFrom 命中补 ()。
	// 保存旧锚点以支持嵌套 lambda。
	oldAnchor := e.scopeAnchor
	if oldAnchor == nil {
		e.scopeAnchor = n
	}
	defer func() { e.scopeAnchor = oldAnchor }()

	b.WriteString("func(")
	for i, lp := range n.LambdaParams {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(lp.Name)
		// 推断结果优先（LambdaParamTypes），回退源码显式类型，最终 any。
		t := ""
		if i < len(n.LambdaParamTypes) {
			t = n.LambdaParamTypes[i]
		}
		if strings.TrimSpace(t) == "" {
			t = strings.TrimSpace(lp.TypeText)
		}
		if t == "" {
			t = "any"
		}
		b.WriteString(" ")
		b.WriteString(e.emitTypeText(t))
	}
	b.WriteString(")")

	isVoid := n.LambdaResult == "void" || n.LambdaResult == ""
	if n.LambdaBlock {
		// 花括号体：优先用旁挂的结构化 NBlock 子树（建树期 parseBlock 建、已解析
		// 作用域/Bind），使 sig 复合赋值、external selector、嵌套箭头按既有横切
		// 降级。无结构化子树（手工构造的树）时回退散叶原文透传。
		b.WriteString(" ")
		if n.LambdaBodyBlock != nil {
			e.emitNode(n.LambdaBodyBlock, b)
		} else {
			arrow := -1
			for i, c := range n.Children {
				if c.Kind == NPunct && c.Text() == "=>" {
					arrow = i
					break
				}
			}
			started := arrow < 0
			for _, c := range n.Children {
				if !started {
					if c.Kind == NPunct && c.Text() == "=>" {
						started = true
					}
					continue
				}
				e.emitNode(c, b)
			}
		}
		return
	}

	if !isVoid {
		b.WriteString(" ")
		b.WriteString(e.emitTypeText(n.LambdaResult))
	}
	b.WriteString(" {")
	if !isVoid {
		b.WriteString("return ")
	}
	if n.LambdaBodyExpr != nil {
		e.emitNode(n.LambdaBodyExpr, b)
	} else {
		b.WriteString(n.LambdaBody)
	}
	b.WriteString("}")
}

// emitTypeText 输出已推断的类型文本。union（A|B）按类型擦除降级为 any；
// 其余类型文本原样输出（推断阶段写入的是规范类型名，如 int/any/[]int）。
func (e *Emitter) emitTypeText(t string) string {
	if strings.Contains(t, "|") {
		return "any"
	}
	return t
}

// ---------- destructure：{ a, b } := rhs → a := rhs.a; b := rhs.b ----------

// emitDestructure 降级对象解构（对齐 syntax.expandDestructures）：
//
//	{ A, B } := p        → A := p.A\nB := p.B\n
//	var { A, B } = p     → var A = p.A\nvar B = p.B\n
//
// anonStructPrefixFromLeaves 从解构右值的散叶 `{ name: v, ... }` 反推匿名
// struct 前缀 `struct{ name T; ... }`。右值未合成 NCompositeLit，故在此单独处理。
// 只识别「首有效叶是 '{'、形如 ident ':' value 的字段序列」；否则返回空串。
func anonStructPrefixFromLeaves(nodes []*Node) string {
	var sig []*Node
	for _, c := range nodes {
		if c.Kind != NTrivia {
			sig = append(sig, c)
		}
	}
	if len(sig) < 3 || !(sig[0].Kind == NPunct && sig[0].Text() == "{") {
		return ""
	}
	// sig[0]='{'；末节点应为 '}'。
	if !(sig[len(sig)-1].Kind == NPunct && sig[len(sig)-1].Text() == "}") {
		return ""
	}
	var parts []string
	for i := 1; i < len(sig)-1; {
		// 字段形如 ident ':' value（value 可含多叶，取到下一个顶层 ',' 为止）。
		if sig[i].Kind != NIdent || i+1 >= len(sig)-1 ||
			!(sig[i+1].Kind == NPunct && sig[i+1].Text() == ":") {
			return ""
		}
		name := sig[i].Name
		j := i + 2
		depth := 0
		valEnd := j
		for ; valEnd < len(sig)-1; valEnd++ {
			c := sig[valEnd]
			if c.Kind == NPunct {
				switch c.Text() {
				case "(", "[", "{":
					depth++
				case ")", "]", "}":
					if depth > 0 {
						depth--
					}
				case ",":
					if depth == 0 {
						goto fieldEnd
					}
				}
			}
		}
	fieldEnd:
		t := "any"
		if valEnd > j {
			// 取值的首个有效叶判基础类型（与 inferTypeFromValue 同口径）。
			v := sig[j]
			switch {
			case v.Kind == NLit:
				switch v.Tok.Kind {
				case syntaxapi.Number:
					if strings.Contains(v.Tok.Text, ".") {
						t = "float64"
					} else {
						t = "int"
					}
				case syntaxapi.String, syntaxapi.Template:
					t = "string"
				case syntaxapi.Rune:
					t = "rune"
				}
			case v.Kind == NIdent:
				if v.Text() == "true" || v.Text() == "false" {
					t = "bool"
				}
			}
		}
		parts = append(parts, name+" "+t)
		i = valEnd + 1 // 跳过 ','
	}
	if len(parts) == 0 {
		return ""
	}
	return "struct{ " + strings.Join(parts, "; ") + " }"
}

// 复杂右值（非单个标识符）先存临时 __gx_ds_<rhsFrom>_<n>，各字段从临时变量取（只求值一次）。
func (e *Emitter) emitDestructure(n *Node, b *strings.Builder) {
	if len(n.DsNames) == 0 {
		for _, c := range n.Children {
			e.emitNode(c, b)
		}
		return
	}
	// 找顶层赋值符（:= 或 =）与其后的右值节点（跳过 trivia）。
	assignIdx := -1
	for i, c := range n.Children {
		if c.Kind == NPunct && (c.Text() == ":=" || c.Text() == "=") {
			assignIdx = i
			break
		}
	}
	if assignIdx < 0 {
		for _, c := range n.Children {
			e.emitNode(c, b)
		}
		return
	}
	var rhsNodes []*Node
	for _, c := range n.Children[assignIdx+1:] {
		if c.Kind == NTrivia || (c.Kind == NPunct && c.Text() == ";") {
			continue
		}
		// 注意：`}` 不能一律跳过。解构右值若是裸对象字面量 `= { name: "x" }`，
		// 其闭合 `}` 是散叶（未合成 NCompositeLit），跳过会导致产物缺 `}` 而非法。
		// 语句块的 `}` 是 NDestructure 的兄弟、不在此 Children 里，故这里保留所有 `}`。
		rhsNodes = append(rhsNodes, c)
	}
	// 判断简单右值：单个 NIdent（无副作用，直接复用）。
	simple := len(rhsNodes) == 1 && rhsNodes[0].Kind == NIdent
	base := func() {
		for _, c := range rhsNodes {
			e.emitNode(c, b)
		}
	}
	if !simple && len(rhsNodes) > 0 {
		// 复杂右值：先存临时变量。
		tmp := "__gx_ds_" + itoa(n.DsRhsFrom) + "_" + itoa(len(n.DsNames))
		b.WriteString(tmp)
		b.WriteString(" := ")
		// 裸对象字面量右值 `= { name: "x" }` 是散叶（未合成 NCompositeLit），
		// 需按字段值反推匿名 struct 前缀，否则 `{...}` 不是合法 Go（对齐 syntax）。
		if prefix := anonStructPrefixFromLeaves(rhsNodes); prefix != "" {
			b.WriteString(prefix)
		}
		base()
		b.WriteString("\n")
		base = func() {
			b.WriteString(tmp)
		}
	}
	for _, name := range n.DsNames {
		if n.DsUseVar {
			b.WriteString("var ")
		}
		b.WriteString(name)
		if n.DsUseVar {
			b.WriteString(" = ")
		} else {
			b.WriteString(" := ")
		}
		base()
		b.WriteString(".")
		b.WriteString(name)
		b.WriteString("\n")
	}
}

// ---------- union：类型擦除 + 函数参数守卫 ----------

// unionParam 是一个需要守卫的联合参数：名字叶 + 成员类型文本（如 "int|string"）。
type unionParam struct {
	name    *Node
	members string
}

// funcUnionParams 收集函数声明参数里的联合类型参数（含共享类型回填后的视图）。
func funcUnionParams(fn *Node) []unionParam {
	if fn == nil || fn.Kind != NFunc {
		return nil
	}
	v, ok := fn.View.(*FuncView)
	if !ok {
		return nil
	}
	var out []unionParam
	for _, p := range v.ParamsList {
		if p.Name == nil || p.Type == nil || p.Type.Kind != NUnion {
			continue
		}
		out = append(out, unionParam{name: p.Name, members: TypeText(p.Type)})
	}
	return out
}

// emitUnionGuardBlock 在函数体 '{' 后插入 compiler 一致的 switch 类型守卫。
func (e *Emitter) emitUnionGuardBlock(n *Node, b *strings.Builder) {
	params := funcUnionParams(n.Parent)
	fv, ok := n.Parent.View.(*FuncView)
	if !ok || fv.Name == nil {
		for _, c := range n.Children {
			e.emitNode(c, b)
		}
		return
	}
	for i, c := range n.Children {
		e.emitNode(c, b)
		if i == 0 && c.Kind == NPunct && c.Text() == "{" {
			for _, p := range params {
				name := p.name.Text()
				caseTypes := strings.ReplaceAll(p.members, "|", ", ")
				b.WriteString("\nswitch " + name + ".(type) {\n")
				b.WriteString("    case " + caseTypes + ":\n")
				b.WriteString("    default:\n")
				b.WriteString("        panic(\"gx: " + fv.Name.Name + ": " + name +
					" expects " + p.members + ", got a non-matching type\")\n")
				b.WriteString(" }")
			}
		}
	}
}

// ---------- question 错误传播：f()? → comma-ok + 提前 return ----------

// emitQuestion 降级带 `?` 后缀的语句（NAssign 短声明 / NExprStmt 语句形式），对齐
// syntax.transformQuestion：
//
//	n := g()?  → n , __gx_err_N := g()\nif __gx_err_N != nil {\n return __gx_err_N\n}\n
//	g()?       → __gx_err_N := g()\nif __gx_err_N != nil {\n return __gx_err_N\n}\n
//
// 错误变量名后缀取 QMarkFrom（`?` 原始 token 下标），与 compiler 一致。调用表达式走
// emitNode（其内 sig 读/pub 横切生效）；`?` 叶不输出。语句后的 `;`（NEmptyStmt）由
// 默认遍历原样保留。
func (e *Emitter) emitQuestion(n *Node, b *strings.Builder) {
	// 找调用表达式与赋值运算符，跳过 '?' 叶。
	var call *Node
	var op *Node
	var lhs []*Node
	for _, c := range n.Children {
		switch {
		case c.Kind == NQuestion:
			continue
		case c.Kind == NCall && call == nil:
			call = c
		case c.Kind == NAssign || (c.Kind == NPunct && isAssignOp(c.Text())):
			op = c
		case c.Kind == NIdent && op == nil && call == nil:
			lhs = append(lhs, c)
		case c.Kind == NPunct && c.Text() == ",":
			// 多名字短声明的逗号，原样保留
		}
	}
	errName := " __gx_err_" + itoa(n.QMarkFrom)
	if n.Kind == NAssign {
		// 短声明形态：n , __gx_err_N := g()
		for i, id := range lhs {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(e.identName(id))
		}
		b.WriteString(" ," + errName)
		if op != nil {
			b.WriteString(" " + op.Text())
		} else {
			b.WriteString(" :=")
		}
		b.WriteString(" ")
	} else {
		// 语句形式：__gx_err_N := g()
		b.WriteString("__gx_err_" + itoa(n.QMarkFrom) + " := ")
	}
	if call != nil {
		e.emitNode(call, b)
	} else {
		for _, c := range n.Children {
			if c.Kind != NQuestion {
				e.emitNode(c, b)
			}
		}
	}
	b.WriteString("\nif __gx_err_" + itoa(n.QMarkFrom) + " != nil {\n")
	// 错误返回需补齐函数签名里除末尾 error 外的每个返回位的零值，
	// 否则 `func handle(...) (string, error)` 里 `return __gx_err_N` 少一个值。
	// 对齐 syntax.transformQuestion + questionZero。
	var decls, retArgs []string
	results := questionReturnTypes(n)
	for i := 0; i < len(results)-1; i++ { // 最后一位是 error，不补零值
		z := questionZeroText(results[i])
		if z == "" {
			// 复杂/未知类型：var __gx_z_N T 拿零值（对齐 syntax.questionZero 兜底）。
			zn := "__gx_z_" + itoa(n.QMarkFrom) + "_" + itoa(i)
			decls = append(decls, "    var "+zn+" "+results[i]+"\n")
			z = zn
		}
		retArgs = append(retArgs, z)
	}
	for _, d := range decls {
		b.WriteString(d)
	}
	b.WriteString("    return ")
	if len(retArgs) > 0 {
		b.WriteString(strings.Join(retArgs, ", ") + ", ")
	}
	b.WriteString("__gx_err_" + itoa(n.QMarkFrom) + "\n")
	b.WriteString("}\n")
}

// questionReturnTypes 返回 ? 所在函数的结果类型文本列表（含末尾 error）。
// 优先显式结果列表（FuncView.Results），否则用推断出的 InferredReturn。
func questionReturnTypes(n *Node) []string {
	fn := enclosingNamedFunc(n)
	if fn == nil {
		return nil
	}
	v, ok := fn.View.(*FuncView)
	if !ok || v == nil {
		return nil
	}
	var results []string
	if v.Results != nil {
		t := typeOfResultList(v.Results)
		if len(t.Elem) > 0 {
			for _, e := range t.Elem {
				results = append(results, e.String())
			}
		} else if t.Text != "" {
			results = append(results, t.Text)
		}
	}
	if len(results) == 0 && known(v.InferredReturn) {
		ir := v.InferredReturn
		if len(ir.Elem) > 0 && ir.Text != "" && strings.HasPrefix(ir.Text, "(") {
			for _, e := range ir.Elem {
				results = append(results, e.String())
			}
		} else {
			results = append(results, ir.String())
		}
	}
	return results
}

// questionZeroText 生成一个类型在 return 里用的零值文本（对齐 syntax.questionZero）。
// 基础类型用字面量；nilable 用 nil；复杂/未知返回空串（由调用方 var 兜底）。
func questionZeroText(typ string) string {
	switch typ {
	case "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64",
		"uintptr", "byte", "rune", "float32", "float64", "complex64", "complex128":
		return "0"
	case "string":
		return `""`
	case "bool":
		return "false"
	}
	t := strings.TrimSpace(typ)
	if strings.HasPrefix(t, "*") || strings.HasPrefix(t, "[]") || strings.HasPrefix(t, "map[") ||
		strings.HasPrefix(t, "chan ") || strings.HasPrefix(t, "func(") ||
		t == "any" || t == "interface{}" || t == "error" {
		return "nil"
	}
	return ""
}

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

// isSigLValue 判断赋值左值是否为 sig（单标识符或 selector 尾字段），判据走 Bind。
func isSigLValue(n *Node, ctx *EmitCtx) bool {
	if n.Kind == NIdent {
		return ctx.isSigRef(n)
	}
	if n.Kind == NSelector {
		if v, ok := n.View.(*SelectorView); ok && v.Field != nil {
			return ctx.isSigRef(v.Field)
		}
	}
	return false
}

// isSigAssignNode 判断 NAssign 是否为 sig 左值的写：简单 `=` 或复合赋值 `+=` 等
// （对齐 syntax.IsWriteOp 的复合赋值口径；++ / -- 单独由 NExprStmt 处理）。
func isSigAssignNode(n *Node, ctx *EmitCtx) bool {
	v, ok := n.View.(*AssignView)
	if !ok || v.Op == nil || len(v.LHS) != 1 || len(v.RHS) != 1 {
		return false
	}
	op := v.Op.Text()
	if op != "=" && !flatCompoundOps[op] {
		return false
	}
	return isSigLValue(v.LHS[0], ctx)
}

// emitSigAssign 输出 sig 写：
//
//	n = e     → n(e)
//	n += e    → n(n() + e)     （对齐 syntax.signal.go 复合写展开）
//	p.f += e  → p.f(p.f() + e)
func (e *Emitter) emitSigAssign(n *Node, b *strings.Builder) {
	v := n.View.(*AssignView)
	op := v.Op.Text()
	e.emitSigCallTarget(v.LHS[0], b)
	if op == "=" {
		b.WriteString("(")
		e.emitNode(v.RHS[0], b)
		b.WriteString(")")
		return
	}
	// 复合赋值：n(n() binop e)。binop = op 去掉尾部 '='。
	b.WriteString("(")
	e.emitSigCallTarget(v.LHS[0], b)
	b.WriteString("() ")
	b.WriteString(strings.TrimSuffix(op, "="))
	b.WriteString(" ")
	e.emitNode(v.RHS[0], b)
	b.WriteString(")")
}

// emitSigIncDec 处理 sig 的后缀 ++/--（对齐 syntax.signal.go 的 ExSignalIncDec）。
// parser 把 `count++` 拆成父块下相邻的两个 NExprStmt：前者仅含 sig 标识符，
// 后者仅含 ++/-- 标点。这里合并发射 `count(count() + 1)` 并标记后继跳过。
func (e *Emitter) emitSigIncDec(n *Node, b *strings.Builder) bool {
	// 当前 NExprStmt 的唯一有效子节点须是 sig 左值（标识符或 selector 尾字段）。
	var target *Node
	for _, c := range n.Children {
		if c.Kind == NTrivia {
			continue
		}
		if target != nil {
			return false // 多个有效子节点 → 不是裸 `count`
		}
		target = c
	}
	if target == nil || !isSigLValue(target, e.ctx) {
		return false
	}
	// 在父的兄弟里找紧随的 ++/-- NExprStmt（跳过 trivia / 空语句）。
	inc, incIdx := e.findFollowingIncDec(n)
	if inc == nil {
		return false
	}
	op := incDecOp(inc)
	if op == "" {
		return false
	}
	if e.skipNodes == nil {
		e.skipNodes = make(map[*Node]bool)
	}
	e.skipNodes[inc] = true
	_ = incIdx

	// 发射 target(target() ± 1)。
	e.emitSigCallTarget(target, b)
	b.WriteString("(")
	e.emitSigCallTarget(target, b)
	b.WriteString("() ")
	if op == "++" {
		b.WriteString("+")
	} else {
		b.WriteString("-")
	}
	b.WriteString(" 1)")
	return true
}

// findFollowingIncDec 在 n 的父块里，从 n 之后找第一个 ++/-- 的 NExprStmt。
// 中间允许 trivia 与空语句（parser 会在语句间插入 `;` 的 NEmptyStmt）。
func (e *Emitter) findFollowingIncDec(n *Node) (*Node, int) {
	if n.Parent == nil {
		return nil, -1
	}
	sibs := n.Parent.Children
	idx := -1
	for i, c := range sibs {
		if c == n {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil, -1
	}
	for i := idx + 1; i < len(sibs); i++ {
		c := sibs[i]
		if c.Kind == NTrivia || (c.Kind == NEmptyStmt) {
			continue
		}
		if c.Kind == NExprStmt && incDecOp(c) != "" {
			return c, i
		}
		return nil, -1 // 遇到的下一个有效语句不是 ++/--
	}
	return nil, -1
}

// incDecOp 返回 NExprStmt 携带的 ++/-- 运算符（其唯一有效子节点是标点），否则空串。
func incDecOp(n *Node) string {
	if n == nil || n.Kind != NExprStmt {
		return ""
	}
	for _, c := range n.Children {
		if c.Kind == NTrivia {
			continue
		}
		if c.Kind == NPunct && (c.Text() == "++" || c.Text() == "--") {
			return c.Text()
		}
		return ""
	}
	return ""
}

// isSigSelectorRead 判断 NSelector 的尾字段是 sig 字段（读调用化）。
func isSigSelectorRead(n *Node, ctx *EmitCtx) bool {
	v, ok := n.View.(*SelectorView)
	return ok && v.Field != nil && ctx.isSigRef(v.Field)
}

// emitSigSelector 输出 `p.f()`：base 走 emitNode、字段名走 identName（pub 改名）。
func (e *Emitter) emitSigSelector(n *Node, b *strings.Builder) {
	v := n.View.(*SelectorView)
	e.emitNode(v.Base, b)
	b.WriteString(".")
	b.WriteString(e.identName(v.Field))
	b.WriteString("()")
}

// emitSigCallTarget 输出 sig 写目标的 callee（n 或 p.f），不加读 ()。
func (e *Emitter) emitSigCallTarget(n *Node, b *strings.Builder) {
	if n.Kind == NIdent {
		b.WriteString(e.identName(n))
		return
	}
	if n.Kind == NSelector {
		if v, ok := n.View.(*SelectorView); ok {
			if len(v.Base.Children) == 0 {
				b.WriteString(e.leafEmitted(v.Base))
			} else {
				for _, c := range v.Base.Children {
					b.WriteString(leafText(c))
				}
			}
			b.WriteString(".")
			b.WriteString(e.identName(v.Field))
			return
		}
	}
	b.WriteString(leafText(n))
}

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
