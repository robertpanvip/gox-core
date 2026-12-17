package app

import (
	"testing"
)

// 保存并清空全局 hook，测试结束还原，避免污染同包其他测试。
func withFreshHooks(t *testing.T) {
	t.Helper()
	closeHookMu.Lock()
	saved := closeHooks
	closeHooks = nil
	closeHookMu.Unlock()
	t.Cleanup(func() {
		closeHookMu.Lock()
		closeHooks = saved
		closeHookMu.Unlock()
	})
}

// TestRunCloseHooks_AllRun 验证所有注册的 hook 都会被执行（顺序无关）。
func TestRunCloseHooks_AllRun(t *testing.T) {
	withFreshHooks(t)
	var a, b bool
	RegisterCloseHook(func() { a = true })
	RegisterCloseHook(func() { b = true })

	caught := runCloseHooks()
	if len(caught) != 0 {
		t.Fatalf("正常 hook 不应产生 panic, got %d", len(caught))
	}
	if !a || !b {
		t.Fatalf("所有 hook 都应执行, a=%v b=%v", a, b)
	}
}

// TestRunCloseHooks_PanicIsolated 验证某个 hook panic 不阻断后续 hook，
// 且 panic 被收集上报——与 App.Close 四阶段异常隔离语义一致。
func TestRunCloseHooks_PanicIsolated(t *testing.T) {
	withFreshHooks(t)
	var after bool
	RegisterCloseHook(func() { panic("hook-boom") })
	RegisterCloseHook(func() { after = true })

	caught := runCloseHooks()
	if !after {
		t.Fatal("panic hook 之后的 hook 必须仍执行")
	}
	if len(caught) != 1 {
		t.Fatalf("应收集 1 个 panic, got %d", len(caught))
	}
	if s, ok := caught[0].(string); !ok || s != "hook-boom" {
		t.Fatalf("panic 应原样收集, got %T: %v", caught[0], caught[0])
	}
}

// TestRegisterCloseHook_NilIgnored 验证 nil hook 被忽略，不产生后续 panic。
func TestRegisterCloseHook_NilIgnored(t *testing.T) {
	withFreshHooks(t)
	RegisterCloseHook(nil)
	if caught := runCloseHooks(); len(caught) != 0 {
		t.Fatalf("nil hook 不应被注册, got %d", len(caught))
	}
}
