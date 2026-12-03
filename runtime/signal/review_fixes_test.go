package signal_test

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/robertpanvip/gox-core/runtime/signal"
)

// TestWithObserverCleanupPanicRestoresStack 验收评审 P0：
// Cleanup（用户代码）panic 时，观察者栈必须已由前置 defer 恢复，否则后续无关
// Signal 读取会错误地把新依赖登记到这个「幽灵观察者」上，污染依赖图。
func TestWithObserverCleanupPanicRestoresStack(t *testing.T) {
	src := signal.New(0)
	var runs atomic.Int64
	registered := false

	func() {
		defer func() {
			if r := recover(); r == nil {
				t.Fatal("期望 cleanup panic 向上传播")
			}
		}()
		signal.Effect(func() {
			_ = src()
			if !registered {
				registered = true
				signal.OnCleanup(func() { panic("cleanup boom") })
			}
			runs.Add(1)
		})
		// 触发重跑：上一轮注册的 cleanup 先执行并 panic，effect body 不再执行。
		src(1)
	}()

	base := runs.Load()
	if base != 1 {
		t.Fatalf("首次执行应只有 1 次, got=%d", base)
	}

	// 关键断言：panic 后观察者栈已清空。下面这次普通读取不应登记任何依赖。
	other := signal.New(0)
	_ = other() // 若栈被污染，这里会把幽灵 effect 登记为 other 的订阅者
	other(1)    // 写入无关 signal 不应触发之前的 effect
	if got := runs.Load(); got != base {
		t.Fatalf("观察者栈被污染：无关 signal 写入触发了旧 effect, base=%d got=%d", base, got)
	}
}

// TestBatchEffectDeduplicatedPerEpoch 验收评审 P1：同一 Batch 内多次写入只把
// Effect 收集一次（epoch 打标去重），且不同 Batch 各自独立去重。
func TestBatchEffectDeduplicatedPerEpoch(t *testing.T) {
	src := signal.New(0)
	var runs atomic.Int64
	signal.Effect(func() { _ = src(); runs.Add(1) })
	base := runs.Load()

	signal.Batch(func() {
		src(1)
		src(2)
		src(3)
	})
	if got := runs.Load(); got != base+1 {
		t.Fatalf("单批多次写入应合并为 1 次 effect, base=%d got=%d", base, runs.Load())
	}

	signal.Batch(func() {
		src(4)
		src(5)
	})
	if got := runs.Load(); got != base+2 {
		t.Fatalf("第二批应再触发 1 次 effect, base=%d got=%d", base, runs.Load())
	}
}

// TestBatchPanicStillFlushesWrites 验收评审 P1：Batch 内 panic 时 defer 仍冲刷
// 已收集的 Effect，已写入的 Signal 值保留，随后 panic 原样向上传播。
func TestBatchPanicStillFlushesWrites(t *testing.T) {
	src := signal.New(0)
	var runs atomic.Int64
	signal.Effect(func() { _ = src(); runs.Add(1) })
	base := runs.Load()

	func() {
		defer func() {
			if r := recover(); r == nil {
				t.Fatal("期望 Batch 内 panic 向上传播")
			}
		}()
		signal.Batch(func() {
			src(1)
			src(2)
			panic("batch boom")
		})
	}()

	if got := src(); got != 2 {
		t.Fatalf("Batch 内已写入的值应保留, got=%d", got)
	}
	if got := runs.Load(); got <= base {
		t.Fatalf("panic 后已收集的 effect 仍应冲刷, base=%d got=%d", base, runs.Load())
	}
}

// TestComputedPanicPropagatesAndRecovers 验收评审 P1：Computed 内 panic 原样向外
// 传播（不吞用户异常），且 computing / observers / ownerStack 等内部状态由各层
// defer 复位——下一次读取能正常重算，而不是误报「循环依赖」。
func TestComputedPanicPropagatesAndRecovers(t *testing.T) {
	src := signal.New(1)
	boom := true
	c := signal.Computed(func() int {
		v := src()
		if boom {
			panic("computed boom")
		}
		return v * 2
	})

	func() {
		defer func() {
			if r := recover(); r == nil {
				t.Fatal("期望 Computed 内 panic 向上传播")
			}
		}()
		_ = c()
	}()

	// panic 后观察者栈与 computing 标志都必须复位。
	boom = false
	if got := c(); got != 2 {
		t.Fatalf("panic 后 Computed 应能正常重算, got=%d", got)
	}

	// 再验一次观察者栈：普通读取不得污染依赖。
	other := signal.New(10)
	_ = other()
	var runs atomic.Int64
	signal.Effect(func() { _ = other(); runs.Add(1) })
	base := runs.Load()
	other(11)
	if got := runs.Load(); got <= base {
		t.Fatalf("Computed panic 后依赖追踪应仍正常, base=%d got=%d", base, got)
	}
}

// TestLockedGetterNoDeadlockWhenEffectReadsSameGetter 验收评审 P0：
// LockedGetter/LockedGetterShared 持锁执行 Effect 会死锁——写 getter 时
// dispatchEffects 同步跑订阅者，订阅者再读同一 getter 需重入不可重入的 mu。
// 修复后写入必须立即返回，且 Effect 能重新执行读到新值。
func TestLockedGetterNoDeadlockWhenEffectReadsSameGetter(t *testing.T) {
	run := func(t *testing.T, g func(func() string, func(string)) signal.Signal[string]) {
		t.Helper()
		backing := "old"
		getter := g(func() string { return backing }, func(v string) { backing = v })

		var runs atomic.Int64
		var seen atomic.Value
		seen.Store("")
		signal.Effect(func() {
			v := getter() // Effect 内读取同一 getter —— 重入点
			seen.Store(v)
			runs.Add(1)
		})
		if runs.Load() != 1 {
			t.Fatalf("首次执行应为 1 次, got=%d", runs.Load())
		}

		done := make(chan struct{})
		go func() {
			getter("new") // 写触发同步调度 Effect；持锁实现会卡在此处
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("DEADLOCK: 写 getter 未返回（持锁执行 Effect 导致重入死锁）")
		}
		if runs.Load() != 2 {
			t.Fatalf("写入后 Effect 应再执行 1 次, got=%d", runs.Load())
		}
		if got := seen.Load().(string); got != "new" {
			t.Fatalf("Effect 应读到新值 new, got=%q", got)
		}
		if got := getter(); got != "new" {
			t.Fatalf("getter 读回值应为 new, got=%q", got)
		}
	}

	t.Run("LockedGetter", func(t *testing.T) {
		run(t, signal.LockedGetter[string])
	})
	t.Run("LockedGetterShared", func(t *testing.T) {
		shared := signal.LockedGetterShared[string]
		run(t, func(get func() string, set func(string)) signal.Signal[string] {
			return shared("regression_shared_key", get, set)
		})
	})
}

// TestLockedGetterEffectWritesSameGetter 验收评审 P0 延伸：
// Effect 内写同一个 LockedGetter（读 → 判断变化 → 再写 → 再调度）不得死锁，
// 且由 scheduleEffect 的 queued 合并机制收敛，不会无限重跑。
func TestLockedGetterEffectWritesSameGetter(t *testing.T) {
	backing := 0
	g := signal.LockedGetter(func() int { return backing }, func(v int) { backing = v })

	var runs atomic.Int64
	signal.Effect(func() {
		v := g()
		runs.Add(1)
		if v < 3 {
			g(v + 1) // Effect 内写同一 getter（重入点）
		}
	})

	done := make(chan struct{})
	go func() { g(0); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("DEADLOCK: Effect 内写同一 getter 卡住")
	}
	if got := g(); got != 3 {
		t.Fatalf("自增应收敛到 3, got=%d", got)
	}
	if runs.Load() > 8 {
		t.Fatalf("Effect 重跑次数异常（可能未收敛）: %d", runs.Load())
	}
}
