//go:build gxthreadcheck

// gxthreadcheck 构建：启用响应式系统的 UI 线程亲和守卫。
//
// 它只在「触碰共享响应式状态」的结构变更点检查（写信号、重建依赖、标脏、
// 销毁节点、带观察者的依赖登记读取），不在无观察者的纯读热路径上抓栈——
// 即便如此，本文件整体只在 -tags gxthreadcheck 下参与构建，默认发布构建
// 连调用都被内联消除。
//
// 违规处理是「报告 + 继续」，不 panic：后台野写生产环境本就罕见，调试构建
// 的目的是把偶发的 fatal error: concurrent map writes 提前变成可读的栈报告。
package signal

import (
	"fmt"
	"os"
	"runtime/debug"
	"sync"
	"sync/atomic"
)

var (
	guardUIGoid atomic.Uint64 // 绑定的 UI goroutine id；0 = 未绑定（守卫静默）

	hookMu sync.RWMutex
	hook   ThreadViolationHook

	// 去重：同一 (goid, op) 只报一次，避免后台 ticker 每 530ms 刷屏。
	reportedMu sync.Mutex
	reported   = map[uint64]map[string]struct{}{}
)

// BindUIThread 把当前 goroutine 登记为唯一合法的 UI 线程。由宿主在启动
// 事件循环前调用（app.SetUIExecutor 会自动调用）。
//
// 同一 goroutine 重复绑定（同 Host 多窗口各自 SetUIExecutor）是合法的，静默。
// 不同 goroutine 绑定（多 Host 分别在不同 goroutine 启动，各自持有独立的
// signal.Runtime）会破坏「一个 UI Loop」的响应式约束：observers/ownerStack
// 等共享状态被并行读写。此时发一条 ui.bind.multiple 诊断（评审 P2-B）。
// 为兼容既有语义仍更新 guardUIGoid（以最后为准），但诊断让违规可见。
func BindUIThread() {
	g := goid()
	prev := guardUIGoid.Swap(g)
	if prev != 0 && prev != g {
		reportMultiUIThread(prev, g)
	}
}

// reportMultiUIThread 报告「检测到多个 UI 线程绑定」诊断（去重、复用 hook）。
func reportMultiUIThread(prev, cur uint64) {
	reportedMu.Lock()
	ops := reported[cur]
	if ops == nil {
		ops = map[string]struct{}{}
		reported[cur] = ops
	}
	const op = "ui.bind.multiple"
	if _, seen := ops[op]; seen {
		reportedMu.Unlock()
		return
	}
	ops[op] = struct{}{}
	reportedMu.Unlock()

	v := ThreadViolation{
		Op:     op,
		Goid:   cur,
		UIGoid: prev,
		Stack:  string(debug.Stack()),
	}
	v.Message = fmt.Sprintf(
		"gx/signal: 检测到多个 UI 线程（%d 与 %d）分别绑定——响应式系统支持一个 UI Loop；多 Host 并行更新会竞争 observers/ownerStack 全局状态",
		prev, cur,
	)
	fmt.Fprintln(os.Stderr, v.Message)

	hookMu.RLock()
	h := hook
	hookMu.RUnlock()
	if h != nil {
		h(v)
	}
}

// SetThreadViolationHook 注册违规回调，返回幂等注销函数。nil 表示注销。
func SetThreadViolationHook(fn ThreadViolationHook) func() {
	hookMu.Lock()
	hook = fn
	hookMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			hookMu.Lock()
			hook = nil
			hookMu.Unlock()
		})
	}
}

// ThreadGuardEnabled 报告守卫是否启用。
func ThreadGuardEnabled() bool { return true }

// checkUIThread 校验当前 goroutine 是否为绑定的 UI 线程。
func checkUIThread(op string) {
	want := guardUIGoid.Load()
	if want == 0 {
		return // 未绑定：headless / 纯测试，无从判断，静默
	}
	got := goid()
	if got == want {
		return
	}
	// 去重后再抓栈（抓栈昂贵，重复违规只报一次）
	reportedMu.Lock()
	ops := reported[got]
	if ops == nil {
		ops = map[string]struct{}{}
		reported[got] = ops
	}
	if _, seen := ops[op]; seen {
		reportedMu.Unlock()
		return
	}
	ops[op] = struct{}{}
	reportedMu.Unlock()

	v := ThreadViolation{
		Op:     op,
		Goid:   got,
		UIGoid: want,
		Stack:  string(debug.Stack()),
	}
	v.Message = fmt.Sprintf(
		"gx/signal: 后台 goroutine %d 触碰响应式系统(%s)，UI 线程为 %d；请经 Runtime.Dispatch/Signal.safe 投递",
		got, op, want,
	)
	fmt.Fprintln(os.Stderr, v.Message)
	fmt.Fprintln(os.Stderr, v.Stack)

	hookMu.RLock()
	h := hook
	hookMu.RUnlock()
	if h != nil {
		h(v)
	}
}
