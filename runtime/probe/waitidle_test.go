package probe

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// 稳定两轮后立即返回。
func TestWaitIdleStable(t *testing.T) {
	var n int32
	p := func() IdleState {
		atomic.AddInt32(&n, 1)
		return IdleState{Version: 7, Pending: 0}
	}
	err := WaitIdle(p, WaitIdleConfig{Timeout: time.Second, QuietRounds: 2, Interval: time.Millisecond})
	if err != nil {
		t.Fatalf("期望稳定，实际: %v", err)
	}
	if got := atomic.LoadInt32(&n); got < 2 {
		t.Fatalf("采样次数=%d，少于 QuietRounds=2", got)
	}
}

// Pending>0 持续存在时必须超时，且错误里带出未完成项。
func TestWaitIdlePendingTimeout(t *testing.T) {
	p := func() IdleState {
		return IdleState{Version: 3, Pending: 1, Unfinished: []string{"effect#12", "timer#5"}}
	}
	err := WaitIdle(p, WaitIdleConfig{Timeout: 30 * time.Millisecond, QuietRounds: 2, Interval: 2 * time.Millisecond})
	if err == nil {
		t.Fatal("Pending 持续>0 却返回了成功（空 WaitIdle 假通过）")
	}
	var wie *WaitIdleError
	if !errors.As(err, &wie) {
		t.Fatalf("期望 *WaitIdleError，实际 %T: %v", err, err)
	}
	if !strings.Contains(err.Error(), "effect#12") || !strings.Contains(err.Error(), "timer#5") {
		t.Fatalf("超时错误未带出未完成项: %v", err)
	}
}

// 版本持续变化不应误判稳定。
func TestWaitIdleVersionChanging(t *testing.T) {
	var v uint64
	p := func() IdleState {
		return IdleState{Version: atomic.AddUint64(&v, 1), Pending: 0}
	}
	err := WaitIdle(p, WaitIdleConfig{Timeout: 30 * time.Millisecond, QuietRounds: 3, Interval: 2 * time.Millisecond})
	if err == nil {
		t.Fatal("版本持续变化却判定稳定")
	}
}

// 探针报错立即终止。
func TestWaitIdleProbeError(t *testing.T) {
	p := func() IdleState { return IdleState{Err: errors.New("backend closed")} }
	err := WaitIdle(p, WaitIdleConfig{Timeout: time.Second, Interval: time.Millisecond})
	if err == nil || !strings.Contains(err.Error(), "backend closed") {
		t.Fatalf("期望探针错误，实际: %v", err)
	}
}

// 并发调用不串扰：一个卡在 pending，一个稳定返回。
func TestWaitIdleConcurrentNoCrosstalk(t *testing.T) {
	stable := func() IdleState { return IdleState{Version: 1} }
	pending := func() IdleState { return IdleState{Version: 1, Pending: 1} }
	done := make(chan error, 1)
	go func() {
		done <- WaitIdle(stable, WaitIdleConfig{Timeout: 500 * time.Millisecond, QuietRounds: 2, Interval: time.Millisecond})
	}()
	errPending := WaitIdle(pending, WaitIdleConfig{Timeout: 20 * time.Millisecond, QuietRounds: 2, Interval: 2 * time.Millisecond})
	if errPending == nil {
		t.Fatal("pending 探针误判稳定")
	}
	if errStable := <-done; errStable != nil {
		t.Fatalf("stable 探针被并发串扰: %v", errStable)
	}
}
