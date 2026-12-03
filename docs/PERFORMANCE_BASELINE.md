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

## 六、后续优化建议（基于实测，未实施）

评审强调"不要过早追求零分配"，以下按优先级，需先有真实应用热点再动手：

1. **`[]any` 擦除**（P1，有明确数据）：`ForGetterOfSignal` 每次读把 `[]T` 转成 `[]any`，10 万项 = 2.4 MB / 10 万 alloc。若未来把 For 做成泛型运行时（保留 `[]T`，避免擦除），可直接消除。但需评估编译器发射面与 API 兼容成本。
2. **Computed 深链**（P2）：depth=1000 时 10,007 allocs，约每层 1 次。属预期，非热点时不优化。
3. **暂不做**：Subscriber 调度（分配已很低）、帧边界 hook（开销可忽略）、稳定组件嵌套（分配不随深度增长）。

## 复现命令

```bash
cd gox-core
go test ./runtime/signal -run '^$' -bench 'Benchmark(SignalRead|SignalWrite|PlainVariableRead|ComputedRead|ComputedChain|SignalReadInEffect|SignalWriteSubscribers|EffectCreateDispose|AfterEffectsFlush|Vec)' -benchmem -benchtime=100x -count=1
go test ./runtime/scene -run '^$' -bench 'Benchmark(ForResolveScale|ForBoxingAlloc|ForSingleItemUpdate|ForPrependHead|ForReshuffle|BranchSwitch|NestedComponentUpdate|FrameIncrementalCommit|ForResolveUnchanged|ForGetterOfSignalUnchanged|Diff)' -benchmem -benchtime=100x -count=1
```
