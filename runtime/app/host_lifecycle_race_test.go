package app

import (
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/robertpanvip/gox-core/runtime/loop"
	"github.com/robertpanvip/gox-core/runtime/signal"
)

// 审查 P1：Host 生命周期竞争与 panic 隔离回归。
//
// 覆盖三类修复：
//  1. initBackend 在途执行期间 Close：Init 完成后不得向已关闭 Host 登记
//     一个永不 Shutdown 的后端（资源泄漏）；Close 必须等待在途 Init 收尾。
//  2. UIExecutor 在窗口发布前注入：外部一旦能通过 Windows() 看到窗口，
//     其 App.Dispatch 即走共享 Loop（而不是默认 InlineDispatcher）。
//  3. Host.Close 逐窗口隔离 App.Close panic：一个窗口关闭 panic 不阻断其余
//     窗口关闭、后端 Shutdown 与 Loop 停止。

// blockingBackend 的 InitBackend 可被测试精确控制何时返回，用于制造
// "Init 在途时 Close 抢跑" 的交错。
type blockingBackend struct {
	fakeBackend
	enter   chan struct{} // InitBackend 已进入
	release chan struct{} // 放行 InitBackend 返回
	once    sync.Once
	inits   atomic.Int64
	shuts   atomic.Int64
}

func (b *blockingBackend) InitBackend() error {
	b.inits.Add(1)
	b.once.Do(func() { close(b.enter) })
	<-b.release
	return nil
}
func (b *blockingBackend) ShutdownBackend() { b.shuts.Add(1) }

func newBlockingBackend() *blockingBackend {
	return &blockingBackend{enter: make(chan struct{}), release: make(chan struct{})}
}

// TestInitBackendRaceWithClose 验证：InitBackend 在途执行时 Close 推进收尾，
// Init 完成后就地补偿 Shutdown，绝不残留一个永不释放的后端。
func TestInitBackendRaceWithClose(t *testing.T) {
	b := newBlockingBackend()
	h := NewHost()

	openErr := make(chan error, 1)
	go func() {
		_, err := h.openEntry(WindowConfig{Title: "race"}, b, &stubWindow{})
		openErr <- err
	}()

	// 等在途 Init 真正进入，再发起 Close。
	<-b.enter
	closed := make(chan error, 1)
	go func() { closed <- h.Close() }()

	// Close 应等待在途 Init 收尾后才返回（inits.Wait）。给一个稍宽的超时，
	// 若未等待，Close 会在 release 前就返回——这里用 select 区分。
	select {
	case <-closed:
		t.Fatal("Close 不应在在途 InitBackend 完成前返回")
	case <-time.After(20 * time.Millisecond):
	}

	close(b.release)
	if err := <-openErr; err == nil {
		t.Fatal("Host 在 Init 期间被关闭，开窗应失败")
	}
	if err := <-closed; err != nil {
		t.Fatalf("Close: %v", err)
	}
	if b.inits.Load() != 1 {
		t.Fatalf("InitBackend 应执行 1 次, got %d", b.inits.Load())
	}
	// 关键断言：Init 在途期间 Close 已走过 shutdownBackends，本次 Init 的
	// 成果必须就地补偿 Shutdown——恰好释放一次，不泄漏、不双重。
	if b.shuts.Load() != 1 {
		t.Fatalf("在途 Init 的后端应被补偿 Shutdown 恰好一次, got %d", b.shuts.Load())
	}
	// 关闭后的 Host 再次 openEntry 应被状态机拒绝，不触发新的 Init。
	if _, err := h.openEntry(WindowConfig{Title: "after"}, b, &stubWindow{}); err == nil {
		t.Fatal("closing/closed 状态应拒绝新窗口")
	}
	if b.inits.Load() != 1 {
		t.Fatalf("关闭后不应再触发 InitBackend, got %d", b.inits.Load())
	}
}

// TestUIExecutorInjectedBeforeWindowPublished 验证：窗口进入 Host.windows 后，
// 其 UIExecutor 已注入——App.Dispatch 投递的闭包由共享 Loop 在 DrainTurn 时
// 执行，而不是注入前默认 InlineDispatcher 的同步执行。
// 用 "DrainTurn 前未执行" 判定注入时机（InlineDispatcher 会同步执行）。
func TestUIExecutorInjectedBeforePublish(t *testing.T) {
	h := NewHost()
	w := &stubWindow{}
	entry, err := h.openEntry(WindowConfig{Title: "exec"}, nil, w)
	if err != nil {
		t.Fatal(err)
	}
	// openEntry 返回时窗口已发布，且 executor 已注入。注入的是 hostUIExecutor，
	// 它走 h.loopq.Post。这里 Dispatch 一个标记任务，验证它进入 Loop 队列
	// （未 DrainTurn 前不执行），即走的是 Loop 而非 InlineDispatcher。
	ran := false
	_ = entry.app.Dispatch(func() { ran = true })
	if ran {
		t.Fatal("UIExecutor 应在 DrainTurn 前未执行任务；同步执行说明未注入 Loop executor")
	}
	h.loopq.DrainTurn()
	if !ran {
		t.Fatal("DrainTurn 后任务应执行")
	}
	_ = h.Close()
}

// TestHostCloseIsolatesAppClosePanic 验证：一个窗口 Close panic 时，其余窗口
// 仍被关闭、后端 Shutdown 仍执行、Loop 仍停止。
func TestHostCloseIsolatesAppClosePanic(t *testing.T) {
	b := &lifecycleBackend{}
	h := NewHost()
	loopq := h.Loop()

	// 窗口 1：渲染闭包注册 panic cleanup → Close 会 repanic。
	w1 := &stubWindow{}
	a1, err := h.openEntry(WindowConfig{Title: "panic"}, b, w1)
	if err != nil {
		t.Fatal(err)
	}
	inst := stubText("panic")
	if err := a1.app.Render(func() any {
		signal.OnCleanup(func() { panic("close-boom") })
		return inst
	}); err != nil {
		t.Fatal(err)
	}
	// 窗口 2：正常窗口，验证仍被关闭。
	w2 := &stubWindow{}
	a2, err := h.openEntry(WindowConfig{Title: "normal"}, b, w2)
	if err != nil {
		t.Fatal(err)
	}
	_ = a2

	var faults []Fault
	// 通过全局钩子观测 close 故障归因。
	SetGlobalFaultHandler(func(f Fault) { faults = append(faults, f) })
	defer SetGlobalFaultHandler(nil)

	// Close 不应把窗口 panic 传播出来（已隔离），但返回首个错误非 nil。
	err = h.Close()
	if err == nil {
		t.Fatal("有窗口 Close panic 时 Close 应返回非 nil 错误")
	}

	// 其余窗口仍被关闭（panic 未阻断后续窗口）。
	if !w1.closed || !w2.closed {
		t.Fatalf("所有窗口都应被关闭（panic 已隔离）: w1=%v w2=%v", w1.closed, w2.closed)
	}
	// 后端 Shutdown 仍执行。
	if b.shutdowns != 1 {
		t.Fatalf("panic 不应阻断后端 Shutdown, got %d", b.shutdowns)
	}
	// Loop 仍停止：Stop 后 Post 返回 ErrClosed。
	if perr := loopq.Post(func() {}); !errors.Is(perr, loop.ErrClosed) {
		t.Fatalf("Loop 应已停止, Post 返回 %v", perr)
	}
	// 至少一个 close 故障被归因上报。
	found := false
	for _, f := range faults {
		if f.Phase == "close" && f.Panic != nil {
			found = true
		}
	}
	if !found {
		t.Fatalf("应上报 close panic 故障, got %+v", faults)
	}
}

// singleWindowBackend 显式声明 MultiWindow=false，模拟 Rust/GPUI 后端每窗
// 独立 EventLoop 的线程约束。
type singleWindowBackend struct{ fakeBackend }

func (singleWindowBackend) Capabilities() Capabilities { return Capabilities{MultiWindow: false} }

// multiWindowBackend 显式声明支持多窗口。
type multiWindowBackend struct{ fakeBackend }

func (multiWindowBackend) Capabilities() Capabilities { return Capabilities{MultiWindow: true} }

// TestHostRejectsSecondWindowForSingleWindowBackend 验证：MultiWindow=false 的
// 后端只接受第一扇窗口，第二扇被明确拒绝且给出能力原因；MultiWindow=true 的
// 后端不受限；未声明能力的后端兼容放行（既有测试已覆盖）。
func TestHostRejectsSecondWindowForSingleWindowBackend(t *testing.T) {
	h := Use(&singleWindowBackend{})
	if _, err := h.Render(func() any { return stubText("first") }, WindowConfig{Title: "first"}); err != nil {
		t.Fatalf("第一扇窗应成功: %v", err)
	}
	_, err := h.Render(func() any { return stubText("second") }, WindowConfig{Title: "second"})
	if err == nil {
		t.Fatal("MultiWindow=false 后端应拒绝第二扇窗")
	}
	if !strings.Contains(err.Error(), "多窗口") && !strings.Contains(err.Error(), "MultiWindow") {
		t.Fatalf("错误应说明多窗口能力原因: %v", err)
	}
	if len(h.Host().Windows()) != 1 {
		t.Fatalf("被拒的第二扇窗不应进入窗口表, got %d", len(h.Host().Windows()))
	}
	_ = h.Close()
}

func TestHostAllowsMultiWindowForCapableBackend(t *testing.T) {
	h := Use(&multiWindowBackend{})
	if _, err := h.Render(func() any { return stubText("a") }, WindowConfig{Title: "a"}); err != nil {
		t.Fatalf("第一扇窗: %v", err)
	}
	if _, err := h.Render(func() any { return stubText("b") }, WindowConfig{Title: "b"}); err != nil {
		t.Fatalf("MultiWindow=true 后端第二扇窗应成功: %v", err)
	}
	if len(h.Host().Windows()) != 2 {
		t.Fatalf("应有 2 扇窗, got %d", len(h.Host().Windows()))
	}
	_ = h.Close()
}

