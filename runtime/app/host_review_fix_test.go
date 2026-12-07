package app

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// 代码审查修复回归：
//  1. 多窗能力检查 TOCTOU —— 并发 openEntry 不得绕过 MultiWindow=false。
//  2. 补偿式 ShutdownBackend 纳入 inits.Wait —— Close 返回前补偿关闭必须完成。

// gatedBackend 的 NewWindow 可被测试精确阻塞，用于把两个并发 openEntry
// 都推进到「已通过第一次多窗检查、尚未第二次加锁发布」的窗口内。
type gatedBackend struct {
	fakeBackend
	enter   chan struct{}
	release chan struct{}
	once    sync.Once
}

func (b *gatedBackend) Capabilities() Capabilities { return Capabilities{MultiWindow: false} }

func (b *gatedBackend) NewWindow(cfg WindowConfig) (Window, error) {
	b.once.Do(func() { close(b.enter) })
	<-b.release
	return &stubWindow{}, nil
}

func newGatedBackend() *gatedBackend {
	return &gatedBackend{enter: make(chan struct{}), release: make(chan struct{})}
}

// TestConcurrentOpenRespectsSingleWindow 验证：即使两个并发 openEntry 都越过了
// 第一次多窗检查（都看到 len(windows)==0），发布窗口时的第二次加锁判定仍只放行
// 一扇。回退「第二次加锁内的多窗判定」后，本测试会观察到 2 扇窗口而失败。
func TestConcurrentOpenRespectsSingleWindow(t *testing.T) {
	b := newGatedBackend()
	h := NewHost()

	results := make(chan error, 2)
	open := func(title string) {
		_, err := h.openEntry(WindowConfig{Title: title}, b, nil)
		results <- err
	}
	go open("A")
	go open("B")

	// 等至少一个 goroutine 进入 NewWindow（即已越过第一次检查、在锁外慢路径）。
	<-b.enter
	// 给第二个 goroutine 一点时间也越过第一次检查（它同样会进入 NewWindow 并阻塞）。
	time.Sleep(10 * time.Millisecond)
	close(b.release)

	var ok, rejected int
	for i := 0; i < 2; i++ {
		if err := <-results; err == nil {
			ok++
		} else {
			rejected++
		}
	}
	if ok != 1 || rejected != 1 {
		t.Fatalf("并发开窗应恰好成功 1 扇、拒绝 1 扇, got ok=%d rejected=%d", ok, rejected)
	}
	if n := len(h.Windows()); n != 1 {
		t.Fatalf("窗口表应只有 1 扇窗, got %d", n)
	}
	_ = h.Close()
}

// compensatingBackend 的补偿 Shutdown 可被阻塞，用于制造
// 「Init 在途 + Close 抢跑 + 补偿 Shutdown 尚未完成」的时序。
type compensatingBackend struct {
	fakeBackend
	enter       chan struct{} // InitBackend 已进入
	release     chan struct{} // 放行 InitBackend 返回
	shutEnter   chan struct{} // 补偿 Shutdown 已进入
	shutRelease chan struct{} // 放行补偿 Shutdown 返回
	initOnce    sync.Once
	shutOnce    sync.Once
	shuts       atomic.Int64
}

func (b *compensatingBackend) InitBackend() error {
	b.initOnce.Do(func() { close(b.enter) })
	<-b.release
	return nil
}

func (b *compensatingBackend) ShutdownBackend() {
	b.shuts.Add(1)
	b.shutOnce.Do(func() { close(b.shutEnter) })
	<-b.shutRelease
}

func newCompensatingBackend() *compensatingBackend {
	return &compensatingBackend{
		enter:       make(chan struct{}),
		release:     make(chan struct{}),
		shutEnter:   make(chan struct{}),
		shutRelease: make(chan struct{}),
	}
}

// TestCloseWaitsForCompensatingShutdown 验证：InitBackend 在途期间 Close 抢跑时，
// 本次 Init 成果的补偿 Shutdown 必须完成，Close 才返回。
// 回退「defer Done 置于补偿 Shutdown 之后」后，Close 会在 shutRelease 前返回，
// 本测试的 select 会捕获到提前返回而失败。
func TestCloseWaitsForCompensatingShutdown(t *testing.T) {
	b := newCompensatingBackend()
	h := NewHost()

	openErr := make(chan error, 1)
	go func() {
		_, err := h.openEntry(WindowConfig{Title: "race"}, b, &stubWindow{})
		openErr <- err
	}()

	<-b.enter // Init 已进入并阻塞
	closed := make(chan error, 1)
	go func() { closed <- h.Close() }()

	// 等 Close 把 state 推进到 closing 并阻塞在 inits.Wait（Init 仍阻塞）。
	// 确保放行 Init 时 state 已是 closing，补偿分支必然触发。
	select {
	case <-closed:
		t.Fatal("Close 不应在在途 Init 完成前返回")
	case <-time.After(20 * time.Millisecond):
	}

	// 放行 Init 返回；随后补偿 Shutdown 会进入并阻塞在 shutRelease。
	close(b.release)
	<-b.shutEnter

	// 补偿 Shutdown 尚未放行时，Close 不得返回。
	select {
	case <-closed:
		t.Fatal("Close 不应在补偿 Shutdown 完成前返回")
	case <-time.After(20 * time.Millisecond):
	}

	// 放行补偿 Shutdown，Close 应随即返回。
	close(b.shutRelease)
	select {
	case err := <-closed:
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("补偿 Shutdown 完成后 Close 应及时返回")
	}
	if err := <-openErr; err == nil {
		t.Fatal("Host 在 Init 期间被关闭，开窗应失败")
	}
	if b.shuts.Load() != 1 {
		t.Fatalf("补偿 Shutdown 应恰好 1 次, got %d", b.shuts.Load())
	}
}
