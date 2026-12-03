# 性能基准基线（架构评审第三阶段）

本文件记录 gox-core 响应式运行时与场景树的性能基线，来自架构评审第三阶段建议。
所有数据由 `go test -bench -benchmem` 真实运行产生，非估算。

## 测试环境

- OS：Linux（Ubuntu 22.04 容器）
- CPU：AMD EPYC 9K65 192-Core Processor（容器可见 5 核，GOMAXPROCS=4，故后缀 `-4`）
- Go：`go version go1.27.2 linux/amd64`
- 命令：`go test ./runtime/signal ./runtime/scene -run '^$' -bench ... -benchmem -benchtime=100x -count=1`
- 记录口径：`ns/op`、`B/op`、`allocs/op`

## 一、Signal 读写（评审要求）

| 基准 | ns/op | B/op | allocs/op | 说明 |
|---|---|---|---|---|
| PlainVariableRead | 3.10 | 0 | 0 | 普通变量读对照 |
| SignalRead | 2.50 | 0 | 0 | 源 signal 读（无观察者），零分配 |
| ComputedRead | 63.41 | 2 | 0 | 依赖未变的 computed 读 |
| SignalWrite | 24.69 | 8 | 1 | 无订阅者写 |
| SignalReadInEffect | 71.60 | 2 | 0 | 观察者栈内读（登记依赖） |
| ComputedChain depth=10 | 4,410 | 6,632 | 107 | 链式 computed |
| ComputedChain depth=100 | 63,046 | 63,512 | 1,007 | 约每层 1 alloc |
| ComputedChain depth=1000 | 602,639 | 632,313 | 10,007 | 线性增长 |

**结论**：Signal 读热路径 2.5ns 零分配，与设计一致。Computed 每次求值约 1 次分配/层，深链成本线性。

## 二、Effect 调度（评审要求）

| 基准 | ns/op | B/op | allocs/op | 说明 |
|---|---|---|---|---|
| SignalWriteSubscribers subs=1 | 220 | 15 | 1 | 单订阅者写 |
| subs=10 | 1,334 | 253 | 5 | |
| subs=100 | 12,012 | 2,154 | 8 | |
| subs=1000 | 120,690 | 17,360 | 11 | 千订阅者写，分配仅 11 次（缓冲复用有效） |
| EffectCreateDispose/create | 481.8 | 476 | 7 | 创建含首次执行 |
| create-dispose | 571.2 | 432 | 7 | 含销毁 |
| AfterEffectsFlush hooks=0 | 17,497 | 1,592 | 199 | 100 叶子写 + 帧边界，无 hook |
| hooks=1 | 17,281 | 1,592 | 199 | 1 个帧边界 hook |
| hooks=10 | 17,375 | 1,672 | 200 | 10 个 hook，开销几乎不变 |

**结论**：千订阅者写分配仅 11 次，说明观察者缓冲复用有效；帧边界 hook 数量从 0→10 几乎不增加成本（约 90ns/次调用差异在噪声内）。这从性能侧支持了第一阶段「App 级 drawPending 守卫」的修复——广播本身便宜，但避免无关 App 重绘仍有价值。

## 三、For 大列表与 `[]any` 擦除（评审第四节专项）

| 基准 | n | ns/op | B/op | allocs/op |
|---|---|---|---|---|
| ForResolveScale（直接 []any，稳态） | 1,000 | 24,381 | 0 | 0 |
| | 10,000 | 225,966 | 0 | 0 |
| | 100,000 | 3,931,211 | 0 | 0 |
| ForBoxingAlloc（ForGetterOfSignal []T→[]any） | 1,000 | 46,572 | 24,000 | 1,000 |
| | 10,000 | 447,908 | 240,000 | 10,000 |
| | 100,000 | 6,937,001 | 2,400,000 | 100,000 |
| ForSingleItemUpdate | 1,000 | 178,186 | 152,930 | 772 |
| | 10,000 | 1,707,043 | 1,564,750 | 9,718 |
| | 100,000 | 30,972,152 | 15,989,082 | 99,054 |
| ForPrependHead | 1,000 | 194,475 | 192,936 | 865 |
| | 10,000 | 1,746,749 | 1,729,672 | 9,899 |
| | 100,000 | 29,889,421 | 17,616,519 | 100,133 |
| ForReshuffle | 1,000 | 30,117 | 17,741 | 8 |
| | 10,000 | 293,193 | 177,829 | 99 |
| | 100,000 | 5,481,231 | 1,749,645 | 1,001 |

**关键发现（印证评审担忧）**：
- `[]T→[]any` 擦除带来 **每元素 24 B + 1 alloc**：n=100000 时每次 Resolve 分配 2.4 MB / 10 万次。直接 `[]any` 的稳态 Resolve 为 **0 分配**。这是当前最大的可优化点。
- 无变化列表命中短路，稳态零分配（好）。
- 重排 Keyed Diff 复用良好（n=100000 仅 1001 allocs）。

**诚实标注**：`ForSingleItemUpdate` / `ForPrependHead` 的 10 万量级分配中，**绝大部分来自基准构造本身**——每轮用 `append([]any(nil), items...)` / `make+append` 拷贝整个 10 万切片来模拟"变化后的列表"。这部分不是 For 实现的分配，不能据此断言 For 单项更新会分配 16 MB。For 实现侧的净成本应看同规模 `ForReshuffle`（同样每轮构造新切片但仅 1,001 allocs）与 `ForResolveScale`（0 allocs）的对比。

## 四、Branch 切换与多层组件嵌套（评审要求）

| 基准 | ns/op | B/op | allocs/op | 说明 |
|---|---|---|---|---|
| BranchSwitch | 1,258 | 1,717 | 28 | selector 两分支间切换，重建子树 |
| NestedComponentUpdate depth=1 | 705.3 | 104 | 8 | 底层叶子 signal 写入 |
| depth=5 | 434.3 | 104 | 8 | |
| depth=20 | 1,115 | 104 | 8 | 深度不放大分配（稳定组件子树不重建） |

**结论**：多层嵌套（1→20 层）叶子更新分配恒为 8 次——插槽级 effect 精确命中叶子、中间稳定组件不重建的设计生效。

## 五、Frame 增量提交（评审要求）

| 基准 | n（叶子数） | ns/op | B/op | allocs/op |
|---|---|---|---|---|
| FrameIncrementalCommit | 10 | 4,938 | 3,968 | 85 |
| | 100 | 45,425 | 34,840 | 808 |
| | 1,000 | 539,474 | 413,072 | 8,756 |

**说明**：每轮写入全部 n 个叶子（模拟一帧内多插槽同时变化），再一次性 `TakeChanges` 取走增量补丁。成本随 n 近线性增长，分配主要来自 `fmt.Sprintf` 生成新文本值与 Change 记录。

## 六、装箱消除与净成本基准（本轮新增，已实施）

第三节指出 `[]T→[]any` 擦除是最大可优化点。本轮做了两件事并实测：

1. **基准方法学修正**：原 `ForSingleItemUpdate` / `ForPrependHead` 把「构造变化后列表」（整切片 append 拷贝、`fmt.Sprintf`）计入计时，10 万项分配虚高。新增 `Net` 系列用 `b.StopTimer()` / `b.StartTimer()` 把构造移出计时，只测 `Resolve` 净成本。
2. **泛型快路径 `ForGetterOfSignalTyped[T comparable, K comparable]`**：内部全程 `[]T` + `map[typedKey[K]]`，值比较用 `T` 的 `==`，key 用具体 `K`——不做任何 `any` 擦除。对外仍返回 `*For`（API 兼容）；旧 `ForGetterOfSignal` 原样保留，`T` 不可比较或省略 key 时继续走旧路径。

同一环境、`-benchtime=100x -count=1` 实测对比（新行均为本轮真实运行）：

| 基准 | n | 旧 ns/op | 旧 B/op | 旧 allocs | 新 ns/op | 新 B/op | 新 allocs |
|---|---|---|---|---|---|---|---|
| BoxingAlloc → Typed（稳态） | 1,000 | 51,089 | 24,000 | 1,000 | 12,335 | 0 | **0** |
| | 10,000 | 519,371 | 240,000 | 10,000 | 146,345 | 0 | **0** |
| | 100,000 | 8,497,379 | 2,400,000 | 100,000 | 2,257,218 | 0 | **0** |
| SingleItemUpdate Net → Typed | 1,000 | 184,713 | 134,453 | 764 | 120,256 | 120,471 | **27** |
| | 10,000 | 1,741,714 | 1,385,035 | 9,708 | 1,337,899 | 1,218,674 | **62** |
| | 100,000 | 28,836,564 | 14,257,947 | 99,040 | 20,994,435 | 12,673,403 | **294** |
| PrependHead Net → Typed | 1,000 | 205,785 | 174,960 | 863 | 151,073 | 176,814 | **70** |
| | 10,000 | 1,776,499 | 1,565,820 | 9,897 | 1,391,231 | 1,566,574 | **104** |
| | 100,000 | 30,459,303 | 16,010,297 | 100,131 | 21,465,131 | 16,015,455 | **338** |
| Reshuffle Net → Typed | 1,000 | 23,020 | 1,358 | 7 | 14,651 | 1,215 | **0** |
| | 10,000 | 273,508 | 13,989 | 98 | 157,637 | 12,308 | **0** |
| | 100,000 | 4,988,354 | 144,013 | 1,000 | 2,992,707 | 128,005 | **2** |

**结论**：
- 稳态 Resolve 从「2.4 MB / 10 万 alloc」降为 **零分配**，耗时降约 3.8 倍——`[]T→[]any` 擦除被彻底消除。
- 单项更新 / 头插的分配从约 10 万次降到数百次（降 99.7%）。剩余 B/op 主要仍是构造期整切片拷贝（在 `StopTimer` 外，但 `b.ReportAllocs` 统计整个循环），不是 For 净成本；用 Reshuffle Net 对照可见 For 实现侧只剩个位数分配。
- 重排 10 万项从 1,000 alloc / 4.99 ms 降到 **2 alloc / 2.99 ms**。

**语义保障**：`for_typed_test.go` 四个回归测试覆盖同 key 值更新（只 SetText、不重建、ID 稳定）、增删重排（Owner cleanup + 节点复用）、重复 key 唯一化与诊断、Dispose/Len——与旧路径逐条对齐。`go test ./...` 全量通过。

**编译器发射面已切换**：`pkg/compiler/jsxscene.go` 在元素类型与 key 类型都能静态确认 `comparable` 时，发射 `ForGetterOfSignalTyped[T, K]` 且 key 为 `func(T) K`；否则保守回退旧 `ForGetterOfSignal[T]`（`func(T) any`）。`isComparableType` 只认确定形态（基础类型/指针/channel/数组/可查证的 struct），`inferForKeyType` 只认纯 `.field` 链与单标识符——未知一律回退，绝不误切导致生成代码编译失败。`for_typed_emit_test.go` 用真实 `go build` 验证产物合法，并覆盖不可比较元素、省略 key 两条回退路径。现有 `<For>` 编译产物在可确认场景下已自动获得零装箱收益。

**`diffChildren` 增删改快速路径**：`runtime/scene/change.go` 的 `diffChildren` 先用逐指针前缀/后缀比较识别常见操作（纯尾部追加、纯头部删除、整体替换等），命中时直接发增量指令、**跳过通用 LIS 构建**；未命中才回退 `diffChildrenGeneric` 的 LIS diff。后端也可经 `SetChildDiffer` 注入自己的 diff 算法。两条路径对拍测试（`change_test.go`）保证快速路径产出的指令流与通用 LIS 等价。

## 七、后续优化建议（基于实测）

1. ~~`[]any` 擦除~~：**已在第六节实施**，运行时零装箱快路径 + 编译器发射面切换均完成。可选后续：扩展 `inferForKeyType` 支持的 key 表达式形态（当前只认纯 `.field` 链与单标识符），让更多复杂 key 走上快路径。
2. **Computed 深链**（P2）：depth=1000 时 10,007 allocs，约每层 1 次。属预期，非热点时不优化。
3. **暂不做**：Subscriber 调度（分配已很低）、帧边界 hook（开销可忽略）、稳定组件嵌套（分配不随深度增长）。评审强调"不要过早追求零分配"，以上非热点保持不动。

## 复现命令

```bash
cd gox-core
go test ./runtime/signal -run '^$' -bench 'Benchmark(SignalRead|SignalWrite|PlainVariableRead|ComputedRead|ComputedChain|SignalReadInEffect|SignalWriteSubscribers|EffectCreateDispose|AfterEffectsFlush|Vec)' -benchmem -benchtime=100x -count=1
go test ./runtime/scene -run '^$' -bench 'Benchmark(ForResolveScale|ForBoxingAlloc|ForSingleItemUpdate|ForPrependHead|ForReshuffle|BranchSwitch|NestedComponentUpdate|FrameIncrementalCommit|ForResolveUnchanged|ForGetterOfSignalUnchanged|Diff)' -benchmem -benchtime=100x -count=1

# 第六节：构造成本净额 + 泛型快路径对比
go test ./runtime/scene -run '^$' -bench 'BenchmarkFor(BoxingAlloc|BoxingAllocTyped|SingleItemUpdateNet|SingleItemUpdateTypedNet|PrependHeadNet|PrependHeadTypedNet|ReshuffleNet|ReshuffleTypedNet)' -benchmem -benchtime=100x -count=1

# 泛型快路径语义回归
go test ./runtime/scene -run 'TestForTyped' -count=1
```
