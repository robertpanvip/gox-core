// Package signal 是 GX 响应式 signal 语法糖的运行时。
//
// 线程模型（GX 响应式系统的正式设计原则）：
//
//	响应式系统是单线程的，业务任务可以是多线程的。
//
// Signal 读写、Computed 重算、Effect 执行、Owner 生命周期全部发生在唯一的
// UI Runtime 执行上下文中。因此依赖追踪不需要 goroutine id、不需要全局锁、
// 不需要 runtime.Stack 抓栈——Signal 读热路径只有一次切片判空 + 一次 map 写入。
// 后台 goroutine（网络 / IO / 定时器）不得直接读写响应式 Signal，而应通过
// Signal.Safe(fn) 把更新闭包投递给 UI Runtime；Signal.Batch(fn) 只负责在同一
// 上下文内合并一批写入，不做线程切换。
//
// GX 写法（signal/let/effect）：
//
//	signal count = 0
//	let doubled = Signal.computed(() => count * 2)
//	Signal.effect(() => println(count))
//	count = 5                       // 写 → effect 自动重跑
//
// 转译后用「函数式 signal」表达读写，无需 .get()/.set()：
//
//	count := Signal.New(0)                                   // Signal[int]
//	doubled := Signal.Computed(func() int { return count()*2 })
//	Signal.Effect(func() { println(count()) })
//	count(5)                          // 无参调用=读，带参调用=写
//
// Signal[T] 是一个 func(...T) T：无参调用读当前值，带参调用写入新值并
// 触发依赖它的 computed/effect 失效与重跑。依赖追踪采用「推拉结合」：
//   - 读 signal/computed 时，若存在当前观察者，登记依赖边；
//   - 写 signal 时，向下游传播脏标记（computed）并收集 effect 重跑；
//   - computed 惰性求值：脏标记只在真正被读时触发重算，避免中间抖动。
//
// # 架构不变量（线程与多实例契约）
//
// 下列约束是响应式系统正确性的前提，调用方（App / Host）必须遵守：
//
//  1. 单一 UI Runtime 线程：包级 ownerStack（见 owner.go）与 observers 是全局
//     单例，不含 goroutine 分桶。同一时刻只允许一个 UI Runtime 线程执行
//     Signal 读写 / Owner 建树 / 依赖重算；不同 Runtime 不得并发触碰响应式状态。
//  2. 后台线程隔离：网络 / IO / 定时器等后台 goroutine 不得直接读写 Signal，
//     必须经 Signal.Safe(fn) 把闭包投递回绑定的 UI Runtime 执行。
//  3. 多 App 共用 Host：同一 Host 下的多个 App 共享一个 UI 事件循环与同一 UI
//     线程，各自的 Owner 树相互独立，但响应式状态仍在同一线程上串行更新。
//  4. 多 Host 不并行响应式：允许进程内存在多个 Host，但其 UI Loop 不得在多个
//     goroutine 上并行执行响应式更新；需要并行时须由宿主保证互斥。
//
// 运行时守卫：默认发布构建不在热路径抓栈（零开销）；仅在 -tags gxthreadcheck
// 构建下启用线程亲和检查——由宿主调用 BindUIThread 绑定唯一合法 UI goroutine，
// 违规写入「报告 + 继续」而非 panic，用于调试环境把并发隐患提前暴露为可读栈。
// 该守卫是调试辅助，不是运行时保护；正确性仍依赖上述契约被遵守。
package signal

import (
	"reflect"
)

// Signal[T] 是读写一体的 signal。无参调用读，返回当前值；带参调用写第一个参数。
type Signal[T any] func(...T) T

// ---------- 依赖追踪核心（单线程，无锁） ----------

// observers 是当前观察者栈，栈顶即正在重算的 computed/effect。
// 严格单线程模型下它只被 UI Runtime 访问，无需按 goroutine 分桶，也无需加锁。
var observers []*node

// node 是一个依赖图节点：源 signal、computed 或 effect 共用。
type node struct {
	subs        map[*node]struct{} // 下游：谁依赖我
	deps        map[*node]struct{} // 上游：我依赖谁
	dirty       bool               // computed 的缓存是否失效
	version     uint64             // 失效版本号：检测「计算期间又变脏」
	computing   bool               // computed 是否正在重算（单线程重入即环）
	isEffect    bool               // 是否为 effect（写时直接重跑，而非仅标脏）
	run         func()             // computed 的重算 / effect 的函数体
	running     bool               // effect 是否正在执行（合并执行期间的重跑请求）
	queued      bool               // 执行期间又收到重跑请求
	owner       *Owner             // 所属响应式作用域，销毁时级联 Dispose
	disposed    bool               // 已销毁：不再重跑、不再登记依赖
	equals      func(a, b any) bool
	runCleanups []func()
	mark        uint64 // collectDirty 去重标记（epoch）
	batchMark   uint64 // Batch 收集 pending 时去重标记（epoch）
}

func newNode(isEffect bool) *node {
	return &node{
		subs:     make(map[*node]struct{}),
		deps:     make(map[*node]struct{}),
		dirty:    true,
		isEffect: isEffect,
	}
}

// track 把当前观察者栈顶登记为 n 的下游。调用方已确认 observers 非空。
func track(n *node) {
	ob := observers[len(observers)-1]
	ob.deps[n] = struct{}{}
	n.subs[ob] = struct{}{}
}

// markDirty 把一个 computed 节点标脏并递增失效版本号。
func markDirty(n *node) {
	n.dirty = true
	n.version++
}

// clearDeps 清空 n 的上游依赖。复用原 map（clear 保留 bucket），避免每次
// 重跑都 make 新 map 制造持续的 GC 压力。
func clearDeps(n *node) {
	checkUIThread("clearDeps") // 改依赖图 map：必须 UI 线程
	for dep := range n.deps {
		delete(dep.subs, n)
	}
	clear(n.deps)
}

var dirtyEpoch uint64

// collectDirty 从 n 向下游传播脏标记，返回需要重跑的 effect。
// 用节点上的 mark + 全局 epoch 去重，零 map 分配（相比旧的每次 new seen map）。
func collectDirty(n *node) []*node {
	if len(n.subs) == 0 {
		return nil
	}
	checkUIThread("collectDirty") // 写信号触发的标脏传播：必须 UI 线程
	dirtyEpoch++
	epoch := dirtyEpoch
	var effects []*node
	var walk func(*node)
	walk = func(cur *node) {
		for sub := range cur.subs {
			if sub.mark == epoch {
				continue
			}
			sub.mark = epoch
			if sub.isEffect {
				effects = append(effects, sub)
			} else {
				markDirty(sub)
				walk(sub)
			}
		}
	}
	walk(n)
	return effects
}

// withObserver 执行 fn，期间把 n 压入观察者栈并重建依赖集合。
//
// 栈恢复用 defer 保证：即便 cleanup 或 fn panic（如循环依赖检测触发），观察者
// 栈也不会被污染（评审 P0）。关键在于 defer 必须**先于** cleanup 注册——cleanup
// 是用户代码，可能 panic；若 defer 排在 cleanup 之后，panic 会让 observers 永久
// 多出一项，后续无关的 Signal 读取会错误登记到这个「幽灵观察者」上，依赖被污染
// 且问题延迟暴露。Owner 栈由 runWithOwner 内部的 defer 独立保证恢复。
//
// Cleanup panic 策略（明确规则）：panic 原样向上传播（不吞用户异常）；本次剩余
// cleanup 与 fn 不再执行；但 observers / ownerStack / computing / running 等运行时
// 内部状态全部通过 defer 复位，不会破坏整个 Runtime。Effect 下次因依赖变化重跑、
// Computed 下次被读取时会重新走完整流程。
func withObserver(n *node, fn func()) {
	checkUIThread("withObserver") // 重算/effect 重建依赖：必须 UI 线程
	observers = append(observers, n)
	// 先注册栈恢复，再执行任何可能 panic 的用户代码。
	defer func() {
		observers = observers[:len(observers)-1]
	}()

	// 审查 P1：保存旧依赖，直到确认本轮成功重建。旧实现先 clearDeps 再跑
	// cleanup，cleanup panic 时 fn 不执行、新依赖未建立、旧依赖已清——Effect
	// 永久失去订阅，注释承诺的"下次依赖变化重跑"永远不会发生。这里在
	// cleanup/fn panic 时恢复旧依赖，保证下次仍能触发重跑。
	oldDeps := make([]*node, 0, len(n.deps))
	for dep := range n.deps {
		oldDeps = append(oldDeps, dep)
	}
	clearDeps(n)
	restored := false
	defer func() {
		if r := recover(); r != nil && !restored {
			// 恢复旧依赖：重新登记 n → dep 的订阅关系。
			for _, dep := range oldDeps {
				if dep.disposed {
					continue
				}
				n.deps[dep] = struct{}{}
				dep.subs[n] = struct{}{}
			}
			panic(r) // panic 原样向上传播（不吞用户异常）
		}
	}()

	cleanups := n.runCleanups
	n.runCleanups = nil
	for _, c := range cleanups {
		c() // 每次重跑前执行上一轮的 onCleanup（SolidJS 语义）
	}
	// 恢复创建时的 Owner 作用域：重跑/条件分支/列表重建子树时 fn 内会
	// 新建计算、注册 cleanup，并沿 Owner 链 Lookup context。
	runWithOwner(n.owner, fn)
	restored = true
}

// ---------- 公开 API ----------

// New 创建一个值为 v 的源 signal。相等性判断对可比较类型走 `==` 快路径，
// 不可比较类型（slice/map/func）回退 reflect.DeepEqual——避免无谓的深比较。
// 写入值未变化时短路，不触发下游。需要「每次写都通知」请用
// NewWithEquals(v, func(a,b T) bool { return false })。
func New[T any](v T) Signal[T] {
	return NewWithEquals(v, defaultEquals[T])
}

// defaultEquals 动态类型相同且可比较时用 ==，否则用 reflect.DeepEqual。
// 用动态类型判断而非类型参数约束，使 interface{} 类型 signal 也安全
// （写入不同动态类型→不相等；写入不可比较动态值→深比较，不会 panic）。
func defaultEquals[T any](a, b T) bool {
	av, bv := any(a), any(b)
	ta, tb := reflect.TypeOf(av), reflect.TypeOf(bv)
	if ta != tb {
		return false
	}
	if ta == nil || ta.Comparable() {
		return av == bv
	}
	return reflect.DeepEqual(a, b)
}

// NewWithEquals 用自定义相等策略创建 signal。equals(a,b) 返回 true 表示两值
// 相等，写入被忽略、不触发下游。equals 为 nil 时退化为「永不相等」（每次写都通知）。
func NewWithEquals[T any](v T, equals func(a, b T) bool) Signal[T] {
	n := newNode(false)
	if equals != nil {
		eq := equals
		n.equals = func(a, b any) bool {
			av, aok := a.(T)
			bv, bok := b.(T)
			if !aok || !bok {
				return false
			}
			return eq(av, bv)
		}
	}
	st := &state[T]{n: n, value: v}
	return func(args ...T) T {
		if len(args) > 0 {
			next := args[0]
			if n.equals != nil && n.equals(st.value, next) {
				return st.value // 相等：跳过标脏与调度
			}
			// 评审 P2：线程检查放在写入口而非依赖传播阶段。旧实现只在
			// collectDirty 内检查，无订阅者时 collectDirty 早退，gxthreadcheck
			// 构建下后台 goroutine 写「无订阅者 signal」不会被诊断——但写入
			// st.value 本身就是触碰共享响应式状态的结构变更，必须在 UI 线程。
			// 默认构建 checkUIThread 是空函数，零开销、不影响读热路径。
			checkUIThread("signalWrite")
			st.value = next
			dispatchEffects(collectDirty(st.n))
		}
		// 读热路径：无观察者时只做一次切片判空，直接返回——无锁、无 goid、
		// 无原子操作。 observers 非空说明当前在 computed/effect 内，登记依赖。
		if len(observers) > 0 {
			// 审查 P1：带观察者读取会修改共享依赖图（track 写 ob.deps/n.subs），
			// gxthreadcheck 下须诊断后台线程读取。默认构建此调用是内联空函数，
			// 零开销；无观察者（纯读）路径不检查，保持读热路径零成本。
			checkUIThread("signalRead")
			track(st.n)
		}
		return st.value
	}
}

// Computed 创建一个派生 signal：f 的结果被缓存，仅在依赖变化时惰性重算。
// 派生 signal 是只读的（带参调用写入会 panic）。
func Computed[T any](f func() T) Signal[T] {
	s, _ := ComputedWithHandle(f)
	return s
}

// ComputedWithHandle 创建派生 signal 并返回其 Computation 句柄。句柄可 Dispose
// 以断开依赖；若在某个 Owner 内创建，Owner 销毁时级联销毁。
func ComputedWithHandle[T any](f func() T) (Signal[T], Computation) {
	st := &state[T]{n: newNode(false)}
	attachToOwner(st.n)
	recompute := func() {
		// 评审 P2-#11：已销毁 Owner 下创建的节点在 attachToOwner 中被标记 disposed
		// （创建即作废）。作废的 computed 不得重算、不得登记依赖，直接返回零值。
		if st.n.disposed || !st.n.dirty {
			return
		}
		// 单线程下 computing 即可区分「首次重算」与「重入成环」：同一个调用栈
		// 再次进入说明 f() 直接或间接读取了自身。立即 panic 阻止无限递归。
		if st.n.computing {
			panic("gx/signal: 检测到循环依赖：computed 直接或间接读取了自身")
		}
		st.n.computing = true
		defer func() { st.n.computing = false }()

		for {
			startVersion := st.n.version
			var result T
			withObserver(st.n, func() { result = f() })
			// f() 的 panic 原样向上传播——响应式核心不吞用户异常（评审 P1）。
			// computing（本函数 defer）、observers / ownerStack（withObserver /
			// runWithOwner 的 defer）、running（scheduleEffect 的 defer）均已复位；
			// dirty 保持 true，下次读取会重新计算，旧值不变。
			if st.n.version != startVersion {
				continue // 计算期间又脏：丢弃旧结果，保持 dirty 并重试
			}
			st.value = result
			st.n.dirty = false
			return
		}
	}
	st.n.run = recompute
	sig := func(args ...T) T {
		if len(args) > 0 {
			panic("signal.Computed: computed 值是只读的，不能写入")
		}
		recompute()
		// 评审 P2-#11：作废节点不得被登记为其他计算/effect 的依赖，否则下游
		// 订阅到一个永不重算的源，语义上等同于悬挂订阅。
		if len(observers) > 0 && !st.n.disposed {
			track(st.n)
		}
		return st.value
	}
	return sig, &handle{n: st.n}
}

// scheduleEffect 串行调度一个 effect 的执行。单线程下同一 effect 不会并发，
// 但执行期间写信号可能递归触发本 effect 的重跑请求：running 期间只记 queued，
// 本次结束后合并重跑一次，避免重复抖动。panic 时调度状态仍由 defer 复位。
func scheduleEffect(e *node) {
	if e.disposed {
		return
	}
	if e.running {
		e.queued = true
		return
	}
	e.running = true
	defer func() {
		e.running = false
		e.queued = false
	}()
	for {
		e.run()
		if e.queued {
			e.queued = false
			continue
		}
		return
	}
}

// Effect 立即执行一次 f，并在其依赖的任意 signal 变化时自动重跑。
// f 每次执行前重建依赖集合，因此条件分支里的依赖会被正确增删。
// 返回 Computation 句柄：Dispose() 可停止该 effect 并清理订阅；若在某个
// Owner 内创建，Owner 销毁时也会级联销毁它。
func Effect(f func()) Computation {
	n := newNode(true)
	n.run = func() { withObserver(n, f) }
	attachToOwner(n)
	scheduleEffect(n) // 首次立即执行
	return &handle{n: n}
}

// EffectWithOwner 在指定 Owner 下创建 effect，返回其句柄。
func EffectWithOwner(o *Owner, f func()) Computation {
	var h Computation
	RunWithOwner(o, func() { h = Effect(f) })
	return h
}

// state 保存 signal 的节点与当前值。单线程模型下 value 是普通字段——
// 只有 UI Runtime 会读写它，无需原子指针（省去每次写的装箱分配）。
type state[T any] struct {
	n     *node
	value T
}
