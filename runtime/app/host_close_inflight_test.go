package app

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// 本文件复现全仓库审查第一轮问题9：Host.Close 只等待在途 InitBackend，
// 不等待完整窗口创建流程。NewWindow/OpenWith/UIExecutor 注入都在锁外执行，
// Close 可能在这些步骤仍在进行时就完成后端 Shutdown 并返回。

// slowNewWindowBackend 的 NewWindow 可被测试精确阻塞，制造"窗口创建在途时 Close 抢跑"。
type slowNewWindowBackend struct {
	fakeBackend
	enter   chan struct{}
	release chan struct{}
	once    sync.Once
	shuts   atomic.Int64
}

// 实现 BackendInitializer 以便在 Close 时观察 Shutdown 是否已发生。
func (b *slowNewWindowBackend) InitBackend() error { return nil }
func (b *slowNewWindowBackend) ShutdownBackend()   { b.shuts.Add(1) }

func (b *slowNewWindowBackend) NewWindow(cfg WindowConfig) (Window, error) {
	b.once.Do(func() { close(b.enter) })
	<-b.release
	return &stubWindow{}, nil
}

func newSlowNewWindowBackend() *slowNewWindowBackend {
	return &slowNewWindowBackend{enter: make(chan struct{}), release: make(chan struct{})}
}

// TestAudit_CloseWaitsInFlightWindowCreation 验证：窗口创建（NewWindow 在途）期间
// Close 必须等待该流程结束才返回并 Shutdown 后端，不能让 Shutdown/Close 与创建交错。
func TestAudit_CloseWaitsInFlightWindowCreation(t *testing.T) {
	b := newSlowNewWindowBackend()
	h := NewHost()

	openErr := make(chan error, 1)
	go func() {
		_, err := h.openEntry(WindowConfig{Title: "inflight"}, b, nil)
		openErr <- err
	}()

	// 等 NewWindow 真正进入（窗口创建在途）。
	<-b.enter
	closed := make(chan error, 1)
	go func() { closed <- h.Close() }()

	// Close 不应在 NewWindow 放行前返回。
	select {
	case <-closed:
		t.Fatal("Close 不应在在途窗口创建完成前返回")
	case <-time.After(30 * time.Millisecond):
	}

	// 放行 NewWindow，openEntry 收尾（会因 state!=active 回收 app 并报错）。
	close(b.release)
	if err := <-openErr; err == nil {
		t.Fatal("Host 在窗口创建期间被关闭，开窗应失败")
	}
	if err := <-closed; err != nil {
		t.Fatalf("Close: %v", err)
	}
	if b.shuts.Load() != 1 {
		t.Fatalf("后端应被 Shutdown 恰好一次, got %d", b.shuts.Load())
	}
}
