package scene_test

import (
	"testing"
	"time"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
)

// 评审 P2-#8：For.Resolve / typedForEngine.resolve 在持锁状态下调用用户回调 each。
// 两类确定性问题必须回归：
//  1. each panic 时 f.mu.Unlock() 不执行 → 锁永久泄漏 → 后续 Len/Dispose/Resolve 全部阻塞；
//  2. each 间接调用 Len()/Dispose() → 非重入互斥锁自锁死锁。
//
// 这些测试用超时守护来判定死锁/锁泄漏（死锁是永久的，2s 足够且不会误判）。
func mustCompleteWithin(t *testing.T, d time.Duration, name string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("%s 未在 %v 内完成（疑似死锁/锁泄漏）", name, d)
	}
}

// ---- untyped（any 擦除）路径 ----

// each panic 后锁必须已释放，Len / Dispose 不再阻塞。
func TestAudit_ForResolveEachPanicReleasesLock(t *testing.T) {
	f := scene.NewFor(
		func() []any { panic("boom") },
		nil,
		func(any) *scene.Instance { return nil },
	)
	func() {
		defer func() { _ = recover() }()
		f.Resolve()
	}()

	mustCompleteWithin(t, 2*time.Second, "panic 后 Len", func() {
		if n := f.Len(); n != 0 {
			t.Errorf("Len=%d, want 0", n)
		}
	})
	mustCompleteWithin(t, 2*time.Second, "panic 后 Dispose", func() { f.Dispose() })
}

// each 内调用 Len 不应自锁死锁。
func TestAudit_ForResolveEachCanCallLen(t *testing.T) {
	var f *scene.For
	f = scene.NewFor(
		func() []any {
			_ = f.Len() // 修复前：Resolve 已持 f.mu，此处自锁
			return nil
		},
		nil,
		func(any) *scene.Instance { return nil },
	)
	mustCompleteWithin(t, 2*time.Second, "Resolve(each 调 Len)", func() {
		defer func() { _ = recover() }()
		f.Resolve()
	})
}

// each 内调用 Dispose 不应死锁；且 Resolve 发现期间已被销毁应丢弃本次结果返回 nil。
func TestAudit_ForResolveEachCanCallDispose(t *testing.T) {
	var f *scene.For
	called := false
	f = scene.NewFor(
		func() []any {
			if !called {
				called = true
				f.Dispose() // 修复前：Resolve 已持 f.mu，此处自锁
			}
			return []any{1, 2}
		},
		nil,
		func(any) *scene.Instance { return nil },
	)
	mustCompleteWithin(t, 2*time.Second, "Resolve(each 调 Dispose)", func() {
		defer func() { _ = recover() }()
		if got := f.Resolve(); got != nil {
			t.Errorf("each 内 Dispose 后 Resolve 应返回 nil，got %v", got)
		}
	})
}

// ---- typed（泛型零装箱）路径 ----

// typed each panic 后锁必须已释放，Dispose 不再阻塞。
func TestAudit_ForTypedResolveEachPanicReleasesLock(t *testing.T) {
	getter := scene.ForGetterOfSignalTyped(
		func() []int { panic("boom") },
		func(v int) int { return v },
		func(func() int) *scene.Instance { return nil },
	)
	f := getter().(*scene.For)
	func() {
		defer func() { _ = recover() }()
		f.Resolve()
	}()
	mustCompleteWithin(t, 2*time.Second, "typed panic 后 Dispose", func() { f.Dispose() })
}

// typed each 内调用 Dispose 不应死锁（For.Dispose 的 typed 分支也先取 f.mu）。
func TestAudit_ForTypedResolveEachCanCallDispose(t *testing.T) {
	var f *scene.For
	called := false
	getter := scene.ForGetterOfSignalTyped(
		func() []int {
			if !called {
				called = true
				f.Dispose()
			}
			return nil
		},
		func(v int) int { return v },
		func(func() int) *scene.Instance { return nil },
	)
	f = getter().(*scene.For)
	mustCompleteWithin(t, 2*time.Second, "typed Resolve(each 调 Dispose)", func() {
		defer func() { _ = recover() }()
		if got := f.Resolve(); got != nil {
			t.Errorf("typed each 内 Dispose 后 Resolve 应返回 nil，got %v", got)
		}
	})
}
