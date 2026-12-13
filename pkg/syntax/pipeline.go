package syntax

import (
	"fmt"
	"go/parser"
	"go/token"
	"strings"

	"github.com/robertpanvip/gox-core/pkg/sourcemap"
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// Result 是一次完整转译的产物。
type Result struct {
	File      string
	GoSource  string
	SourceMap *sourcemap.SourceMap
	// Analysis 是 desugar 之前 GX 语义层的产物（符号表 / 收窄 / 诊断）。
	// 供 CLI / LSP 消费 GX 原生诊断；仅 Compile 路径填充，CompileStage 为 nil。
	// 类型为中立接口 syntaxapi.Analyzer：token 语义层与 AST 语义层均可填充。
	Analysis syntaxapi.Analyzer
	// InvalidGo 表示本次编译报告了「产出非法 Go」的致命诊断，产物已被抑制
	// （GoSource/SourceMap 清空）。诊断仍保留在 Analysis 中供 LSP/CLI 展示。
	// 下游若把 GoSource 直接落盘/展示，必须先检查此标志，避免拿到坏产物。
	InvalidGo bool
}

// Validate 用 Go 解析器校验生成源码的语法（不检查类型/符号）。
func (r *Result) Validate() error {
	if r == nil {
		return fmt.Errorf("nil result")
	}
	_, err := parser.ParseFile(token.NewFileSet(), r.File, r.GoSource, parser.AllErrors)
	return err
}

// Compile 执行完整管线：
// lex → stripDefaults → signals(Signal 语法糖：声明消除 + 读写调用式改写)
// → analyze(GX 语义层：符号表 / 收窄 / 诊断) → question(f()? 错误传播：取错 + 提前 return)
// → union(联合类型擦除)
// → typeguard(is 类型守卫，消费 analyze 结果) → enum → pub → jsx
// → collections(集合链式) → scope(作用域符号收集) → restoreRefs(自身 pub 符号)
// → external(外部符号机械还原) → emit。
//
// 对象字面量与对象解构在 desugar 早期处理：对象字面量（transformObjectLits）
// 先展开为 struct 形态，对象解构（expandDestructures）随后把 {a,b} := p 改写为
// 逐字段声明，并借此做「解构字段 ⊆ 构造类型字段」的编译期校验。
//
// Signal transform 在 analyze 之前：消除 sig/let 声明并把 sig 变量读写改为
// 调用式（n / n=v → n() / n(v)），使语义层看到的是标准 Go；Signal 占位包名由
// ReconcileImports 统一注入 import。
// analyze 必须在 union 之前：此时联合类型 A|B 尚未被擦除，is 守卫仍是原貌，
// 语义层才能建立真实的联合类型环境并做收窄。typeguard 消费 analyze 的产物，
// 只负责生成 comma-ok 断言，不再自行判定守卫。
// scope 必须在 pub 之后（pub 名已大写，不会被误收为私有）、
// jsx/collections 之后（它们注入的 import 也要被识别为包名）。
func Compile(file, src string) (*Result, error) {
	return CompileWithModule(file, src, defaultModule)
}

// CompileWithModule 以指定 module 转译。<module>/runtime/list 作为集合运行时 import 路径。
// JSX 走 scene opcode 后端（常驻场景树 + 细粒度更新）。imports 为 nil（单文件模式），
// 所有 import 按 Go 来源处理。
func CompileWithModule(file, src, module string) (*Result, error) {
	return compileWithMode(file, src, module, nil)
}

// CompileWithProject 以指定 module 和 import 来源表转译。
// imports 的键是 import 路径（未加引号），值是该 import 的解析结果（来源 + GX 导出表）。
// 仅当某条 import 命中 imports 且来源为 ImportGX 时，selector 右侧才严格查导出表；
// 其余一律维持原 upperFirst 行为。imports 为 nil 等价于 CompileWithModule。
//
// 跨文件模块模式（pkg/module）走此入口。
func CompileWithProject(file, src, module string, imports map[string]ImportInfo) (*Result, error) {
	return compileWithMode(file, src, module, imports)
}

// CompileWithContracts 以指定 module 转译，并注入同包兄弟文件预扫描出的组件契约。
// 供逐文件 build 组件库时使用：跨文件组件调用据此命中 struct props 契约，
// 生成 Popover(PopoverProps{...}) 而非退化的 scene.Props getter-map。
// contracts 为 nil 时等价于 CompileWithModule。
func CompileWithContracts(file, src, module string, contracts *PackageContracts) (*Result, error) {
	return compileWithModeContracts(file, src, module, nil, contracts)
}

// CompileWithProjectContracts 同时携带跨文件 import 来源表与同包组件契约。
// 供项目模式（module.Build）使用：既做跨包符号还原，又让同包跨文件组件调用
// 命中 struct props 契约。
func CompileWithProjectContracts(file, src, module string, imports map[string]ImportInfo, contracts *PackageContracts) (*Result, error) {
	return compileWithModeContracts(file, src, module, imports, contracts)
}

// CompileScene 以 opcode 后端转译 JSX：静态结构编译成 scene opcode 模板，
// 动态插值变成 getter，运行时维护常驻场景树并做细粒度更新。
// 保留为 Compile 的同义入口，兼容既有调用点。
func CompileScene(file, src string) (*Result, error) {
	return CompileSceneWithModule(file, src, defaultModule)
}

// CompileSceneWithModule 同 CompileScene，可指定 module（决定 runtime import 路径）。
func CompileSceneWithModule(file, src, module string) (*Result, error) {
	return compileWithMode(file, src, module, nil)
}

// compileWithMode 是全部公开入口的共享管线：JSX 统一走 scene opcode 后端，
// imports 提供跨文件 import 来源表（nil 表示单文件、一律按 Go 来源处理）。
func compileWithMode(file, src, module string, imports map[string]ImportInfo) (*Result, error) {
	return compileWithModeContracts(file, src, module, imports, nil)
}

// compileWithModeContracts 是带「同包跨文件组件契约」的管线实现。contracts 来自
// CLI 对同目录兄弟 .gx 的预扫描（ScanPackageContracts），使逐文件 build 下跨文件
// 组件调用命中 struct props 契约；nil 时行为与 compileWithMode 完全一致。
func compileWithModeContracts(file, src, module string, imports map[string]ImportInfo, contracts *PackageContracts) (*Result, error) {
	// 可插拔前端：非 nil 时把整条编译委托给替代前端（如 pkg/frontast AST 前端）。
	// 默认 nil 走下面的既有 token 流管线，零回归。
	if activeFrontend != nil {
		return activeFrontend(file, src, module, imports, contracts)
	}
	return compileWithoutFrontend(file, src, module, imports, contracts)
}

// compileWithoutFrontend 是绕过可插拔前端的原始 token 流管线。供替代前端自身
// 复用权威语义层（Analysis）时调用，避免钩子递归。
func compileWithoutFrontend(file, src, module string, imports map[string]ImportInfo, contracts *PackageContracts) (*Result, error) {
	// 文件级原生 Go 开关：组件库等纯 Go + 手写 opcode 源码可声明 gx:nocollections，
	// 跳过会误伤原生 Go 的两类 desugar——全局切片提升（[]T → list.List[T]）与
	// 裸对象字面量补全（[]T{{...}} 里的省略类型元素被误判成 GX 对象字面量）。
	// 其余 GX 变换（JSX / pub / 小写还原等）照常。默认关闭，行为零变化。
	noCollections := hasNoCollectionsPragma(src)
	// 词法层预扫描：未闭合块注释/字符串此前被 Lexer 静默吞到 EOF、无诊断。
	// 诊断化追加（不返回 error），与 signal-cross-thread 等一样供 CLI/LSP 展示。
	untermDiags := scanUnterminated(src)
	toks := New(src).AllTokens()
	// 错误传播运算符 `f()?` 由 transformQuestion 在 Analyze 之后统一 desugar。
	// `?` 独占给错误传播：三元 ?: 不支持，变量 x? 报错——形态诊断都在该层完成。
	// struct 字段默认值：必须在 sig 字段降级 / Bind 之前收集并剥离 `= expr`
	// （此刻 `sig` 与默认值都还在原始 token 流）。默认值表随管线传递，供
	// transformObjectLits 补全缺失的可选字段。
	fieldDefs := collectAndStripFieldDefaults(toks)
	// applyDefaults 函数只为本文件定义的 struct 生成：保留 merge 前的本文件表。
	// 跨文件契约 struct 的调用点会生成 applyDefaults 调用，但定义由各自文件产出。
	localFieldDefs := fieldDefaultTable{}
	for t, fs := range fieldDefs {
		localFieldDefs[t] = fs
	}
	// 合并同包兄弟文件的字段默认值表（跨文件 struct props 可选字段补全）。
	mergeFieldDefaults(fieldDefs, contracts)
	// struct sig 字段语言特性：必须在 Bind 之前降级 `sig name TYPE`
	// → `name Signal.Signal[TYPE]`，否则 `sig` 关键字会被局部 sig 逻辑
	// 误判为 `sig name = expr`（旧行为生成非法 `var name any string`）。
	// 降级后字段成为标准 Go，所有下游 transform 天然享受既有作用域/大小写保护。
	signalDecls := collectSignalFieldDecls(toks)
	signalFields := buildSignalFieldTable(toks, signalDecls)
	// 合并同包兄弟文件的 sig 字段表：跨文件组件 props 的 sig 字段需在 JSX
	// 转换时正确生成 Signal.New / 透传 getter / kebab 字段映射。
	mergeSignalFields(&signalFields, contracts)
	toks = downgradeSignalFields(toks, signalDecls)
	// 统一绑定表 + 表达式 AST：lex 之后、任何 transform 之前构建一次，贯穿整条管线。
	// 以 Pos.Offset 为稳定身份，不受后续 desugar 增删 token 的下标漂移影响。
	bindings := Bind(toks)
	templateAST := ParseTemplateExprs(toks)
	// 默认值：声明处先物理剥离（否则 Analyze 会把 `= default` 算进类型），
	// 调用点在 Analyze 之后补全（补全表达式仍流经后续全部 transform）。
	toks, defaultDefs := stripDefaults(toks)
	// Signal 语法糖：sig/let 声明消除 + sig 变量读写改写为调用式。
	// 放在 Analyze 之前，让语义层看到标准 Go（sig/let 已消除、读写已是调用）。
	// 先收集 sig 变量名并透传给 JSX 转换：JSX 插值 {count} 在此时是整体 token，
	// 信号改写穿透不到；scene 后端重新词法化插值时需据此补上读调用 count()。
	sigs := collectSignalVars(toks)
	// 在 sig 改写前收集 sig 变量的声明类型（如 users→[]User）。
	// 改写后初值被 Signal.New(...) 包裹，字面量类型无法直接推断，故必须在此处采集。
	// 供 <For> 在 render 参数无类型注解时从 each 推断元素类型。
	sigTypes := collectSignalTypes(toks)
	// 禁止用户手写底层 Signal 运行时 API（Signal.New/Computed/Effect/...）。
	// 放在 Bind 之后、transformSignals 之前：① Bindings 已建好，可按绑定放行用户的
	// 同名变量（`Signal := Holder{New:"v"}` 的字段访问，P2-A）；② 此刻编译器尚未生成
	// 任何 Signal.New/Computed（用户手写仍是 IsGen=false，编译器产物 IsGen=true 被跳过）；
	// ③ 小写语法糖 computed/effect 尚未被 transformExternal 还原成大写，不会误判。
	if err := checkNoRawSignalAPI(toks, bindings); err != nil {
		return nil, err
	}
	// 禁止显式调用 sig 变量（count()）：GX 的 sig 读写都按普通变量书写，
	// 编译器自动降级为函数式 Signal。同样必须在 transformSignals 之前——
	// 改写后所有 sig 读都会变成 count()，那时的 () 是编译器产物（IsGen），不是用户手写。
	if err := checkNoExplicitSigCall(toks, bindings, signalFields); err != nil {
		return nil, err
	}
	// P1：传入 bindings，用 ResolveAt 做遮蔽判断（P1-1 根治）。
	// 跨线程 sig 写检测：必须在 transformSignals 之前扫描（此刻 sig 仍是标识符、
	// 赋值仍是 =）。诊断在 analysis 建好后合并，交给 CLI/LSP 展示。
	crossThreadDiags := checkCrossThreadSigWrite(toks, sigs)
	// 同名字段/方法冲突诊断：此刻方法名/字段名仍是源码书写名（pub 提升、
	// 大小写降级都还没发生）。按 receiver 类型配对，同名字段+方法一律报错，
	// 要求开发者用大小写错开，避免调用点无法区分字段调用与方法调用。
	fieldMethodDiags := checkFieldMethodNameCollision(toks, bindings)
	toks = transformSignals(toks, bindings)
	analysis := Analyze(toks) // desugar 之前的 GX 语义层（联合未擦除）
	analysis.diags = append(crossThreadDiags, analysis.diags...)
	analysis.diags = append(fieldMethodDiags, analysis.diags...)
	analysis.diags = append(untermDiags, analysis.diags...)
	// 函数返回类型推断：为省略返回类型的函数从 return 语句补全类型（Go 不允许省略）。
	// 必须在 transformQuestion 之前——后者依赖当前函数签名判断 `?` 接收者形态；
	// 也必须在任何改变 token 下标的变换之前——推断基于原始 token 流定位。
	// 同时回填 Analysis.sigs 与 Bindings.funcSigs，保证下游看到补全后的签名。
	toks = transformFuncReturnInfer(toks, analysis, bindings, sigTypes)
	// 错误传播 f()? → comma-ok 取错 + 提前 return。依赖 Analysis 定位当前函数
	// 返回签名（FuncSigAtTok 按 token 下标），必须在 Analyze 之后、任何改变 token
	// 下标的变换之前。下游变换用 Pos/名字定位，不受本层插入 token 影响。
	toks, err := transformQuestion(toks, analysis, bindings)
	if err != nil {
		return nil, err
	}
	names := map[string]string{} // 小写原名 → 大写导出名（自身 pub 符号）
	toks = expandDefaultsByTree(toks, defaultDefs)
	toks = transformLambdas(toks, analysis, bindings, sigTypes)
	// 对象字面量：期望类型校验失败时返回带 GX 坐标的错误。
	// 原生 Go 模式跳过：手写 opcode 里的 []Op{{Code:...},...} 省略类型元素会被
	// 误判成 GX 裸对象字面量，补成 struct{...}{...} 后无法赋回 []Op。
	if !noCollections {
		toks, err = transformObjectLitsWithDefaults(toks, analysis, bindings, fieldDefs)
		if err != nil {
			return nil, err
		}
		// 源码手写的具名字面量 Style{Border:9} 的 '{' 前是类型名，不满足
		// detectObjectLits 的表达式起始前缀判定，故不会走上面的默认值补全与
		// genD 包裹。这里单独补齐：按调用点显式赋值字段算 mask，包成
		// genDStyle(Style{...}, mask)。放在 adaptPtrCompositeArgs 之前，
		// 使指针期望类型 *T 能在 pass 内直接加 '&'（避免 genD 包裹后取址失配）。
		toks = wrapNamedCompositeWithDefaults(toks, analysis, bindings, localFieldDefs)
	}
	// 显式类型名的指针 props：Card(CardProps{...}) 传 *CardProps 时补 '&'（P2-3）。
	// 省略类型名的 Card({...}) 已由 transformObjectLits 的 ptrPrefix 覆盖。
	toks = adaptPtrCompositeArgs(toks, analysis, bindings)
	// 对象解构：{ name, age } := p → name := p.name; age := p.age
	// 放在对象字面量之后，右值声明类型（含 struct{...}{...} 展开形态）已可见。
	toks, err = expandDestructures(toks, bindings)
	if err != nil {
		return nil, err
	}
	// 模板插值里的显式 sig 调用（${n()}）由 rewriteSignalReadsInTemplateExpr
	// 记录，与主 token 流 checkNoExplicitSigCall、JSX 插值同源，统一在此报错。
	var tplSigCallErr error
	toks = transformTemplates(toks, bindings, templateAST, &tplSigCallErr)
	if tplSigCallErr != nil {
		return nil, tplSigCallErr
	}
	// struct sig 字段：selector 读写自动调用化 + 构造位置三档包装。
	// 放在 sig 局部变量改写与模板展开之后（右侧表达式已处理），external 之前
	// （字段名仍是小写，signalFieldTable 用原始类型名判定）。
	//
	// 顺序：rewriteSignalFieldRefs 必须先于 wrapSignalFieldLiterals——前者把 sig
	// 字段读 p.a 改写成 p.a()，后者才能在构造位置识别 recv.field() 形态并直通裸
	// getter（保鲜）。若反序，wrap 生成的直通 getter p.a 会被随后的 rewrite 改成
	// p.a()（快照，静默冻结）。两者互不依赖对方的产物结构，顺序调换对其余场景无影响。
	toks = rewriteSignalFieldRefs(toks, bindings, signalFields, &analysis.diags)
	toks = wrapSignalFieldLiterals(toks, bindings, signalFields)
	toks = runUnion(toks)
	toks = transformTypeGuard(toks, analysis)
	if err := checkStrandedIs(toks); err != nil {
		return nil, err
	}
	toks = transformEnum(toks, names)
	toks = transformPubWithBindings(toks, names, bindings)
	// 收集强类型组件契约（func Card(props CardProps)）供 JSX 转换分流。
	// 命中契约的组件生成裸对象字面量 Card({...})，随后第二次 objectlit
	// 会从签名补全 Card(CardProps{...}) 并校验字段。
	structs := collectStructTypes(toks)
	comps := collectCompContracts(toks, structs)
	// 合并同包兄弟文件的组件契约与 struct 字段表：跨文件 <Popover/> 调用
	// 据此命中 struct props 契约，并由后续 objectlit 补全为 Popover(PopoverProps{...})。
	mergeContracts(comps, structs, contracts)
	// 把跨文件组件签名注入 bindings.funcSigs，使第二次 objectlit 的
	// inferArgExpectType 能推断出 Popover({...}) 的期望类型 PopoverProps。
	// 本文件已有签名不覆盖（SetFuncFirstParam 内部保证）。
	for compName, propsType := range comps {
		bindings.SetFuncFirstParam(compName, propsType)
	}
	ctx := &jsxSceneCtx{sigs: sigs, comps: comps, sigTypes: sigTypes, bindings: bindings, signalFields: signalFields, structs: structs, diags: &analysis.diags}
	toks = transformJSXScene(toks, ctx)
	// JSX 插值里的显式 sig 调用（{count()}）在插值词法化后由 rewriteJSXInterpSignals
	// 记录到 ctx，与主 token 流的 checkNoExplicitSigCall 同源，统一在此报错。
	if ctx.explicitSigCallErr != nil {
		return nil, ctx.explicitSigCallErr
	}
	// 第二次对象字面量变换：补全 JSX 转换新产生的 Card({...}) 期望类型并校验。
	// 第一次已在 desugar 早期处理非 JSX 字面量；这里处理 JSX 阶段新增的。
	// 原生 Go 模式同样跳过。
	if !noCollections {
		toks, err = transformObjectLitsWithContracts(toks, analysis, bindings, fieldDefs, contractStructs(contracts))
		if err != nil {
			return nil, err
		}
		toks = transformCollections(toks, module)
	}
	// 统一 import 别名：源码若已用别名导入 list/vdom/strconv，生成代码的占位包名
	// 需替换为实际别名；否则各 transform 注入的 import 会与生成引用对不上。
	toks = ReconcileImports(toks, module)
	scope := collectScopeWithImports(toks, imports)
	toks = restoreRefs(toks, names, bindings)
	// GX 来源符号的大小写错误诊断落入 analysis.diags，随 Result.Analysis 被
	// check.CheckAll / LSP 消费；单文件模式 imports 为 nil 不产生诊断（零回归）。
	toks = transformExternal(toks, scope, names, &analysis.diags)
	toks = transformCompositeFields(toks, scope, &analysis.diags)
	// applyDefaults 函数定义：只为本文件定义的 struct 生成一次。放在所有
	// transform 之后、emit 之前，避免函数体 token 被下游变换误伤。
	toks, err = injectApplyDefaultFuncs(toks, localFieldDefs)
	if err != nil {
		return nil, err
	}
	// pubonly 大小写改写：buildCaseMap 生成书写名→最终 Go 名的映射（无 pub 大写
	// 降小写；撞名时冲突双方加 p_ 前缀保留大小写区分），emit 统一应用。
	goSrc, sm := emitWithCase(toks, file, buildCaseMap(bindings, pubSigFields(signalDecls)))
	res := &Result{File: file, GoSource: goSrc, SourceMap: sm, Analysis: analysis}
	// Bug 05：致命诊断（如 B9 多根 / return-if、B6 事件箭头赋值）在 emit 后仍
	// 留下非法 Go。但这些错误走诊断化路径（err==nil）以便 LSP 展示，若下游
	// cabi 直接把 GoSource 落盘/展示就会拿到坏产物。这里用 Go 解析器做闸门：
	// 语法非法则标记 InvalidGo，供落盘方（CLI / module / cabi）拦截写盘。
	// 不返回 error——维持「诊断化错误 err==nil」的既有契约（LSP 靠诊断工作）。
	// 闸门无条件执行（此前只在已有诊断时校验）：`signal x = 1` 这类把包名当
	// 声明关键字的写法不产生任何诊断、产物却非法，漏过会让 Compile 调用方拿
	// 到非法产物而 InvalidGo=false。
	// GoSource 保留不清空：goxlsp 的语法诊断链路靠非法产物产出 parse 诊断
	// （check.CheckAll），清空会让 LSP 用户看不到语法错误；所有落盘方
	// （CLI 单文件/项目模式、module.Build、cabi）均已按 InvalidGo 拦截。
	if err := res.Validate(); err != nil {
		res.InvalidGo = true
	}
	return res, nil
}

// CompileSource 以默认文件名转译源码。
func CompileSource(src string) (*Result, error) { return Compile("input.gx", src) }

// emit 把 token 流拼成源码，同时记录「输出 token 起点 → 输入位置」的映射。
func emit(toks []Token, file string) (string, *sourcemap.SourceMap) {
	return emitWithCase(toks, file, nil)
}

// emitWithCase 在 emit 的同时应用 pubonly 大小写映射：把本文件「无 pub 大写
// 声明」的标识符在输出文本里降为小写。
//
// 之所以放在 emit 而非 token 流阶段：管线内的 JSX 契约、applyDefaults、
// lambda 推断、跨包引用等都以 GX 书写名（大写）为 key 建表/匹配，中途降级
// 会破坏这些逻辑。emit 是最后一步，所有 transform 已完成，此时只改输出文本，
// 不影响任何内部决策，也天然覆盖 transform 生成的 IsGen token。
//
// 安全边界：只替换 Ident token 且文本在 caseMap 里；selector 右侧（前一个
// 有效 token 是 '.'，即 pkg.Field / obj.Field 外部符号或字段）不替换。
func emitWithCase(toks []Token, file string, caseMap map[string]string) (string, *sourcemap.SourceMap) {
	var b strings.Builder
	line, col := 1, 1
	var raw []sourcemap.RawMapping
	for idx, t := range toks {
		if t.Skip || t.Text == "" {
			continue
		}
		text := t.Text
		if len(caseMap) > 0 && t.Kind == Ident && !t.NoLower {
			// 只靠 caseMap 白名单判定：它只含本文件「无 pub 大写声明」的名字。
			// 外部符号（fmt.Println / http.StatusOK）与 import 别名都不在表内，
			// 天然不降级；本文件的字段/方法 selector（p.X / b.Open）在表内，
			// 会被正确降级，与声明保持一致。
			// NoLower 标记由 pub 提升处（声明 upper / 引用 restoreRefs / enum）
			// 打下，表示该大写来自 pub 语义而非无 pub 大写声明——即使文本与某个
			// caseMap key 相同（pub foo → Foo 与无 pub Foo 共存），也不得降级。
			if low, ok := caseMap[text]; ok {
				text = low
			}
		}
		if t.Kind != Space && t.Kind != Newline && t.Pos.Valid() {
			raw = append(raw, sourcemap.RawMapping{
				OutLine: line, OutCol: col, InLine: t.Pos.Line, InCol: t.Pos.Col,
			})
		}
		// Go 编译器的列号是 UTF-8 字节列，因此这里按字节递增 col，
		// 与 lexer 的 l.col（同样按字节）保持一致；否则含中文/emoji 的
		// 行会产生 sourcemap 列偏移，导致 buildcheck 诊断回投错位。
		for i := 0; i < len(text); i++ {
			c := text[i]
			b.WriteByte(c)
			if c == '\n' {
				line++
				col = 1
			} else {
				col++
			}
		}
		_ = idx
	}
	return b.String(), sourcemap.Build(file, raw)
}

// CompileStage 只执行单个转换阶段，用于 CLI 的 jsx/pub 等子命令与调试。
// stage 取值：lex / union / typeguard / enum / jsx / pub / external / all。
func CompileStage(src, stage string) (string, error) {
	noCollections := hasNoCollectionsPragma(src)
	toks := New(src).AllTokens()
	names := map[string]string{}
	switch stage {
	case "lex":
		return dumpTokens(toks), nil
	case "union":
		toks = runUnion(toks)
	case "typeguard":
		toks = transformTypeGuard(toks, Analyze(toks))
	case "enum":
		toks = transformEnum(toks, names)
	case "jsx":
		toks = transformJSXScene(toks, &jsxSceneCtx{})
		toks = ReconcileImports(toks, defaultModule)
	case "jsxscene":
		toks = transformJSXScene(toks, &jsxSceneCtx{})
		toks = ReconcileImports(toks, defaultModule)
	case "pub":
		toks = transformPub(toks, names)
	case "collections":
		if !noCollections {
			toks = transformCollections(toks, defaultModule)
		}
	case "external":
		scope := collectScope(toks)
		toks = transformExternal(toks, scope, names, nil)
		toks = transformCompositeFields(toks, scope, nil)
	case "all":
		fieldDefs := collectAndStripFieldDefaults(toks)
		bindings := Bind(toks)
		templateAST := ParseTemplateExprs(toks)
		toks, defaultDefs := stripDefaults(toks)
		sigs := collectSignalVars(toks)
		sigTypes := collectSignalTypes(toks)
		toks = transformSignals(toks, bindings)
		analysis := Analyze(toks)
		toks, err := transformQuestion(toks, analysis, bindings)
		if err != nil {
			return "", err
		}
		toks = expandDefaultsByTree(toks, defaultDefs)
		toks = transformLambdas(toks, analysis, bindings, sigTypes)
		if !noCollections {
			toks, err = transformObjectLitsWithDefaults(toks, analysis, bindings, fieldDefs)
			if err != nil {
				return "", err
			}
		}
		toks, err = expandDestructures(toks, bindings)
		if err != nil {
			return "", err
		}
		var stageTplErr error
		toks = transformTemplates(toks, bindings, templateAST, &stageTplErr)
		if stageTplErr != nil {
			return "", stageTplErr
		}
		toks = runUnion(toks)
		toks = transformTypeGuard(toks, analysis)
		toks = transformEnum(toks, names)
		toks = transformPubWithBindings(toks, names, bindings)
		structs := collectStructTypes(toks)
		comps := collectCompContracts(toks, structs)
		ctx := &jsxSceneCtx{sigs: sigs, comps: comps, sigTypes: sigTypes, bindings: bindings}
		toks = transformJSXScene(toks, ctx)
		if !noCollections {
			toks, err = transformObjectLitsWithDefaults(toks, analysis, bindings, fieldDefs)
			if err != nil {
				return "", err
			}
			toks = transformCollections(toks, defaultModule)
		}
		toks = ReconcileImports(toks, defaultModule)
		scope := collectScope(toks)
		toks = restoreRefs(toks, names, bindings)
		toks = transformExternal(toks, scope, names, nil)
		toks = transformCompositeFields(toks, scope, nil)
		toks, err = injectApplyDefaultFuncs(toks, fieldDefs)
		if err != nil {
			return "", err
		}
		// all 分支内 toks 被 := 重新声明（见上方 stripDefaults），必须在此作用域内
		// 直接 emit 并返回，否则外层 emit 拿到的是未改写的原始 token。
		out, _ := emitWithCase(toks, "<stage>", buildCaseMap(bindings, nil))
		return out, nil
	default:
		return "", fmt.Errorf("unknown stage %q (want lex/union/typeguard/enum/jsx/jsxscene/pub/collections/external/all)", stage)
	}
	out, _ := emit(toks, "<stage>")
	return out, nil
}

func dumpTokens(toks []Token) string {
	var b strings.Builder
	for i, t := range toks {
		if t.Kind == EOF {
			break
		}
		fmt.Fprintf(&b, "%3d  %-8s  %-24q  @%d:%d\n", i, t.Kind, t.Text, t.Pos.Line, t.Pos.Col)
	}
	return b.String()
}
