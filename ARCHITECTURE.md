# gox-core 当前架构（2026-12）

> 本文描述**当前生产实现**。历史迁移记录见 `pkg/compiler/README.md`（开发史）与 `docs/` 下的设计文档；
> 旧的 token 管线描述见 `docs/architecture.md`（历史，非当前生产链路）。

gox-core 由三个相对独立的层次组成，边界应持续保持：

```
┌─────────────────────────────────────────────────────────┐
│ GX Compiler         语言 / AST / 类型 / 代码生成          │  pkg/compiler, pkg/syntaxapi
├─────────────────────────────────────────────────────────┤
│ GX Runtime          Signal / Scene / Owner / 调度 / UI   │  runtime/signal, scene, app
├─────────────────────────────────────────────────────────┤
│ Backend             布局 / 渲染 / GPU / 窗口 / 平台能力    │  runtime/app (Backend 契约) + platform/
└─────────────────────────────────────────────────────────┘
```

**核心原则**：语义事实只有一份。任何模块都不得为了便利自建第二套 Parser / Resolver / Signal / Scene 生命周期。

## 1. 编译链路（AST 为核心）

`pkg/compiler` 是唯一生产编译链路，`Compile*` 入口（`compile_api.go`）走：

```
GX 源码
  → ParseContext(src)            一次 tokenize + parse + annotate + resolve
       Root: 只读 AST（Node + View + Parent + Pos + Binding + InferredType）
       Resolver: 唯一的作用域 / 绑定 / 类型推断实例
  → AstAnalysis                  语义诊断（与 Emitter 共享 Resolver）
  → Emitter                      代码生成 + SourceMap
```

关键文件：

| 文件 | 职责 |
|---|---|
| `ast.go` / `ast_parser_*.go` | 只读 AST、递归下降 + Pratt 表达式解析、无损打印（`Print(Parse(src)) == src`）|
| `scope.go` / `infer.go` | Resolver：词法作用域、Binding、成员/嵌入解析、类型推断 |
| `analyze_view.go` / `analyze_type.go` | 强类型视图投影（FuncView/SelectorView/TypeInfo 等），一次投影不再失效 |
| `frontend_context.go` | FrontendContext：一棵 AST + 一个 Resolver，多消费者共享（解决重复 Resolve） |
| `emit_*.go` | 代码生成；JSX 组件 sig 属性走 AST Binding 三档判定（`emit_jsx_comp.go`）|
| `qualify_import.go` | 跨包契约限定名（`alias.组件名`） |

**AST 只读铁律**：解析后的树不可变；语义旁挂（View/Bind/InferredType/JsxInfo）一次投影；生成不回写输入树。

## 2. 语义查询（IDE / LSP）

- `pkg/gxcore`：`NewQuery` 复用 `compiler.ParseContext`，与编译器共享 AST 与 Binding，不自建解析器。
  - 位置查询用按偏移排序的标识符索引（`leafAtOffset` 二分，O(log N)）。
  - `Workspace` 构建对每份源码只 Parse 一次提取元数据，联合源码每包一次 Parse（跨文件语义必需）。
- `pkg/goxlsp`：浏览器端（WASM）语言服务，与桌面 LSP 有明确差异，不复用 `os/exec`。
- `internal/lsp`：桌面 LSP，诊断 worker 与主循环共享状态需串行/隔离；`gxWorkspace()` 按 URI 排序保证确定性。

## 3. 模块与跨文件

`pkg/module` 负责跨文件构建与依赖包契约注入（按 import alias 合并），`pkg/syntaxapi` 提供权威 Lexer 与公共语义契约。跨文件同名类型/组件用完整限定名区分。

## 4. 响应式运行时

- `runtime/signal`：单线程响应式核心——函数式 `Signal[T]`、依赖图、惰性 computed、串行 effect、Owner 生命周期。
  - 读热路径无锁、无 goroutine id、无原子操作。
  - 跨线程更新必须经 `app.Dispatch` / `Signal.safe` 投递到 UI Runtime，禁止后台 goroutine 裸写 Signal。
  - `-tags gxthreadcheck` 构建启用 UI 线程亲和守卫（调试诊断，默认构建零开销）。
  - 支持一个 Host 管理多窗口、多 App 共享 UI Loop；不支持多个独立 Host 在不同 goroutine 并行更新。
- `runtime/scene`：UI 模型与动态控制流——Branch（条件）、For（keyed 列表）、Owner（生命周期）、ChangeSink（增量变更）。
  - `ReactiveAdapter` 是进程级初始化配置（`SetReactiveAdapter` 仅建树前可调用），测试隔离用 `SetReactiveAdapterForTest`。
- `runtime/app`：App / Host / Backend 契约、任务调度、生命周期。Backend 核心契约小而稳定（`Backend` + 可选接口扩展）。

## 5. Backend 解耦

核心只依赖 `Backend` 契约（`Name()` / `NewWindow()`），具体平台（Rust / Skia / Web / GPU）通过可选接口扩展能力协商，不侵入核心。新入口统一为 `app.Use(backend)`；旧 `Register()` / `OpenBackend()` 已废弃。

## 6. 验证入口

```bash
export PATH=/tmp/go-toolchain/go/bin:$PATH GOTOOLCHAIN=local GOROOT=/tmp/go-toolchain/go
go build ./...
go vet ./...
go test ./...
go test -race ./...
go test -tags gxthreadcheck ./...
```

项目要求 Go 1.27.2+。历史自评见 `DEEP_SELF_REVIEW.md`；最新整改任务与修复记录见仓库外交付文档。
