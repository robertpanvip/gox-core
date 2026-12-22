package app

import (
	"testing"
	"time"
)

// 评审 P2-#10：FaultHandler 自身 panic 必须被隔离。reportFault 多在 defer
// recover() 内被调用，handler 的二次 panic 无法被同一个 recover 捕获，会带崩
// goroutine 乃至整个进程；且一个 handler 崩溃不应阻断另一个 handler。

// 实例 handler panic 不得逃逸，也不得阻断全局 hook。
func TestAudit_ReportFaultIsolatesInstanceHandlerPanic(t *testing.T) {
	h := NewHost(WithFaultHandler(func(Fault) { panic("instance handler boom") }))

	var globalCalled bool
	SetGlobalFaultHandler(func(Fault) { globalCalled = true })
	defer SetGlobalFaultHandler(nil)

	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("reportFault 不应让实例 handler 的 panic 逃逸: %v", r)
			}
		}()
		h.reportFault(&hostWindow{backend: "test", id: 1}, "poll", "orig")
	}()
	if !globalCalled {
		t.Error("实例 handler panic 后，全局 hook 仍应被调用")
	}
}

// 全局 hook panic 不得逃逸。
func TestAudit_ReportFaultIsolatesGlobalHandlerPanic(t *testing.T) {
	h := NewHost()
	var instanceCalled bool
	h.fault = func(Fault) { instanceCalled = true }

	SetGlobalFaultHandler(func(Fault) { panic("global handler boom") })
	defer SetGlobalFaultHandler(nil)

	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("reportFault 不应让全局 hook 的 panic 逃逸: %v", r)
			}
		}()
		h.reportFault(&hostWindow{}, "poll", "orig")
	}()
	if !instanceCalled {
		t.Error("全局 hook panic 不影响实例 handler 已被调用")
	}
}

// 真实 defer 场景：reportFault 在 defer recover 内调用时，handler panic 不得
// 从该 goroutine 逃逸（逃逸即未捕获 panic，会终止整个测试进程）。用超时守护
// 正常完成；修复前该 goroutine 会崩溃，测试进程直接 fail。
func TestAudit_ReportFaultInDeferDoesNotEscape(t *testing.T) {
	h := NewHost(WithFaultHandler(func(Fault) { panic("handler boom in defer") }))
	SetGlobalFaultHandler(nil)
	defer SetGlobalFaultHandler(nil)

	done := make(chan struct{})
	go func() {
		defer close(done)
		func() {
			defer func() {
				if r := recover(); r != nil {
					h.reportFault(&hostWindow{}, "poll", r)
				}
			}()
			panic("original window panic")
		}()
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("reportFault 在 defer 内未正常返回（handler panic 疑似逃逸）")
	}
}
