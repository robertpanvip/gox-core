# GoX 架构

## 分层

```
cmd/                 入口与参数解析（不写业务逻辑）
  gox/               build / jsx / pub / enum / collections / sourcemap /
                     map-lookup / lsp-map / lsp / test
  gox-lsp/           独立 LSP server（stdio JSON-RPC）
pkg/                 对外稳定 API（可被 CLI / 插件 / 其它工具 import）
  compiler/          转译引擎（纯转译：输入 .gx 源码 → 输出 .go + sourcemap）
  module/            跨文件 GX 模块解析（项目视图 / import 来源 / 依赖图 / 转译调度）
  sourcemap/         位置映射基础库（无业务依赖）
internal/            仅本仓库 cmd 使用
  lsp/               协议 / server / 诊断 / 符号映射 / 重命名
  buildcheck/        真实 go build 检查（可取消 + LRU）
bindings/cabi/       C-ABI 共享库（JNA）
runtime/             运行时组件（统一收纳）
  scene/ app/ signal/ list/ canvas/ icon/ imgutil/ video/   具体运行时
    signal/        响应式信号：函数式 Signal[T]、依赖图、惰性 computed、串行 effect
                      单线程响应式核心：读热路径只做一次 observers 切片判空，
                      无锁、无 goroutine id、无原子操作；跨线程更新经 app.Dispatch /
                      Signal.safe 投递到 UI Runtime（详见 language-spec §11）
```

外部前端（IDEA 插件）通过 `bindings/cabi` 或直接 import `pkg` 接入，不碰 `internal`。

## 转译管线

```
.gx 源码
  │ lex（token 流，保留原始位置与空白）
  ▼
downgradeSignalFields  struct 内 `sig name T` → `name Signal.Signal[T]`（在 Bind 之前！）
  │                     建 signalFieldTable 供后续读写解包；避免 sig 关键字被局部逻辑误判
  ▼
Bind（含 scanPubMarks：原始 token 流上扫 pub，建统一导出表 exportNames，
      回填 Binding.IsPub/PubName；enum 类型名/拼接成员/Parse 函数一并登记）
  ▼
transformSignals / Analyze / transformQuestion（`f()?` → comma-ok 取错 + 提前 return 当前函数零值+err；
                   依赖 Analysis 定当前函数签名、Bindings 判被调函数是二元元组/单 error/void；
                   紧随 Analyze、token 下标未漂移时执行）/ ...对象字面量、模板等 desugar
  ▼
buildSignalFieldValue  构造位置 sig 字段值六档（档位表单源见 signalfields.go 顶部注释）：
  透传 getter / 字面量 Signal.New / 复合构造 Signal.New / 派生 Computed / LockedGetter（跟随+加锁） / 其它
rewriteSignalFieldRefs   selector 读写解包：p.name → p.name() / p.name = v → p.name(v)
  ▼
transformEnum      enum → 具名类型 + const + String/Parse（注入 strconv import）
  ▼
transformPub       pub 声明处大写，收集「小写原名 → 导出名」到 names（运行时兜底；
                   权威来源是上面 Bind 建的 exportNames，names 仅供无 Binder 的 stage/ScanExports 使用）
  ▼
transformJSXScene  JSX → scene opcode 模板 + getter（注入 scene import）
  ▼
transformCollections  []T → list.List[T]（全局提升）+ 方法名大写 + 注入 list import
  ▼
collectScope       收集本文件小写声明符号（私有字段/变量/方法/参数）与 import 包名（含来源）
  ▼
restoreRefs        自身 pub 符号的引用还原为导出名：有 Binder 时查其 exportNames
                   （覆盖 func/var/const/type/sig/enum/struct 字段/interface 方法），
                   同名局部变量靠 ResolveAt 判非 pub 跳过；无 Binder 时用 names 兜底
  ▼
transformExternal  selector 右侧外部符号还原：Go 来源 upperFirst；GX 来源严格查导出表，
                   查表失败做大小写不敏感唯一匹配 → 追加 import-case 诊断到 Analysis
transformCompositeFields  复合字面量字段名还原：同上按来源分支，GX 查失败报 import-field-case 诊断
  ▼
emit               拼装 Go 源码，同时记录输出 token → 输入位置的 sourcemap 原始映射
  ▼
.go 源码 + sourcemap
```

`CompileWithProject(file, src, module, imports)` 接收 import 来源表（`路径 → ImportInfo`）：
`imports=nil`（默认单文件）时所有 import 按 Go 来源处理，与改造前一致；`CompileWithModule` 委托于它。`collectScopeWithImports` 用来源表给每条 import 打标签（`ImportGo` / `ImportGX`）。

**顺序约束**：
- `downgradeSignalFields` 必须在 `Bind` 之前：降级后 struct 字段是标准 Go `Signal.Signal[T]`，绑定表/作用域/objectlit 才能正确识别它；否则 `sig name T` 会被局部 sig 逻辑误判为 `sig name = expr`（旧行为生成非法 `var name any T`）。
- `wrapSignalFieldLiterals` / `rewriteSignalFieldRefs` 在 sig 局部变量改写与模板展开之后、external 之前：此时右侧表达式已处理，字段名仍是小写、可用原始类型名查 `signalFieldTable`。
- `collectScope` 必须在 `transformPub` 之后（pub 名已大写，不会被误收为私有）；
- 必须在 JSX / collections 之后（它们注入的 import 也要被识别为包名）；
- `restoreRefs` 与 `transformExternal` / `transformCompositeFields` 都在 scope 之后，共享同一份符号信息。
- **导出判定的权威在 `Bind` 阶段**：`scanPubMarks` 在原始 token 流（Pos 未漂移）一次扫全 pub 符号，
  回填 `Binding.IsPub/PubName` 并建 `exportNames` 表；`restoreRefs` 有 Binder 时只查这张表，
  不再依赖 `transformPub` 阶段收集、经过多次 transform 后位置已漂移的 `names` 表。`names` 仅作为
  无 Binder 的 `CompileStage` 单 stage / `ScanExports` 路径的兜底，两条路径产物一致。
- `enum` 三类符号（类型名 `color`→`Color`、拼接成员名 `colorRed`→`ColorRed`、Parse 函数
  `parseColor`→`ParseColor`）在 `scanPubMarks` 里专门登记——它们的引用名和声明名不同
  （成员声明写裸 `red`、引用写拼接 `colorRed`），Parse 无声明 token，靠 DeclAt/ResolveAt 在
  调用点查不到，只有扫原始 token 才算得全。

## struct sig 字段（响应式 props）

`pkg/compiler/signalfields.go` 实现 struct 字段级的响应式语言特性。核心是一张 `signalFieldTable`（`type 名 → sig 字段名集合`），三段协作：

1. **降级（Bind 之前）**：`collectSignalFieldDecls` 扫 `type X struct{...}` 找 `sig name T`，`downgradeSignalFields` 改写为 `name Signal.Signal[T]`，Signal token 标记 `IsGen` 由 `ReconcileImports` 统一注入 import。放在 Bind 之前是关键——降级后所有下游都以标准 Go 处理该字段。
2. **构造包装（六档）**：手写 `X{name: v}`（`wrapLitSeg` → `buildSignalFieldValue`）与 JSX 侧 `signalFieldPropTokens`（`<X name={v}/>`）共用 `buildSignalFieldValue` 同一套赋值语义。**档位表的单一事实来源是 `pkg/compiler/signalfields.go` 顶部注释**，此处仅摘要：
   - **档1 透传**：值本身已是 sig（sig 变量/字段/链读）→ 直通 getter 本身，保鲜；链中间含 sig 段时走 `signalChainGetter` 读写合一 lambda，中间段 receiver 变化也保鲜；
   - **档2 字面量**：数字/字符串/bool/nil 等纯常量 → `Signal.New(v)`；
   - **档3 构造**：复合字面量（如 `Leaf{v:"a"}`）→ `Signal.New(v)`，一次构造、可写、可响应（**不可**包成每次读重建的裸闭包，否则写入丢失、依赖链断裂、UI 不刷新）；
   - **档4 派生**：含 sig 读的表达式（如 `p.a + p.b`）→ `Signal.Computed(func() T { return expr })`，登记依赖、只读（带参写入显式 panic，不再静默丢弃）；
   - **档5 裸变量**：单个普通变量/字段（如 `v`、`q.title`）→ 可写跟随 getter（内部 `LockedGetterShared`，按变量声明位置生成 key 共享一把互斥锁），读跟随最新值、写落回变量；**经由该 getter 的读建立依赖、写通知订阅者**（第十轮 P1-2：早期裸闭包 `v=arg[0]` 无锁会 data race；第十一轮 N-3：早期每 getter 各持一把锁，同实例多字段/跨实例共享同一变量仍 race，改为按变量 key 共享锁）；
   - **档6 其它**：普通表达式 → `Signal.New(v)` 快照。

   硬判据：生成出的 `func(...T) T` 若忽略参数、不登记依赖，就不是合法 sig。派生档由 `exprHasSignalRead` 判定（transformSignals 已把裸信号读改写成 `n()`，据此识别）。集成测试 `TestIntegrationSignalFieldHandwrittenDerivedLive`、`TestIntegrationChainRWGetterFreshReceiver` 与编译测试 `TestSignalFieldHandwrittenDerivedUsesComputed` 固化了「手写派生保鲜 / 链中间 sig 段变化保鲜」。档 5 语义以运行时 `LockedGetterShared` 为准（回归测试 `TestLockedGetterNoDeadlockWhenEffectReadsSameGetter` 固化）：**经由 getter 读**进入依赖图、**经由 getter 写**在值变化时通知订阅者；**绕过 getter 直接读写被捕获的普通变量**不进入依赖图、不主动刷新。三条边界：**并发**——共享锁只保护经由 getter 的访问，用户代码在别处直接读写同一变量需自行同步（编译测试 `TestR12SharedLockKeySameVariable/DistinctVariables` 固化同变量同 key、异变量异 key；`-race` 测试 `TestLockedGetterSharedSameKeyConcurrent` 固化多字段并发安全）；**响应式**——只有经由 getter 的读写进入依赖图，需完整语义也可用 sig 源或 `Signal.New`；**性能**——每次读加锁约 14ns（真 sig 约 2ns），不要用在列表渲染热路径，列表项请用 sig 源。共享锁注册表是进程级 `sync.Map`，key 为「变量名 + 声明 Offset」，跨编译单元同构变量（同名同 offset）可能共用锁，正确性无碍、仅串行化。
3. **读写解包**：`rewriteSignalFieldRefs` 用 receiver 的推断类型（`Bindings.ResolveAt(...).Type`，已增强为识别具名复合字面量 `X{...}`）查表，只对命中的 selector 补 `()` / 改写为调用式。普通字段、同名非 sig 字段、外部包符号都不动。JSX 插值侧 `rewriteJSXSignalFieldSelectors` 同样按 receiver 类型判定（不再按字段名全表猜），兑现 `language-spec.md` §11.1 的类型安全承诺。

保鲜语义的关键在构造直通：`p := X{name: src}` 必须生成 `name: src`（getter 本身），不能是 `Signal.New(src())`（快照当前值、断开后续更新）。集成测试 `TestIntegrationSignalFieldLiveProps` 固化了这一点（源 sig 更新后持有者读到新值）。

> 求值时机差异（P3，已知）：`Signal.Computed` 是惰性的（首次读才求值）。因此派生档的表达式是在首次读字段时求值，而非构造时；若表达式里没有任何 sig、只是普通变量（如 `p := X{name: prefix}` 后 `prefix` 改变），手写派生档会在首次读时冻结。纯字面量走 `Signal.New` 不受影响。这一点与 JSX 派生档一致。

## 外部符号还原：为何不需要 importer

旧方案"一律写小写"把 `NewRequest` 压成 `newrequest`，丢失了驼峰信息，只能靠 `go/importer` 读导出符号表反查——依赖 export data、要处理歧义与本地 module 兜底。

新约定按 Go 真实拼写书写：`newRequest` **保留了完整驼峰**，由 `upperFirst` 纯字符串还原；全大写缩写（`URL`、`StatusOK`）直接写大写、在整条管线里原样保留不改写（大小写转换只作用于小写开头的标识符）。两条路径都零依赖、零歧义、O(1)。唯一要排除的是"自己声明的私有符号"——由 `scope` 在 pub 阶段后收集解决。`Scope.private` 只收录会出现在 selector 右侧的声明（struct 字段、方法名、参数、局部变量），不收类型名/包名，避免误保护同名的外部字段。

**跨文件模块带来的分流**：上述规则针对的是外部 Go 包。本地 GX 模块（`pkg/module` 解析出的同项目 `.gx` 包）走第二条路径——`compiler.ScanExports` 提取被导入方的 `pub` 导出表（顶层符号 + struct pub 字段的 `Type.field` 限定名），`ImportInfo.Origin=ImportGX` 时 selector 与复合字面量字段严格查表、不猜测。

**大小写诊断**：GX 来源不受 `isLowerStart` 门槛限制（写错的 `ADD` 本就是大写开头，先过门槛会永远漏掉）。查表精确命中则还原为导出名；查表失败时对导出表做**大小写不敏感唯一匹配**（排除原名/导出名本身、多候选不猜测），命中即向 `Analysis.diags` 追加 `import-case`（符号）/ `import-field-case`（字段）诊断，位置取书写标识符的原始 GX 坐标。**产物始终原样保留**、严格不改赌——诊断只增强检查器，不改变转译行为。这些诊断进入现成的 GX 语义诊断通道，被 `check.CheckAll`、`gox check -root`、`gox build`（项目模式）与 LSP 消费，无需再靠 `go build` 的 `undefined`/`unexported`。这样既保持单文件转译的零依赖特性，又让 GX→GX 导入保真被导入方的大小写语义。详见 [cross-file-modules-design.md](cross-file-modules-design.md)。

## sourcemap

- `emit` 为每个非空白输出 token 记录 `OutLine/OutCol → InLine/InCol` 原始映射。
- `sourcemap.Build` 归并为可查询结构，提供 `GoToGx` / `GxToGo`（最近邻）与 JSON 序列化。
- 生成代码（枚举的 String/Parse、JSX 的 opcode 模板、注入的 import）的位置重定位到触发生成的源 token，故编译错误能准确回投到 `.gx` 对应行。

## 编译检查与诊断回投

`buildcheck.Checker`：
- 把 Go 源码写入临时 module（`go.mod` 声明 `go 1.27`），执行 `go build`；
- 解析 `file:line:col: msg` 为结构化诊断；
- `context` 可取消；结果按源码 hash 做 LRU 缓存；
- `AddReplace` 注入 `go.mod replace`，使生成代码能解析到本地运行时（runtime/scene、runtime/list）。

诊断的 Go 坐标经 `sourcemap.GoToGx` 转成 `.gx` 坐标后输出（CLI `-check` 与 LSP 诊断共用此路径）。多文件场景用 `CheckFiles([]SourceFile)`：每份产物以相对路径（如 `util/math.go`）写入临时 module，`SetModulePath` 设项目 module 使本地包 import 可解析，诊断的 `File` 字段保留相对路径，CLI 据此选择对应 `.gx` 的 sourcemap 回投到正确文件与行。

### sig 字段漏改诊断：规矩该立在哪

sig 字段读若漏改写（`p.name` 未变 `p.name()`），生成代码会打印 `Signal` 函数地址而非值。这类漏改的诊断有两处落点，职责不同：

- **源码侧（`pkg/compiler/signalfields.go`）**：`silentIndexedSignalField` 在索引链元素类型推不出时报 `signal-field-index-unknown`。判据必须校验「元素类型可推断且该类型确有此 sig 字段」，不能只比字段名——否则 `type Item struct{ sig title string }` 与 `type Row struct{ title string }` 并存时，`rows[0].title`（普通字段）会因撞名被误报、阻断构建（第十三轮 P1-A）。推不出就沉默，不猜。
- **产物侧（`internal/check`）**：更彻底的规矩是「类型为 `Signal.Signal[T]` 的表达式出现在非调用位置即报错」，能一次覆盖 `x[i].f` / `fn()[i].f` / comma-ok / range map / 类型断言等所有形态，且天然不误报普通字段。**当前未落地**：`internal/check.exprType` 依赖 GX 语义层类型（sig 变量的逻辑类型是 `T` 而非物理类型 `Signal[T]`），拿不到该判据所需的物理类型；实现它需引入 `go/types` 对生成代码做 type-check（`buildcheck` 已有 `go build` 机制，但要拿每个表达式类型需额外 `types.Info`）并接 sourcemap 回投。属架构级改动，列为后续方向。
- **多左值 comma-ok（第十三轮 P2-C）**：`inferMultiLHSTypes` 已补「`v, ok := m[k]` → 首值取元素类型、次值 bool」，使 `v.a` 这类 sig 字段读能沿类型链正确改写。其余形态（range map / 类型断言）暂由产物侧方案兜底（待落地）。

诊断可见性：单文件 `gox build` 与项目模式（`gox build -root`）现已统一消费 `Analysis.Diagnostics()`——同一份 `.gx` 不再出现「换个构建方式结论不同」。

## 跨文件 GX 模块（`pkg/module`）

把一组 `.gx` 组织成可互相导入的模块，保持 `compiler` 的纯转译职责：

- `LoadProject(root, modulePath, prefer)`：遍历项目根下所有 `.gx`（跳过 `.git`/`vendor`/`node_modules`），按 `(目录, package)` 分组为 `GXModule`；包 import 路径 = module 路径 + 目录相对路径；收集每包的 `Exports`（`compiler.ScanExports` 的并集）与 import 列表（`compiler.ScanImports`）。
- `Resolve(path)`：命中本地 GX 包 → `ImportGX` + 导出表；否则 `ImportGo`。`prefer=go` 可关闭本地优先。
- `Order()`：按 import 建依赖图，DFS 三色标记给拓扑序（被依赖方先），遇环输出完整路径链 `a → b → a`。
- `Build(entry)`：按拓扑序逐文件调用 `compiler.CompileWithProject`，每一文件带上其所有 import 的来源表；返回 `CompiledFile`（源路径 / 落盘 `.go` 路径 / 产物 / sourcemap）。

依赖方向：`pkg/module` → `pkg/compiler`（单向），compiler 不 import module，避免环依赖。单文件模式即"module 层缺席"的特例（`imports=nil`），零回归。完整设计见 [cross-file-modules-design.md](cross-file-modules-design.md)。

## LSP

- JSON-RPC over stdio，按 `Content-Length` 帧读写。
- `readMessage` 返回 `RequestMessage.Params`（params 对象本身），各 handler 直接反序列化到具体参数类型。
- 文档状态保存在 `Server.docs[uri]`，符号表懒构建并可标脏重建。
- 符号表收录 enum 成员的三种拼写别名（简名 / 全名 / 跨包小写名）指向同一 `Symbol`；`Symbol.EnumType` 记录常量前缀供重命名派生。
- 诊断在 didOpen/didChange 时触发，经 sourcemap 回投。

## C-ABI

`bindings/cabi` 以 `go build -buildmode=c-shared` 产出共享库，导出 `gx_translate` / `gx_build` / `gx_map_lookup` / `gx_version` / `gx_free`。返回 JSON 字符串，由调用方 `gx_free` 释放。供 IDEA 插件经 JNA 调用，详见 [CABI.md](CABI.md)。
