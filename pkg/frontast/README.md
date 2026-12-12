# frontast：GX 前端语法树（垂直切片验证）

本包是「重建完整前端 AST」方向的**最小垂直切片**，目的是验证一条新管线可行、且产物与现有编译器字节一致：

```
GX 源码 → Parse（递归下降 + Pratt 表达式）→ 语法树 → Lower（树上降级）→ Print（从树打印 Go）
```

它与 `pkg/compiler` **平行存在、不改动后者任何行为**，当前不是替换实现。

## 为什么要做这个切片

`pkg/compiler` 的现状是：扁平 token 流 + 约 30 个按序 transform + side table（`Bindings`/`Analysis`）。transform 靠 token 下标和区间补丁（`replaceRange`）改写，带来了三类已知问题（见 `CODE_QA_REPORT.md`）：sourcemap 坐标错位、作用域反复打补丁、代码膨胀（核心 3.8 万行）。

前几轮 E3/E4 已在 token 层加了 AST 区间树（sig/union/defaults 切到区间驱动），但那仍是「挂在扁平流上的 side table」，无法覆盖语句级、符号级、代码生成类 transform。本切片验证**真正建树**是否可行。

## 设计原则（对应上述痛点）

1. **所有 token 作为叶节点进树**：`Space`/`Newline`/`Comment` trivia 也保留。`Print` 按 `Children` 顺序输出叶文本，天然无损——`TestRoundTrip` 验证 `Print(Parse(src)) == src` 逐字节成立。这从根本上避免了 emit 逐 token 拼接 + sourcemap 线性叠加的错位。
2. **节点持有区间 `[From,To)` 与父子指针**：降级读节点语义、就地改节点，不靠全局扫描 + 下标回退，消除遮蔽补丁与下标漂移。
3. **降级是一次树遍历**：`lowerPub` 一次收集声明名、一次改写声明与引用。相对 compiler 的 `buildCaseMap` + emit 阶段按文本查表 + `NoLower` 防冲突补丁，树上按节点判定天然无「pub 提升名与无 pub 大写名同名」的冲突。

## 已验证（对拍字节一致）

- `TestLowerParity`：pubonly 降级。覆盖无 pub 大写函数私有化（`p_` 前缀）、pub 小写函数提升导出、跨函数调用的引用改写、var 声明、注释保留、二元优先级链、selector 调用。全部一致。
- `TestLowerSigParity`：sig 降级（代码生成型）。覆盖 sig 声明→`var`+`Signal.New`+import 注入、sig 读调用化 `n`→`n()`、简单赋值 `n = e`→`n(e)`、复合赋值 `n += e`→`n(n() + e)`、多 sig、表达式初值、跨函数引用。8 种形态全部字节一致。
- `TestLowerUnionParity`：union 降级（代码生成型）。覆盖参数/返回值/var 的 `A|B`→`any` 擦除、单参/多参守卫注入、共享类型 `a, b string|int` 分别守卫、pub+union、sig+union 混合。8 种形态全部字节一致。
- `TestLowerTypeParity` + `TestTypeRoundTrip`：`type struct` 声明。类型名与字段名的 pubonly 降级（pub type / pub 字段 / 无 pub 大写 / 小写类型）、字段联合 `A|B`→`any` 擦除；`TestTypeRoundTrip` 验证解析无损。5 种降级形态 + 4 种 round-trip 全部通过。
- `TestIfForRoundTrip` + `TestIfForNodeStructure` + `TestIfForLowerParity`：`if`/`for` 从 token 透传升级为**语义节点**。round-trip 覆盖简单 if / if-else / else-if 链 / 嵌套 if / 含注释 if / 三段式 for / 条件 for / 无限 for / range for / for 内嵌 if，全部无损；结构断言确认 if 条件为表达式节点、then/else 为 `NBlock`、`else if` 为嵌套 `NIf`、for 含 `NForHeader` + body `NBlock`；字节对拍覆盖 7 种含 if/for 的函数（含块内大写函数调用的 pubonly 引用改写）全部一致。
- `TestQuestionRoundTrip` + `TestQuestionNodeStructure` + `TestQuestionLowerParity`：错误传播 `f()?` 语句级 desugar。parser 识别 `?` 后缀（`HasQuestion`/`QMarkFrom`=`?` 原始下标）与括号返回列表 `(T, error)`（`NResultList`）；round-trip 5 例无损；结构断言确认 ? 下标与词法流一致；字节对拍 12 例覆盖赋值/语句形式、int/string 零值、多返回值、外部函数、if/for/else 内嵌、多 `?`、与 pub/union 混合，全部一致。`__gx_err_N` 的 N 直接取 `?` 原始下标，与编译器一致。
- `TestTypeGuardRoundTrip` + `TestTypeGuardNodeStructure` + `TestTypeGuardLowerParity`：`is` 类型守卫降级（语义层最重的 pass）。parser 把 `if x is T {` 条件建成 `NTypeGuard`（携带 recv / type / negated / lead / tail 语义）；round-trip 6 例无损；结构断言确认节点语义字段；字节对拍 15 例覆盖简单/括号/取反/未使用/else-shadow/尾部 `&&`/前置 `&&`/三成员/嵌套守卫/pub/与 question 混合/selector 链读与写目标/if-elseif，全部一致。`__gx_v_L_C`/`__gx_ok_L_C` 后缀取 `if` 关键字的原始行列（树上 `Tok.Pos`），比编译器的 token 下标漂移更稳；CondUsesRecv/ThenUsesRecv/else 排除法收窄全部在树上按"块内是否出现 recv 标识符"判定，未搬 Analysis 状态机。
- `TestExternalRoundTrip` + `TestExternalSelectorStructure` + `TestExternalImportPkgName` + `TestExternalLowerParity` + `TestExternalRaisesUnqualifiedField`：external 降级（selector 右侧大小写还原，对应 `compiler.transformExternal`）。round-trip 18 例无损；结构断言确认 selector 是 `NSelector` 节点（右侧带 `Name`）；import 包名提取覆盖路径末段与别名；字节对拍 18 例覆盖变量字段提升 `p.name→p.Name`/方法调用/链 `p.name.inner`/私有字段保持/pub 字段还原 `p.age→p.Age`/import 包与别名符号/链式 `make().method()` 与 `xs[0].method()`/嵌套 selector/与 union·question·typeguard·sig 混合，全部一致。规则在树上按节点判定：私有字段名来自 `NField(!IsPub)`、pub 名来自 `IsPub` 声明、包名来自 `NImport`（别名或路径末段），无需 Scope/类型推断。此 pass 补齐了此前 `p.name`（无 struct）不对拍的缺口，也为 destructure / enum 等后续 transform 解除 selector 障碍。
- `TestDestructureRoundTrip` + `TestDestructureNodeStructure` + `TestDestructureLowerParity` + `TestDestructureRaisesField`：对象解构降级（语句级 desugar，对应 `compiler.expandDestructures`）。parser 把 `{ a, b } := rhs` / `var { a } = rhs` 建成 `NDestructure`（字段名 / var 标记 / rhs 原始下标）；round-trip 9 例无损；结构断言确认字段名/var/rhs 下标；字节对拍 9 例覆盖短声明/var/复杂 rhs（`__gx_ds_N_M` 临时变量，N=rhs 下标 M=字段数）/单字段/struct 私有字段/多字段/if 内/pub 函数，全部一致。生成字段访问包成 `NSelector`，交给后续 external 提升大小写（`p.name→p.Name`），故 pass 顺序在 external 之前。
- `TestTemplateRoundTrip` + `TestTemplateSplitParts` + `TestTemplateLowerParity` + `TestTemplateExpands`：模板字符串降级（对应 `compiler.transformTemplates`）。反引号 lit（`compiler.Template`）按 `${...}` 切分：静态段 `strconv.Quote`、插值段 `fmt.Sprint(expr)`（int 特化为 `strconv.Itoa`），`+` 连接，并注入 `import "fmt"/"strconv"`（已导入则复用）。round-trip 15 例无损；分割断言含花括号/引号跳过；字节对拍 15 例覆盖基本/多插值/仅插值/int 变量/转义/复用 import/表达式 `a+b`/混合类型/多模板/嵌套/call/pub/selector/整数字面量/行注释，全部一致。int 特化用受控子集（`x := <整数字面量>` 判 x 为 int）；内插用 frontast parser 建表达式树（`p.name` 建成 `NSelector`）交 external 提升，故 pass 顺序在 external 之前。
- `TestEnumRoundTrip` + `TestEnumNodeStructure` + `TestEnumLowerParity` + `TestEnumExpands`：enum 降级（代码生成型 tree-to-tree，对应 `compiler.transformEnum`/`genEnumCode`）。parser 建成 `NEnum`（名字/底层类型/成员）；round-trip 12 例无损；结构断言确认节点语义；字节对拍 12 例覆盖 pub/私有 int、string enum、显式值、点号引用（含调用参数散叶子）、私有大写 enum（p_ 前缀 + 小写书写别名）、别名值、位标志、表达式引用、多 enum，全部一致。genEnumCode 移植为字符串生成 + Lexer 词法化为叶子替换声明；pubonly 语义（pub 大写/私有大写 p_/小写原样）与常量前缀/parse 函数名按节点 IsPub 判定；别名跳过重复 case 用显式值比较（iota/位表达式求值为长尾边界）。
- `TestSliceTypeAndCompositeLit`（parser 前置）：`[]T` 类型建成 `NSliceType`、`[]T{...}` 复合字面量建成 `NCompositeLit`（含嵌套 `[][]T`），全部无损 round-trip。这是 collections/objectlit 在树上替换切片类型的基础。
- `TestReturnInferRoundTrip` + `TestReturnInferNodeStructure` + `TestReturnInferLowerParity` + `TestReturnInferFillsType`：函数返回类型推断（对应 `compiler.transformFuncReturnInfer`）。parser 给省略返回类型的函数打 `FuncNeedsReturnInfer` 标记（显式的 `(int, error)` / 单类型不打）；lower 从 return 表达式用受控推断补全类型并插在参数 `)` 与 body `{` 之间。round-trip 16 例无损；结构断言确认标记正确；字节对拍 16 例覆盖算术/字符串/比较/字面量/float/显式不重复插入/多返回/void/多 return 一致/pub/参数类型引用/本文件调用返回类型/sig 声明类型（裸 n 与 n()），全绿。受控推断复用 lambda 规则 + 函数返回表/sig 类型表查表；多分支类型不一致、推断不出归边界。
- `TestLambdaRoundTrip` + `TestLambdaNodeStructure` + `TestLambdaLowerParity` + `TestLambdaExpands`：箭头 lambda 降级（对应 `compiler.transformLambdas`）。parser 在 Pratt 表达式层把 `=>` 建成 `NLambda`（参数 / body / block 语义，含括号内实参形态）；round-trip 17 例无损；结构断言确认参数分段（`(x, y int)`→x 无类型/y int）与 block 标记；字节对拍 17 例覆盖单参数/多参数/空参数/显式联合→any/比较→bool/len→int/void 调用/block 体/map·filter·forEach 回调（集合元素类型推断）/嵌套 lambda/pub/sig/selector body 提升/续行 body，全绿。参数类型受控推断（显式标注 > body 反推 > 集合元素类型 > any）；body 在 lower 时用 parser 重建成表达式树（selector 交 external、嵌套 lambda 迭代展开），迭代上限 32。匿名对象体 `() => { x: 1 }` 的 struct 转换归边界。
- `TestObjectLitRoundTrip` + `TestObjectLitLowerParity` + `TestObjectLitFillsOmittedType`：objectlit 降级（省略类型元素补全，对应 `compiler.transformObjectLits` 的一部分）。`[]T{ {X:1}, ... }` 的具名裸 `{...}` 元素补成 `T{...}`（仅含 ':' 的具名字段元素补，无字段值元素 `{1}` 不补，与 compiler 一致）；与 collections 提升混合（`[]T`→`list.List[T]` 后补元素类型）已对拍。round-trip 9 例 + 字节对拍 9 例（具名字面量/裸对象/嵌套切片/单元素/空/无字段值/三元素/与 collections 混合/混合元素）全绿。字段默认值/genD mask 与 lambda 体内引用改写归边界。
- `TestCollectionsRoundTrip` + `TestCollectionsLowerParity` + `TestCollectionsPromotes`：collections 降级（对应 `compiler.transformCollections`）。文件级链式方法检测（方法名大小写兼容 external 提升）触发全局 `[]T → list.List[T]`：NSliceType 与 NCompositeLit 前缀替换 + 嵌套类型下钻 + runtime/list import 注入；非机械方法映射（forEach→Each）按 chainMethods 覆盖 external 的 upperFirst；`gx:nocollections` pragma 抑制。round-trip 13 例 + 字节对拍 13 例（无链式/len/includes/join/多 receiver/字面量 receiver/map/filter/foreach/嵌套类型/pub/pragma）全绿。
- `TestCompositeFieldRoundTrip` + `TestCompositeFieldLowerParity` + `TestCompositeFieldPromotes`：复合字段提升（对应 `compiler.transformCompositeFields` 的 Go 来源档）。`pkg.Type{field: v}` 的顶层字段名首字母大写（value→Value、url→Url，全大写 URL/ID 原样）；external pass 只处理 selector 右侧，这里补复合字面量字段名。用按 From 排序的全局叶子序列做模式匹配（parser 把 selector 与 body 拆成兄弟节点，不依赖节点分组），嵌套 `pkg.Type{...}` 由循环单独识别各自提升。round-trip 18 例无损；字节对拍 18 例覆盖 json/http/scene(别名)/全大写混合/嵌套/本包类型不碰/selector 值/别名 import/值含 selector/map 共存/函数实参/嵌套值/两层嵌套/全大写/尾逗号/空字面量/import 块/import 块别名，全绿。
- `TestJSXRoundTrip` + `TestJSXStaticStructure` + `TestJSXStaticLowerParity` + `TestJSXInterpLowerParity` + `TestJSXRoundTripWithInterp` + `TestJSXAttrExprLowerParity` + `TestJSXArrowEventLowerParity`：JSX 静态/动态属性/箭头事件档降级（对应 `compiler.transformJSXScene`）。JSX 在 Lexer 层已是单 token（`Tok.Kind==JSX`，parser 建成 NPunct 叶子透传，round-trip 无损）；树上定位这些叶子，解析原生元素/属性/文本子节点/嵌套/自闭合/插值 `{expr}`，生成 `scene.Render(scene.Template{Ops:[]scene.Op{...},N:<n>,}, getter...)` opcode 字符串，`codeTokenLeaves` 词化后替换原叶子，并注入 scene import（已有 scene import 不重复注入）。属性 key 经 camelToKebab（fontSize→font-size；事件名 onClick 例外保持原样），字符串值先 Unquote 再 Quote（避免双重转义），文本经 normalizeText（多行 TrimSpace / 单行原样）；opcode 字段顺序 Code,Arg,Key,Slot 与 compiler 一致。子节点插值产出 `OpDynChild{Slot:N}`；属性表达式 `k={expr}` → `OpDynAttr`、`k?={expr}` → `OpOptAttr`、`onX={expr}` → `OpEvent`（复杂 getter `style`/`ref` 归边界）；箭头事件体经 normalizeEventHandlerExpr/arrowToFuncLit 展开成 func 字面量（无参/单参补 `scene.EventContext`/block body 保留内层花括号）；getter expr 里的 sig 读补 `()`（对齐 rewriteJSXInterpSignals，但 sig 声明降级/sig×JSX import 空白归边界）。全部产出 `func() any{ return expr }` getter，slot 跨属性与子节点按源码顺序递增、嵌套下钻，expr 解析按括号深度并跳过字符串字面量内的括号。round-trip 7 例 + 静态对拍 16 例 + 插值对拍 11 例 + 属性表达式/事件对拍 11 例（动态属性/多动态/可选/混合/属性+子插值/kebab 动态/事件标识符/函数字面量/常量/事件+动态）+ 箭头事件对拍 7 例全绿。
- `TestDefaultParamsRoundTrip` + `TestDefaultParamsLowerParity` + `TestDefaultParamsDowngrades`：函数参数默认值（对应 `compiler.collectDefaults` + `stripDefaults` + `expandDefaults`）。声明 `func f(a int = 1)` 的 `= expr` 叶子 Dropped（保留类型后空格与逗号）；调用点 `f()`/`f(5)` 按缺失的尾部参数位补默认值，补值前按需加 `,`，补缺失位必须全有默认值。查表用标识符原始名（pub 只改 TextOverride，与编译器在 pub 前查表等价）。round-trip 16 例无损；字节对拍 16 例覆盖全缺失/单缺失/无缺失/pub/mixed-sig/表达式默认值(1+2)/前导无默认值参数/多调用点/字符串表达式/默认值含调用/部分默认/pub 间调用/负数/bool/多函数/带空格表达式，全绿。
- `TestFieldDefaultsRoundTrip` + `TestFieldDefaultsLowerParity` + `TestFieldDefaultsDowngrades` + `TestFieldDefaultsGenD` + `TestExplicitSigValueParity`：struct 字段默认值收集/剥离 + 具名字面量补全 + applyDefaults bitmask（对应 `compiler.collectAndStripFieldDefaults` + `transformObjectLits` 的默认值补全 + `applyDefaults`）。声明 `a string = "A"` 的 `= expr` 叶子 Dropped（保留类型后空格与 `;`）；构造点 `Style{...}` 按 struct 声明顺序补缺失的有默认值字段，格式 `field:value,`（无前导逗号），sig 默认值包 `Signal.New(...)`。普通默认字段 ≤5 调用点内联、>5 生成 `genD<Type>(T{...}, mask)` 函数（mask 位按显式赋值的普通默认字段，追加到 EOF 前）。显式写出的 sig 字段值按三档包装（字面量/变量/调用 → `Signal.New(value)`；按 struct 类型分组判定，避免同名普通字段误包）。round-trip 19 例无损；字节对拍 19 例覆盖内联/空字面量/多缺失/sig 默认值/无默认值 sig 零值/genD/无默认值/必填缺失/多行/pub/多调用点/无尾逗号/显式空串/mask 位/genD 全缺失/sig×genD/字段注释/嵌套 struct/selector 实参，全绿；显式 sig 值 5 例（字面量/变量/调用/非 sig 同名字段/双 sig 字段）全绿。
- `TestVarStmtStructure` + `TestVarStmtLowerParity`：函数体内 `var` 声明语义化。parser 的 `parseBlock` 此前只把 `return`/`if`/`for` 交给语义语句解析，函数体内 `var x = 1` 被拆成 `exprstmt(var)` + `assign(x=1)` 散叶子，无法进语义层；现在用同行前瞻（`var`/`sig` 后紧跟标识符，排除 `sig := 1`）识别声明形态并建成 `NVar`（`sig` 标记 `IsSig`，使已有 lowerSig 能降级）。结构断言确认 NVar；字节对拍 5 例（简单/带类型/多条/if 块内/`sig :=` 非声明形态）全绿。
- `TestImportReconcileRoundTrip` + `TestImportReconcileLowerParity` + `TestImportReconcileOrder` + `TestImportReconcileAlias`：runtime import 统一归一化（对应 `compiler.ReconcileImports`）。各降级 pass 分散注入 import，管线末尾统一按 compiler 固定 deps 顺序 `list→scene→Signal→strconv→fmt` 重建、去除分散注入产生的多余空行；源码已导入某路径时复用其别名，并把降级生成的包名引用（`list.List` / `Signal.New` / `Signal.Signal[T]` 等）随之改名，不重复注入。12 例对拍全绿，覆盖 enum×sig / template×sig / jsx×sig / collections×sig / 三依赖混合 / 源码单 import / import 块 / 别名导入 / 多源码 import / 带注释 import / 单依赖 / 无源码 import。此前这些组合因「注入空白 + 顺序逆排」不对拍，现全部字节一致。
- `TestPtrArgsRoundTrip` + `TestPtrArgsLowerParity` + `TestPtrArgsAddsAmp`：指针形参的具名字面量实参补 `&`（对应 `compiler.adaptPtrCompositeArgs`）。函数形参声明 `*T`，调用点对应实参是具名字面量 `T{...}` 时补成 `&T{...}`；值形参不补、已带 `&` 不重复补。树上按函数签名表（形参段类型文本）+ 调用点实参位置查表，pub 降名后签名与调用点一致。6 例对拍全绿（基本/值形参不补/多实参/非首位实参/多调用点/pub）。
- `TestLetSigRoundTrip` + `TestLetSigLowerParity` + `TestLetDowngrades` + `TestTypedSigAnyBranch`：let 声明降级与带类型 sig 历史产物分支（对应 `compiler.transformLetDecls` / `rewriteSignalsByTree`）。parser 把 `let` 建成 `NVar{IsLet}`（顶层 + 函数体）；无类型 `let n = expr → n := expr`（丢弃 let 与空白、`=` 改 `:=`），带类型 `let n T = expr → var n T = expr`。带类型 sig `sig n int = 1` 走 compiler 的历史分支 `var n any int = 1`（名字后插 ` any`，不 Signal.New、不注入 Signal import，读仍调用化 `n()`）；无类型 sig 仍走 Signal.New 分支，import 注入仅在存在无类型 sig 时触发，故带类型 sig×JSX 组合亦对拍。12 例对拍全绿。
- `TestSignalFieldsRoundTrip` + `TestSignalFieldsNodeStructure` + `TestSignalFieldsLowerParity` + `TestSignalFieldsDowngrades`：struct 内 `sig` 字段降级（对应 `compiler.transformSigWithType`）。parser 把 `sig count int` 建成单个 `NField{IsSig:true}`（不再拆成两个字段）；lower 把声明类型改为 `Signal.Signal[int]`、Dropped `sig` 关键字及其排版空格，把读 `p.count` 调用化为 `p.count()`、写 `p.count = 1` 改写为 `p.count( 1 )`，并注入 `import Signal "github.com/robertpanvip/gox-core/runtime/signal"`。round-trip 13 例无损；结构断言确认 sig 字段解析；字节对拍 13 例覆盖仅声明/读/写/读写/多字段/混合字段/string 字段/两 struct/pub/非 sig 字段/读两次/嵌套 struct，全部一致。与第 26 行的 sig 语句降级（`sig name = expr`→`Signal.New`）是两套不同语义：这里是 struct 字段类型的降级。

sig 与 union 两个 pass 证明了**代码生成型降级也能在树上完成**：import、Signal.New 子树、switch 守卫块、panic 字符串全部通过构造/改写节点产出，无 token 下标补丁、无 side table 反查。这是从「标识符级降级」到「完整前端 AST」的关键一步。`if`/`for` 的语义化进一步证明**语句级结构**能在树上建立，且对既有降级 pass 透明——块内符号引用仍被 pubonly 正确改写。typeguard 证明**依赖类型收窄的语义层 pass 也能在树上复现**：union 成员从参数声明的节点读取、else 排除法在树上算、selector 链读在树上按叶子序列替换，均无需 Analysis 状态机。

**pass 顺序约束**：`lowerLet → lowerLambda → lowerReturnInfer → lowerDefaults → lowerTypeGuard → lowerUnion → lowerQuestion → lowerPub → lowerDestructure → lowerTemplate → lowerSignalFields → lowerFieldDefaults → lowerExternal → lowerCompositeFields → lowerPtrArgs → lowerEnum → lowerObjectLit → lowerCollections → lowerSig → lowerJSX → lowerReconcileImports`。`lowerLet` 最先（与 compiler.transformSignals 内 transformLetDecls 的 Analyze 前时机一致）；`lowerReconcileImports` 必须最后——它统一归一化所有 pass 分散注入的 import（去重/排序/复用别名），须待全部 import 注入完成。JSX 在归一化之前——它把 JSX 单 token 替换成 scene opcode 模板（含 import 注入），与 compiler 管线里 jsx 在 collections 之后一致，且生成的表达式不依赖后续 pass。lambda 必须最先展开——body 里的联合/is/引用要经后续 union/typeguard/pub/external 处理；return infer 紧随其后——question 的签名收集依赖补全后的返回类型；defaults（函数参数默认值）在 return infer 之后、typeguard 之前——调用点补齐的实参若含 GX 语法需经后续 pass 处理，与编译器 expandDefaults 的位置相近；template 与 destructure 都生成 selector（`p.name` / `fmt.Sprint`），须在 external 之前展开，使插值里的字段引用被提升；signal fields 在 external 之前——读写改写产生的 selector 调用与 setter 需经 external 提升字段名大小写，与编译器 `transformSigWithType` 在 external 之前一致；field defaults 紧随 signal fields 之后——它读 sig 字段降级后的类型文本、复用 sig 显式值包装结果，并补全缺失字段；补全产生的 selector（如 `Signal.New`）字段名在 external 之前已就绪；composite fields 在 external 之后——external 处理 selector 右侧后，复合字面量字段名单独提升（与 compiler 里 transformCompositeFields 在 transformExternal 之后一致）；ptr args 紧随 composite fields——具名字面量字段名/类型已成形，按函数签名给指针形参实参补 `&`（pub 降名后签名与调用点一致）；enum 在 external 之后（生成常量名已大写，不受 external 影响）；collections 在 external 之后改写非机械方法名（forEach→Each）并提升切片类型。typeguard 必须先于 union——它要读参数声明的联合成员算 else 排除法 Narrow，union 会擦除联合；union 先于 pubonly——守卫 panic 消息用原始函数名（如 `Show` 而非 `p_Show`）；question 先于 pubonly——被调函数形态按原始名查表、零值按原始签名；pubonly 先于 external——external 要在 pub 改写声明之后判定 selector 右侧的私有/pub 字段状态（与 compiler 里 transformExternal 在 pub 之后一致）；pubonly 再先于 sig——pub 提升影响声明名，sig 引用调用化在其后按最终名字判定。混合用例（typeguard×question×pub×external×sig 等）已对拍验证顺序正确。注意：树上顺序与 compiler 的 transform 顺序不同（compiler 里 typeguard 在 union 之后、靠 Pos 定位不受漂移影响）；frontast 用节点指针而非 token 下标，顺序可据语义依赖重排。

## 覆盖语法子集

- `package` / `import`（单行 `import "path"` / `import alias "path"` / 块 `import (...)`，块内每条独立提取包名）
- `var` / `sig` / `let` 声明（顶层 + 函数体内，后者建成 `NVar`；let 降级为短声明/var，带类型 sig 走 `var any` 分支）、`func` 声明（参数含默认值 `param type = expr`、返回类型、函数体）
- `type T struct { ... }` 声明（含 `pub type` / `pub` 字段 / 字段联合类型 / `sig` 信号字段 / 字段默认值 `field type = expr`）
- 具名字面量 `T{...}`（缺失默认值字段补全、显式 sig 字段值包装、applyDefaults `genD` 包裹）
- 语句：`return` / 赋值 / 表达式语句 / 块 / `if`（含 `else if` / `else` 链）/ `for`（三段式 / 条件 / 无限 / range）/ 错误传播 `f()?`（`x := f()?` 与语句形式 `f()?`）/ `is` 类型守卫（`if x is T` / `(x is T)` / `!(x is T)` / `&&` 复合 / selector 链）
- 返回类型：单类型 / 联合 `A|B` / 括号元组 `(T, error)` / 多返回 `(int, string, error)`
- 表达式：标识符、字面量、二元运算（含优先级）、调用、选择器（含链式 `a.b.c`、调用/索引结果 `.method`）、括号
- JSX 静态/动态档：原生元素（`<div>...` / `<br/>`）、静态字符串/bool 属性、属性表达式 `k={expr}` / `k?={expr}` / `onX={expr}`、箭头事件体 `onX={()=>...}` / `onX={(e)=>...}`、文本子节点、嵌套、插值 `{expr}`（→ scene opcode 模板 + getter 闭包）；style/ref/组件/For 归边界
- trivia：空格、换行、行/块注释

## 当前阶段边界（如实说明）

**已落地**：parser + printer（无损 round-trip）+ pubonly / sig / union / question / typeguard / external / composite fields / destructure / template / enum / collections / objectlit / lambda / return infer / signal fields / field defaults（含 applyDefaults）/ 函数参数默认值 / JSX 档（含插值/属性表达式/箭头事件）/ import 统一归一化（reconcile imports）/ let 声明降级 / 带类型 sig 分支 / 指针形参实参补 `&` 二十二个降级 pass（均字节对拍）。语法面覆盖 package/import/var/sig/func/type struct/if/for/错误传播/is 守卫/表达式。`if`（含 else-if 链）/ `for`（三段式 / 条件 / 无限 / range）已建成语义节点（`NIf`/`NFor`/`NForHeader`），对 pubonly 降级透明。错误传播 `f()?` 已建成语句级语义节点（`HasQuestion`/`QMarkFrom`/`NResultList`），12 例对拍全绿。`is` 守卫已建成 `NTypeGuard` 语义节点，15 例对拍全绿（含 selector 链读替换、else 排除法收窄），联合成员从参数声明节点读取、收窄在树上判定，未搬 Analysis 状态机。struct 字段联合只做 `any` 擦除（无入口可注入 union 守卫，与现有编译器一致）。

**已知边界（如实说明）**：
- **sig × question 混合不对拍**：编译器里 sig 降级在 question 之前执行，`sig name = expr` → `var name = Signal.New(expr)` 与 import 注入会令 token 流下标漂移，编译器据此生成漂移后的 `__gx_err_N`。frontast 树上用 `?` 的原始下标（天然不漂移），故两者混合时 err 变量名不同。这是 compiler「token 下标漂移」固有问题在产物契约上的残留；单独 question 与 question×pub/union/if/for 均对拍一致。
- **question 复杂类型零值**：编译器对指针/struct 返回位做类型推断后生成零值（如推断成匿名 struct），frontast 切片不做类型推断，仅覆盖基础类型（int/string/bool/error/nilable）零值，与编译器 questionZero 的基础分支一致。
- **typeguard 未覆盖的收窄边界**：同一 `&&` 链上多个 `is` 守卫（编译器引导拆分）、`||` 条件里的守卫（编译器不转换）、else-if 链的逐成员排除法收窄（当前只对单 else 块算 Narrow，else-if 链按"守卫改写 + 各分支独立"处理，已对拍但更深的跨分支累积收窄未逐一枚举）。这些是收窄状态机的长尾，不影响已验证形态。
- `for` 头部目前以 `NForHeader` 承载 token 无损透传（三类形态均已 round-trip 对拍），尚未把 init/cond/post 各自拆成独立表达式节点；对只依赖 body 的语句级 transform 无影响。
- **destructure 边界**：连续两条解构语句（编译器 token 下标漂移使第二条不展开，frontast 树上两条都正确展开，语义更对但字节不复现该 bug）、右值含对象字面量（objectlit 未迁移）、解构名与 pub 字段大小写不匹配（编译器字段校验报错）。核心 9 形态全绿。
- **objectlit 边界**：嵌套 struct 字段路径校验（编译器报错）。字段默认值补全与 genD mask 已由 field defaults pass 覆盖；lambda 体内类型/字段引用改写已由 lambda pass 覆盖。核心 9 形态全绿。
- **lambda 边界**：匿名对象体 `() => { x: 1 }` → `struct{ x int }{ x: 1 }` 的匿名 struct 字段类型推断（objectlit 未覆盖）；上下文函数类型标注 `var f func(int) int = x => ...` 的参数类型传递、复杂 Bindings 辅助推断。集合回调元素类型已用受控子集覆盖（`xs := []T{...}` 与 `func(xs []T)` 两类）。核心 17 形态全绿。
- **collections 边界**：多 import 注入空白**已解决**——由末尾 `lowerReconcileImports` 统一归一化（见上）；源码以别名导入 list 时生成引用随之改名也已覆盖。`map`/`filter` 的回调 lambda 融合由 lambda pass 负责（未迁移时回调原样透传，当前对拍的形态已一致）。核心 13 形态全绿。
- **enum 边界**：enum×sig 混合的 import 注入空白**已解决**——由末尾 `lowerReconcileImports` 统一归一化（见 importreconcile）。iota/位标志等复杂常量表达式的别名去重（当前按显式值比较）。核心 12 形态全绿。
- **signal fields 边界**：方法 receiver 语法 `func (p *P) Get()` 的解析与私有方法降级；多级链 deep write、复合赋值 setter（`p.count += v`，受控子集暂只处理 `=`）；sigWithType 字段名全局匹配（不做 receiver 类型精确归属，跨 struct 同名 sig 字段会一起改写）。构造点显式 sig 字段值包装已覆盖字面量/变量/调用三档（按 struct 类型分组判定）；`Signal.Computed` 派生档（值含 sig 读参与的表达式）与 sig 变量透传档（`P{name: name}` 中 name 是 sig 变量）归边界，需结合 sig 变量降级后的 getter 语义。核心 13 形态 + 显式值 5 形态全绿。
- **field defaults 边界**：裸对象字面量 `{...}`（JSX 生成路径的默认值补全，需 component 契约，未迁移；静态 JSX opcode 已迁移）；指针期望类型 `&genD...`（`genD` 包裹后再取址的复合形态，普通 `*T` 指针实参补 `&` 已由 lowerPtrArgs 覆盖）；泛型 struct 默认值、跨文件 struct 契约注入；`applyDefaults` 函数名撞名检测（编译器报错，frontast 不做诊断）；>64 普通默认字段溢出（uint64 装不下，编译器报错）。核心 19 形态全绿。
- **参数默认值边界**：方法 receiver（`func (t *T) f(a = 1)`，parser 既有边界，显式跳过收集）；实参位置的嵌套调用（`f(f())` 的内层调用被 parser 建成散叶子而非 NCall，walk 无法定位补齐）；可变参数、默认值含 union/模板等需后续 pass 的 GX 语法。核心 16 形态全绿。
- **composite fields 边界**：外部 GX 模块按导出表还原字段名（promoteGXFields，需 PackageContracts）；泛型实例化 `Type[T]{...}`。核心 18 形态全绿。`import (...)` 块已由 parser 支持（见下）。
- **JSX 边界**：getter expr 里的 sig 读已按 token 补 `()`（对齐 rewriteJSXInterpSignals，含 `p.count` sig 字段），函数体内 sig 声明现已由 parser 建成 `NVar{IsSig}` 并正确降级（`var n = Signal.New(v)`），但 sig×JSX 的 import 注入空白**已解决**——由末尾 `lowerReconcileImports` 统一归一化（见 importreconcile）；带类型 sig 语义（`sig n int = v` → `var n any int = v`）已复刻（见 letSig pass），带类型 sig×JSX 组合亦对拍；sig 写 `n = n+1` 的 setter 语义（`n(n()+1)`）保留原文。style 对象字面量（OpDynAttr + scene.Style）、ref、组件 `<Card>`（compCallTokens，需 component 契约）、`<For>`/条件折叠、JSX 内 Go 控制语句/块注释诊断、跨行排版换行吞并、return 多根诊断——依赖 component 契约/诊断 ctx，保留原文（round-trip 仍无损，但产物不对拍）。这些是 JSX 语义的长尾；静态 16 + 插值 11 + 属性/事件 11 + 箭头事件 7 形态全绿。

**明确不做的路**：fork Go parser/scanner——GX 语法（union/JSX/sig/`?`）在降级前不是合法 Go，fork 会连带绑定 3.5 万行 `go/types` 与整条工具链，年年 rebase 冲突，且破坏当前「出口边界复用 Go AST」的最大优势。

## 下一步建议

1. ~~把 `if` / `for` 从 token 透传升级为 NIf/NFor 语义节点~~ **已完成**。
2. ~~迁移语句级 transform question~~ **已完成**：树上 desugar 12 例对拍全绿。
3. ~~迁移 typeguard（`is` 守卫）~~ **已完成**：parser 建成 `NTypeGuard`，树上复现 comma-ok 断言、CondUsesRecv/ThenUsesRecv、else 排除法收窄与 selector 链读替换，15 例对拍全绿。可选细化：else-if 链跨分支累积收窄、多 `is`/`||` 长尾形态。
4. ~~迁移 external（selector 右侧大小写还原）~~ **已完成**：树上按 NField/NImport/NIdent 语义判定私有字段/pub 名/包名，18 例对拍全绿；补齐 `p.name→p.Name` 缺口，为 destructure/enum 解障。
5. ~~迁移 destructure（对象解构）~~ **已完成**：parser 建成 `NDestructure`，树上 desugar 为逐字段赋值 + `__gx_ds_N_M` 临时变量，9 例对拍全绿。
6. ~~迁移 template（模板字符串）~~ **已完成**：插值切分 + `fmt.Sprint`/`strconv.Itoa` + import 注入，15 例对拍全绿。
7. ~~迁移 enum（枚举）~~ **已完成**：parser 建成 `NEnum`，genEnumCode 移植 + 点号引用改写 + pubonly 语义，12 例对拍全绿。
8. ~~补强 parser 类型表达式~~ **已完成**：`[]T` 建成 `NSliceType`、`[]T{...}` 建成 `NCompositeLit`（含嵌套），为 collections/objectlit 铺路。
9. ~~迁移 collections（集合提升）~~ **已完成**：链式方法触发全局 `[]T→list.List[T]` + import 注入 + 非机械方法名改写，13 例对拍全绿。
10. ~~迁移 objectlit（对象字面量省略类型补全）~~ **已完成**：具名裸 `{...}` 元素补类型，9 例对拍全绿；字段默认值/genD 由 field defaults pass 覆盖。
11. ~~迁移 lambda（箭头表达式）~~ **已完成**：parser 建成 `NLambda`，树上受控类型推断 + 迭代展开为 func 字面量（含 map/filter/forEach 回调与嵌套），17 例对拍全绿。
12. ~~迁移 return infer（函数返回类型推断）~~ **已完成**：从 return 表达式受控推断补全，16 例对拍全绿（含本文件调用/sig 类型查表）。
13. ~~迁移 signal fields（struct `sig` 字段降级）~~ **已完成**：parser 建成 `NField{IsSig}`，树上降级类型/读写调用化/import 注入，13 例对拍全绿；显式构造点 sig 字段值三档包装另 5 例全绿。
14. ~~迁移 field defaults / applyDefaults（字段默认值补全 + bitmask）~~ **已完成**：声明默认值剥离 + 具名字面量补全（内联/genD）+ mask + 显式 sig 值包装，19 例对拍全绿。
15. ~~迁移函数参数默认值（expandDefaults）~~ **已完成**：声明剥离 + 调用点尾部补齐，16 例对拍全绿。
16. ~~迁移复合字段提升（composite fields）~~ **已完成**：import 包复合字面量顶层字段名 upperFirst，18 例对拍全绿。
17. ~~扩展 parser 支持 `import (...)` 块~~ **已完成**：块内每条建成独立 NImport，包名提取与 round-trip 全绿，解锁 composite fields 的 import 块场景。
18. ~~迁移 JSX 静态档（transformJSXScene）~~ **已完成**：原生元素 + 静态属性 + 文本 + 嵌套 + 自闭合 + 插值 `{expr}`（OpDynChild + getter）→ scene opcode 模板 + import 注入，静态 16 例 + 插值 11 例对拍全绿。switch 核对无需迁移（GX 用 Go 原生 switch，散叶子透传即一致）。
19. ~~迁移 import reconciliation（统一 import 归一化）~~ **已完成**：末尾 `lowerReconcileImports` 按 compiler deps 顺序重建、去重、复用源码别名并改名生成引用，12 例对拍全绿；enum×sig / template×sig / jsx×sig / collections×sig 等组合边界全部解锁。
20. ~~迁移 let 声明降级 + 带类型 sig 历史分支~~ **已完成**：`lowerLet` + 带类型 sig `var any` 分支，12 例对拍全绿；let 短声明/带类型 var、带类型 sig×JSX 组合均解锁。
21. ~~迁移指针形参实参补 `&`（adaptPtrCompositeArgs）~~ **已完成**：`lowerPtrArgs` 按函数签名给 `*T` 形参的具名字面量实参补 `&`，6 例对拍全绿。
22. 迁移剩余 transform（jsx 组件/For 档 / sig 派生 Computed 档 / 外部 GX 模块导出表 等）。jsx 剩余档（style/ref、组件契约、For/条件折叠）依赖 component 契约；裸对象字面量默认值补全、`&genD` 复合取址需随组件契约一并设计。
23. 只有当所有 transform 都能在树上表达、且对拍全绿，才可考虑替换旧管线。在此之前，两套并存，旧管线是唯一生产路径。

一句话：本切片证明了「完整前端 AST」这条路走得通、且能字节对齐；它是地基验证，不是成品。
