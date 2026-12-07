package signal

// 审查 P1 响应式生命周期回归测试。

import (
	"testing"
)

// Effect Cleanup panic 后依赖必须保留——否则 Effect 永久失去订阅，
// 注释承诺的"下次依赖变化重跑"永远不会发生。
func TestEffectCleanupPanicPreservesDependencies(t *testing.T) {
	count := New(0)
	runs := 0
	panicOnCleanup := false

	Effect(func() {
		_ = count() // 建立对 count 的依赖
		runs++
		if panicOnCleanup {
			OnCleanup(func() {
				panic("cleanup failed")
			})
		}
	})

	if runs != 1 {
		t.Fatalf("初次执行 runs=%d, want 1", runs)
	}
	panicOnCleanup = true

	// 第一次写入：触发重跑，fn 内注册 cleanup（该 cleanup 在下一轮重跑前执行）。
	count(1)

	// 第二次写入：重跑前执行上一轮注册的 cleanup → panic。用 recover 捕获。
	func() {
		defer func() {
			if r := recover(); r == nil {
				t.Fatal("期望 cleanup panic")
			}
			// 只让这一轮 cleanup panic；后续重跑恢复正常，便于验证依赖仍在。
			panicOnCleanup = false
		}()
		count(2)
	}()

	// 关键断言：cleanup panic 后旧依赖仍在，第三次写入仍能触发 Effect。
	before := runs
	count(3)
	if runs <= before {
		t.Fatalf("cleanup panic 后依赖丢失：写入 count 未触发 Effect (runs 未增长, before=%d after=%d)", before, runs)
	}
}

// CreateRoot 构建期 panic 必须 Dispose 已创建的 Owner，否则 Effect/Cleanup 泄漏。
func TestCreateRootPanicDisposesOwner(t *testing.T) {
	cleaned := false
	func() {
		defer func() { _ = recover() }()
		CreateRoot(func(o *Owner) {
			OnCleanup(func() { cleaned = true })
			panic("build failed")
		})
	}()
	if !cleaned {
		t.Fatal("CreateRoot 构建期 panic 应 Dispose Owner 并执行其 cleanup")
	}
}

// Owner.Dispose 必须从 parent.children 移除自己，避免长生命周期父 Owner
// 持续持有历史子 Owner（动态分支/列表反复切换的内存增长）。
func TestDisposeDetachesFromParent(t *testing.T) {
	var parent, child *Owner
	parent = CreateRoot(func(o *Owner) {
		// 嵌套 CreateRoot：新 Owner 的 parent 是当前 ownerStack 栈顶。
		child = CreateRoot(func(_ *Owner) {})
	})

	parent.mu.Lock()
	before := len(parent.children)
	parent.mu.Unlock()
	if before != 1 {
		t.Fatalf("parent 应有 1 个子 Owner, got %d", before)
	}

	child.Dispose()

	parent.mu.Lock()
	after := len(parent.children)
	parent.mu.Unlock()
	if after != 0 {
		t.Fatalf("子 Owner Dispose 后应从 parent.children 移除, got %d", after)
	}
}
