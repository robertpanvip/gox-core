# gox-core 全库深度自我评审

评审日期：2026-12-14　基线：`ce32a88`（含本轮 P0–P2 全部整改 + lsp 竞态修复）
范围：全库 121,902 行 Go / 329 测试文件 / 40+ 包

## 评审方法

| 手段 | 结果 |
|---|---|
| `go build ./...` / `go test ./...` | 全绿 |
| `go vet ./...` | 零告警 |
| `staticcheck 2025.1.1` | 工具因 Go 1.27 标准库 export data 版本过新，多数包无法分析；仅在可分析包发现 1 项（见 L-1） |
| `go test -race ./...` | **发现 runtime/router 23 处真实 data race**（见 P1-1） |
| 定向 `-race` 探针 | 证实 compiler 计数钩子并发竞争（见 P1-2） |
| 人工逐提交审查 | 本轮 10 个提交全部 diff + 高风险子系统（compiler / gxcore / signal / app / scene / module / lsp） |

> 说明：本评审刻意"挑自己的刺"，不对前序评审结论做复述。前序已修复项仅在发现残留时才列出。

---

## P1（真实缺陷，建议尽快修）

### P1-1　router 转场动画的后台 goroutine 与 UI 线程并发写 Signal / map

- **位置**：`runtime/router/transition.go:240-263`（`play` 的 `advance`）→ `transition.go:206` `setOpacity` → `signal/signal.go:248/257`、`router.go:133` `propagateSubtreeOpacity`
- **证据**：`go test -race ./runtime/router/` 复现 23 处 data race，`TestScopeSubtreeBroadcast` 触发。读侧：`signal.NewWithEquals.func2` 读 `value`（signal.go:248）；写侧：同函数写 `value`（signal.go:257）+ `propagateSubtreeOpacity` 写 `map[string]*scene.Instance`（router.go:133）。
- **根因**：`play()` 在无 FrameScheduler 时用 `time.AfterFunc(delay, advance)`（transition.go:262），`advance` 在**后台 goroutine** 里写响应式 Signal 和 router 子树 map；宿主 UI 线程同时经 `Step()` 写同一状态。`d.mu` 只保护 `gen` 读，未保护 Signal/map 写入。这直接违反 signal 包"后台 goroutine 不得直接写 Signal，须经 app.Dispatch"的线程契约（signal.go 头注释）。
- **影响**：默认发布构建下 race detector 可见；真实并发下可能 `fatal error: concurrent map writes` 崩溃或读到撕裂的 opacity 值。Web 端未注入 FrameScheduler 时走 `time.AfterFunc` 路径。
- **修复方向**：把 `advance()` 的最终态写入投递到 UI 线程（复用 `app.Dispatch` 或注入的帧调度器），而非 `time.AfterFunc` 裸调；或对 `setOpacity` 的 Signal 写入 + map 广播加统一互斥。注意 signal 是单线程模型，加普通 mutex 需评估 effect 重入。
- **归属**：**非本轮整改引入**，是 pre-existing 生产缺陷；本轮全库 race 扫描首次暴露。

### P1-2　compiler 测试计数钩子写在生产热路径且无同步

- **位置**：`pkg/compiler/frontend_context.go:39` `parseCountForTest++`、`pkg/compiler/scope.go:169` `resolveCountForTest++`
- **证据**：临时并发探针（`Parse` 8 goroutine × 50 次）+ `go test -race` 报 `WARNING: DATA RACE`，读写两侧均落在计数钩子。
- **根因**：本轮 P0-A 为"一次编译一次 Resolve"回归断言引入的计数变量，直接写在 `parseOnly` / `resolveTree` 的生产路径上且无锁/非原子；但 LSP 诊断 worker（`internal/lsp/server.go:468` → `compileAndCheckCtx`）与主循环请求处理可并发编译，这条路径生产可达。
- **影响**：不影响编译语义，但污染 `-race` 检测、可能让 CI 竞态检查长期红灯，掩盖真实竞态（如 P1-1）。
- **修复方向**：改用 `atomic.Int64`（Go 1.27 可用）并让读侧也走原子读；或用 build tag 把钩子限制为测试专用。改动极小。
- **归属**：**本轮整改引入**，自我评审主动认领。

---

## P2（健壮性 / 设计脆弱性）

### P2-1　`QualifyImportedSnapshot` 对 `AllFields` 的 key 限定依赖隐式不变量

- **位置**：`pkg/compiler/qualify_import.go:73-82` 构建了 `Structs`/`SigFields`/`Defaults` 的 `typeQ` 映射，遗漏 `AllFields`；L94-96 用 `typeQ[typeName]` 给 `AllFields` 重定 key。
- **现状**：`scan_contracts.go:49-54` 对每个 struct 同时初始化 `AllFields` 与 `SigFields`，故当前 `SigFields` 的 key 集合覆盖 `AllFields`，不会产生空 key。
- **风险**：这是隐式依赖。若将来某类型只出现在 AllFields（如 scan 逻辑调整、外部注入快照），`typeQ[typeName]` 返回空串，契约表出现 `""` key，跨包组件 props 查询静默失效。
- **修复方向**：在 L73 后用 `for typeName := range snap.AllFields` 补一行映射到 `typeQ`（防御式，零成本）。

### P2-2　scene 全局可变诊断计数 `debugResolveCount` 非原子

- **位置**：`runtime/scene/for.go:285/288/302`、`runtime/scene/for_typed.go:61`
- **现状**：`int64` 全局 `++` 与读取无同步；生产路径（For.Resolve）在多实例并发更新下会 race。
- **影响**：仅 E2E 诊断计数，不影响功能；但同样污染 `-race`。
- **修复方向**：改 `atomic.Int64`。

### P2-3　`runtime/scene/reactive.go` 的 `activeAdapter` 全局注入无锁

- **位置**：`runtime/scene/reactive.go:79-101`
- **现状**：`SetReactiveAdapter` 运行时替换全局适配器，`Reactive()` 无锁读取。设计假设"启动时注入一次"，但 API 允许运行中替换。
- **影响**：若宿主在运行时切换适配器且有并发 scene 更新，会 race / 读到半替换的函数字段。
- **修复方向**：文档明确"仅初始化期调用"，或改 `atomic.Pointer[ReactiveAdapter]`。

---

## L（低危 / 代码卫生）

- **L-1**：`runtime/pvector/pvector.go:36` `func (*node[T]).leaf()` 未被任何代码调用（staticcheck U1000）。可删。
- **L-2**：本轮 P0-A 的 `FrontendContext.Source` 字段在 `Resolve(root)` 手工解析路径下为空（代码注释已声明），消费者若读取会得到空源——当前无消费者读取，属潜在陷阱。
- **L-3**：前序 QA 报告标注"○ 保持现状"的 sourcemap 列偏移（M-8）、模板插值 token 位置（L-2）、未闭合注释诊断（L-4）经审查仍在（代码未变），均只影响诊断定位精度，不影响生成代码正确性，维持原判断。
- **L-4**：`internal/lsp/server.go:1070` `data, _ := json.Marshal(v)` 忽略错误（历史 QA 的 L-10 残留）；已知类型下不会失败，低危。

---

## 明确**未**发现问题的重点区域

以下区域本轮重点审查后确认自洽，未发现新缺陷：

- **P0-A FrontendContext 共享机制**：`Resolve` 幂等缓存、`CtxOf` 反查、`resolverFor` 复用指针的语义自洽；缓存与全量重解析的绑定事实对位测试通过；无"解析后改树再 Resolve"的调用点。
- **P0-B 跨包契约限定名**：`QualifyImportedSnapshot` 对全部 5 张契约表的 key/value 都做了 alias 限定，跨包同名组件/struct 不串；`emit_jsx_comp.go` 三级查找顺序（限定名→导出短名→书写短名）覆盖兄弟文件/本地组件场景。
- **P1-C 控制流归属**：AST 祖先链 + 函数字面量切断 + 退化回退的算法边界自洽；`break/continue` 不会被误归到外层循环。
- **signal 单线程模型**：`observers` 单栈、`computing` 重入检测、版本号防脏写回均正确；`gxthreadcheck` 守卫只在结构变更点抓栈，默认构建零开销。
- **LSP Content-Length**（历史 H-10）：`server.go:827-835` 已校验 Atoi 错误与负值，修复到位。

---

## 修复记录（2026-12-14）

按评审建议全部修复，并附回归测试。修复过程中全库 `go test -race ./...` 又暴露一处独立竞态（P1-3），一并修复。

| 项 | 修复 | 回归验证 |
|---|---|---|
| P1-1 | `transition.go` 的 `time.AfterFunc` 终点写回改经注入式 UI 投递器（默认 `signal.Safe`）投递回 UI 线程；新增 `Router.SetUIPoster` 便于宿主用专属 Runtime / 测试隔离 | 新增 `TestTransitionFallbackPostsToUI`；`go test -race ./runtime/router/` 由 23 处 race 转全绿（3 轮） |
| P1-2 | `parseCountForTest` / `resolveCountForTest` 改 `atomic.Int64`，读侧原子读 | 并发探针 `-race` 由 DATA RACE 转全绿 |
| P1-3 | **修复中新增发现**：`app.Close` 拆树与 `downloadDispatch` 的 headless 同步 fire 并发读写 `a.inst`（全库 race 稳定复现 3/3） | 新增 `instLifeMu` RWMutex 串行化"用树/拆树"；`TestAppDownloadDeclarativeStart` 3 轮 `-race` 全绿 |
| P2-1 | `QualifyImportedSnapshot` 显式为 `AllFields` 补 `typeQ` 映射，消除对隐式不变量的依赖 | 全量测试 |
| P2-2 | `debugResolveCount` 改 `atomic.Int64` | 全量测试 |
| P2-3 | `activeAdapter` 改 `atomic.Pointer[ReactiveAdapter]`，替换离散原子 | `TestReplaceReactiveAdapterRunsScene` 等 |
| L-1 | 删除 pvector 未使用的 `leaf()` | 全量测试 |

**最终验证**：`go build ./...`、`go vet ./...`、`go test ./...`、`go test -race ./...` 全部通过。

---

## 结论（2026-12-14 更新：全部已修复）

> 本报告的「修复记录」一节所列 P1-1 / P1-2 / P1-3 / P2-1 / P2-2 / P2-3 / L-1 **已全部修复并验证**（提交见该节），
> `go build` / `go vet` / `go test ./...` / `go test -race ./...` / `go test -tags gxthreadcheck ./...` 全绿。
> 下方表格是**评审当时的原始建议顺序**，保留作历史记录，不代表待办。

| 优先级 | 项 | 当时建议 | 现状 |
|---|---|---|---|
| 1 | P1-1 router 动画线程契约 | 把 `advance` 的最终态写回投递到 UI 线程 | ✅ 已修（投递器注入 + 回归测试） |
| 2 | P1-2 计数钩子 | `atomic.Int64` | ✅ 已修 |
| 3 | P2-1 / P2-2 | 低风险加固 | ✅ 已修 |
| 4 | P2-3 / L 组 | 清理死代码 | ✅ 已修 |

后续三轮架构评审（2026-12-14）发现的 P1/P2 问题（JSX sig Props AST 判定、嵌入字段歧义、
ReactiveAdapter 生命周期、多 Host 检测、位置索引、Workspace 重复 Parse、压测）见仓库外交付文档
`gox-core-refactor-prompts-v2.md`，均已在 `893b1f3` 之后逐项修复。

整体评价：本轮 P0–P2 整改的实现质量经逐行复核站得住，未发现整改本身引入的功能性回归；
报告曾指出的 router 转场动画线程契约违规（P1-1）与无锁计数钩子（P1-2）均已消除。
