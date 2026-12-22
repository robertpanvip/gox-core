package app

import (
	"fmt"
	"runtime/debug"
	"sync"
	"time"

	"github.com/robertpanvip/gox-core/runtime/loop"
)

// Host / Handle：进程级应用宿主与接入层（P4 目标态，ui-loop-p4-multiwindows.md §3-§5）。
//
// 对应 GX 接入形态（GX 编译产物落到 Use / Handle.Render / Handle.Run 三行）：
//
//	app := app.Use(rb.NewBackend())                        // gx.use(Backend)：接口注入
//	app.Render(func() any { return ui.App() }, app.WindowConfig{ // app.render(() => <App/>, {...})
//		Title: "Main Window", Width: 1200, Height: 800,
//	})
//	app.Render(func() any { return ui.Settings() }, app.WindowConfig{
//		Title: "Settings", Width: 600, Height: 400,
//	})
//	app.Run() // 唯一主循环：全部窗口退出才返回
//
// 后端可插拔模型：app 只定义 Backend 接口形状（backend.go），具体后端实现
// 它并注入 Use——唯一接入路径，不做字符串分发、没有工厂/注册表便利层，
// 核心不依赖任何具体后端。
//
// 目标态模型（三条不变量，§3）：
//   - 一个 Loop：Host 持有进程内唯一的 *loop.Queue；所有窗口的 Dispatch / RAF /
//     帧重绘任务全部汇入同一队列，串行执行，响应式核心单线程假设成立。
//   - 一个主循环：Host.Run() 是唯一阻塞循环，逐轮「Poll 事件 → DrainTurn 任务 →
//     收 ShouldClose」；窗口后端不再各自 Run()，而是实现 HostedWindow 被 Host 轮询
//     （Window.Run 退化为 no-op，不再有自驱回退路径）。
//   - 故障隔离域 = 窗口：任务 panic（窗口级 guard）与 Poll panic/错误都被 recover
//     归因上报 FaultHandler，只熔断该窗口，其余窗口继续被主循环驱动。
//
// 线程契约：Host.Run 所在 goroutine 就是 UI 线程——所有窗口的事件、任务、绘制
// 在同一线程串行执行；后台 goroutine 经 app.Dispatch 把更新投递进共享 Loop。

// Fault 是一次窗口级故障的归因记录（Host 已 recover，未向上传播）。
type Fault struct {
	WindowID  int    // Host 内的窗口序号；Host.Go 的裸故障为 0
	Backend   string // 窗口所属后端标识（Backend.Name()）
	Phase     string // "poll"（取事件）/ "task"（UI 任务）/ "close"（关闭）/ "go"（受保护 goroutine）
	Panic     any    // recover 捕获的 panic 值（nil 表示非 panic 故障，如 Poll 返回错误）
	Recovered bool   // 恒为 true：Host 已隔离，未向上传播
	Stack     string // panic 发生时的调用栈（debug.Stack；非 panic 故障为空）
	Message   string // 故障描述（如 Poll 返回的 error.Error()）
}

// 默认空闲等待：主循环无任务无事件时的轮询间隔。Loop 有任务入队时 Wake
// 会立即打断等待，因此这只影响「平台事件到达但 Loop 无任务」的感知延迟。
const defaultIdleWait = 16 * time.Millisecond

// WindowBinder 是后端可选扩展：Host 装配完一个窗口并 Render 后通知后端
// 启用增量流（rustbackend 的 BindApp 约定在 Render 之后调用）。
type WindowBinder interface {
	BindApp(app *App)
}

// IdleWaker 是窗口可选扩展（P4）：Host 把主循环空闲等待的即时打断函数注入
// 窗口。窗口的帧时钟（scheduler.LoopClock wake）经此钩子在 RequestFrame 时
// 唤醒 Host 主循环——帧调度不受 idleWait 轮询间隔量化，高刷节奏得以保持。
// 注入的函数自身非阻塞（h.wakeUp：容量 1 合并），窗口侧可在任意线程调用。
type IdleWaker interface {
	SetWakeHook(fn func())
}

// hostWindow 是 Host 管理的一个窗口条目。
type hostWindow struct {
	id      int
	backend string
	app     *App
	win     Window
}

// hostState 是 Host 的生命周期状态机（mu 保护）：active → closing → closed，
// 单向不可逆。审查 P1：原先用单个 closed bool，initBackend 在锁外执行慢速
// InitBackend 期间，Close 可能已推进收尾并把 inited 清空，Init 完成后又把
// 后端登记回去，造成「已关闭的 Host 残留一个永不 Shutdown 的后端」泄漏。
// 状态机让 initBackend 只在 active 接受、Close 置 closing 后等待在途 Init
// 完成再收尾，杜绝 Init / Shutdown 交错。
type hostState int

const (
	hostActive  hostState = iota // 接受新窗口与后端 Init
	hostClosing                  // Close 已开始：不再 Init / 开新窗，等待在途 Init 完成
	hostClosed                   // 收尾完成（窗口关闭、后端 Shutdown、Loop 停止）
)

// Host 是进程级应用宿主：持有唯一 UI Loop 与全部窗口，提供统一主循环与故障隔离。
type Host struct {
	mu       sync.Mutex
	seq      int
	windows  []*hostWindow
	fault    func(Fault)
	state    hostState        // 生命周期状态机（替代原 closed bool）
	inited   map[Backend]bool // 已 Init 的 BackendInitializer（幂等去重）
	shut     map[Backend]bool // 已 Shutdown 的后端（幂等去重）
	inits    sync.WaitGroup   // 在途 InitBackend：Close 置 closing 后 Wait 其完成
	opens    sync.WaitGroup   // 在途完整窗口创建（openEntry 全程）：Close 先 Wait 再 Shutdown
	loopq    *loop.Queue      // 唯一 UI Loop（WithLoop 可复用外部实例）
	wake     chan struct{}    // Loop.Wake → 主循环空闲等待的即时打断
	idleWait time.Duration    // 主循环空闲轮询间隔
}

// HostOption 配置 Host。
type HostOption func(*Host)

// WithFaultHandler 注册窗口故障回调（Poll/任务 panic、关闭失败归因）。
func WithFaultHandler(fn func(Fault)) HostOption {
	return func(h *Host) { h.fault = fn }
}

// 进程级全局故障钩子：供调试工具（如 inspectbridge）在不侵入 Use/NewHost
// 调用链的前提下旁路观察所有 Host 的窗口故障。默认 nil，零开销。
// 与实例级 WithFaultHandler 并存；两者都会被 reportFault 调用。
var (
	globalFaultMu   sync.RWMutex
	globalFaultHook func(Fault)
)

// SetGlobalFaultHandler 注册/注销进程级全局故障钩子（fn==nil 注销）。
// 仅调试/诊断用途，实现须非阻塞。返回值可用于 defer 注销。
func SetGlobalFaultHandler(fn func(Fault)) {
	globalFaultMu.Lock()
	globalFaultHook = fn
	globalFaultMu.Unlock()
}

// WithLoop 复用外部 UI Loop（缺省自建唯一实例）。
func WithLoop(q *loop.Queue) HostOption {
	return func(h *Host) { h.loopq = q }
}

// WithIdleWait 调整主循环空闲轮询间隔（默认 16ms）。
func WithIdleWait(d time.Duration) HostOption {
	return func(h *Host) { h.idleWait = d }
}

// NewHost 创建进程级宿主（自建唯一 UI Loop；Wake 接主循环空闲打断）。
func NewHost(opts ...HostOption) *Host {
	h := &Host{idleWait: defaultIdleWait, wake: make(chan struct{}, 1)}
	for _, o := range opts {
		o(h)
	}
	if h.loopq == nil {
		h.loopq = loop.New(loop.Config{Wake: h.wakeUp})
	}
	return h
}

// wakeUp 非阻塞唤醒主循环（Loop 首个任务入队时触发；容量 1 合并高频唤醒）。
func (h *Host) wakeUp() {
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

// Loop 返回宿主唯一的 UI Loop（诊断/高级用法：Watchdog 联动、外部任务投递）。
func (h *Host) Loop() *loop.Queue { return h.loopq }

// Go 以受保护方式在后台 goroutine 执行 fn：panic 被 recover 归因上报
// FaultHandler（Phase="go"），不会带崩进程。Go 运行时无法 recover 用户
// 自己 `go func()` 的裸 panic——需要跨 goroutine 执行时请统一走本入口。
func (h *Host) Go(fn func()) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				h.reportFault(&hostWindow{}, "go", r)
			}
		}()
		fn()
	}()
}

// OpenWindow 在 Host 下打开一个窗口并创建其独立 App。
//
// 装配顺序（评审 P0）：Open → OpenWith（建 App）→ 注入共享 Loop 投递器
// （Dispatch/RAF/帧重绘全部汇入 Host 唯一 UI Loop）。win 必须实现
// HostedWindow（P4 目标态：窗口由 Host 主循环轮询，不再自驱 Run）。
func (h *Host) OpenWindow(cfg WindowConfig, win Window) (*App, error) {
	cfg = cfg.normalize()
	entry, err := h.openEntry(cfg, nil, win)
	if err != nil {
		return nil, err
	}
	return entry.app, nil
}

// OpenBackendWindow 按 cfg.Backend 从注册表选后端并打开窗口。语义同 OpenBackend，
// 但窗口纳入 Host 管理（可多开）。注册表是接口注入之上的可选便利层。
func (h *Host) OpenBackendWindow(cfg WindowConfig) (*App, error) {
	cfg = cfg.normalize()
	b, err := backendFromRegistry(cfg.Backend)
	if err != nil {
		return nil, err
	}
	entry, err := h.openEntry(cfg, b, nil)
	if err != nil {
		return nil, err
	}
	return entry.app, nil
}

// backendFromRegistry 按注册表名查后端并包装为 Backend 接口值。
func backendFromRegistry(name string) (Backend, error) {
	if name == "" || name == "headless" {
		return nil, nil // nil Backend → openEntry 走内置 Headless
	}
	f, ok := lookupBackend(name)
	if !ok {
		return nil, fmt.Errorf("app: 未注册的 Backend %q（已注册: %v）", name, Backends())
	}
	return registryBackend{name: name, factory: f}, nil
}

// openEntry 公共装配路径：backend.NewWindow → Open → 建 App → 注入共享 Loop 投递器。
// backend 为 nil 时用内置 Headless（无头测试 / 纯逻辑验收）。
func (h *Host) openEntry(cfg WindowConfig, backend Backend, win Window) (*hostWindow, error) {
	h.mu.Lock()
	if h.state != hostActive {
		h.mu.Unlock()
		return nil, fmt.Errorf("app: Host 已关闭，拒绝新窗口")
	}
	// 审查 P1：从入口即登记「在途完整窗口创建」，覆盖 initBackend / NewWindow /
	// OpenWith / UIExecutor 注入 / 发布窗口的全部慢路径。Close 置 closing 后
	// opens.Wait() 会等到这里 Done，杜绝 Close 在窗口创建仍在进行时就 Shutdown
	// 后端并返回的交错。Add 必须在持锁且 state==active 时做，与 Close 的置
	// closing 原子化——否则 Close 可能在本 Add 之前就通过 Wait。
	h.opens.Add(1)
	defer h.opens.Done()
	// 审查 P1：后端显式声明不支持多窗口（Capabilities.MultiWindow=false）时，
	// 拒绝第二扇窗口。Rust/GPUI 后端每窗独立 EventLoop，winit 在部分平台要求
	// 创建/泵/关闭固定同一 OS Thread，多窗并发会踩线程约束；与其在运行时
	// 崩溃/UB，不如在装配期给出清晰错误。判定在锁内与窗口计数原子化，避免
	// 并发开窗绕过检查。未实现 BackendCapabilities 的后端不限制（向后兼容）。
	if len(h.windows) > 0 && !backendAllowsMultiWindow(backend) {
		h.mu.Unlock()
		name := "unknown"
		if backend != nil {
			name = backend.Name()
		}
		return nil, fmt.Errorf("app: Backend %q 声明不支持多窗口（MultiWindow=false），拒绝打开第二扇窗口", name)
	}
	h.seq++
	id := h.seq
	h.mu.Unlock()

	if backend != nil {
		if err := h.initBackend(backend); err != nil {
			return nil, err
		}
	}
	if win == nil {
		if backend == nil {
			win = &HeadlessWindow{}
		} else {
			w, werr := backend.NewWindow(cfg)
			if werr != nil {
				return nil, fmt.Errorf("app: 创建 Backend %q 窗口失败: %w", backend.Name(), werr)
			}
			if w == nil {
				return nil, fmt.Errorf("app: Backend %q 的 NewWindow 返回 nil", backend.Name())
			}
			win = w
		}
	}
	backendName := ""
	if backend != nil {
		backendName = backend.Name()
	}

	// P4 目标态硬约束：Host 管理的窗口必须可被主循环轮询。不实现 HostedWindow
	// 的后端（仍在自驱 Run）直接拒绝接入——没有静默降级路径。
	hw, ok := win.(HostedWindow)
	if !ok {
		return nil, fmt.Errorf("app: Backend %q 的窗口未实现 app.HostedWindow（P4 目标态：窗口由 Host 主循环 Poll 驱动，不再自驱 Run）", backendName)
	}
	_ = hw
	app, err := OpenWith(cfg, win)
	if err != nil {
		return nil, err
	}
	// 帧时钟唤醒注入（P4）：实现 IdleWaker 的窗口拿到主循环空闲打断函数，
	// RAF / Signal 更新的 RequestFrame 即时唤醒 Host（否则帧节奏被 idleWait
	// 量化，最高 ~62fps，高刷失效）。
	if wk, ok := win.(IdleWaker); ok {
		wk.SetWakeHook(h.wakeUp)
	}

	entry := &hostWindow{id: id, backend: backendName, app: app, win: win}

	// 审查 P1：UIExecutor 必须在窗口「发布」（加入 h.windows，可被 Windows/
	// WindowOf/Close 观察到）之前注入。旧实现先发布再注入，存在竞态窗口：
	// 后台 goroutine 在二阶段拿到已发布但尚未注入 executor 的 App，其 Dispatch
	// 走默认 InlineDispatcher，会在非 UI 线程直接 Draw。SetUIExecutor 内部
	// 会拒绝已关闭的 App（见 app.SetUIExecutor 的 closed.Load 检查）。
	app.SetUIExecutor(hostUIExecutor{h: h, w: entry})

	h.mu.Lock()
	if h.state != hostActive {
		h.mu.Unlock()
		_ = app.Close()
		return nil, fmt.Errorf("app: Host 已关闭，窗口已回收")
	}
	// 审查修复：多窗约束必须在「发布窗口」的临界区内判定，与 h.windows 计数
	// 原子化。第一次加锁（上方）的检查只是快速失败——它到本次加锁之间隔着
	// initBackend/NewWindow/OpenWith 慢路径，两个并发 openEntry 都可能看到
	// len(windows)==0 而通过。这里以最终的窗口计数为准兜底，确保声明
	// MultiWindow=false 的后端绝不会被并发开出第二扇窗口。
	if len(h.windows) > 0 && !backendAllowsMultiWindow(backend) {
		h.mu.Unlock()
		_ = app.Close()
		name := "unknown"
		if backend != nil {
			name = backend.Name()
		}
		return nil, fmt.Errorf("app: Backend %q 声明不支持多窗口（MultiWindow=false），拒绝打开第二扇窗口", name)
	}
	h.windows = append(h.windows, entry)
	h.mu.Unlock()
	return entry, nil
}

// hostUIExecutor 把 Host 共享 Loop 适配为 UIExecutor：窗口任务汇入唯一 UI Loop。
type hostUIExecutor struct {
	h *Host
	w *hostWindow
}

func (e hostUIExecutor) Post(fn func()) error {
	return e.h.postWindowTask(e.w, fn)
}

// postWindowTask 把窗口 UI 任务投递进共享 Loop，外层包窗口级 guard：
// 任务 panic 归因到该窗口并熔断（其余窗口不受影响），不污染 Loop 的
// 全局 OnTaskPanic 兜底语义（guard 先行 recover，Loop 观察不到该 panic）。
func (h *Host) postWindowTask(w *hostWindow, fn func()) error {
	return h.loopq.Post(func() {
		defer func() {
			if r := recover(); r != nil {
				h.reportFault(w, "task", r)
				_ = h.CloseWindow(w.app)
			}
		}()
		fn()
	})
}

// CloseWindow 关闭并移除一个窗口（按 App 句柄定位）。幂等；重复/未知句柄返回 nil。
// 只关这一个窗口，其它窗口不受影响（P4 不变量：故障/关闭隔离域 = 窗口）。
func (h *Host) CloseWindow(app *App) error {
	if app == nil {
		return nil
	}
	h.mu.Lock()
	idx := -1
	var target *hostWindow
	for i, w := range h.windows {
		if w.app == app {
			idx, target = i, w
			break
		}
	}
	if idx < 0 {
		h.mu.Unlock()
		return nil // 已被移除（重复 Close）或非本 Host 的窗口
	}
	h.windows = append(h.windows[:idx], h.windows[idx+1:]...)
	h.mu.Unlock()
	return target.app.Close()
}

// Windows 返回当前存活窗口的 App 快照。
func (h *Host) Windows() []*App {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]*App, 0, len(h.windows))
	for _, w := range h.windows {
		out = append(out, w.app)
	}
	return out
}

// Run 启动 Host 唯一主循环并阻塞，直到所有窗口关闭。
//
// 每轮（ui-loop-p4-multiwindows.md §5.1 的目标态节奏）：
//  1. 逐窗 Poll：非阻塞取本窗口待处理事件（panic/错误 → 归因 + 熔断该窗口）；
//  2. DrainTurn：执行共享 Loop 里的全部 UI 任务——后台 Dispatch、响应式更新
//     触发的帧重绘（dispatcher sink → drawNowErr → Present/Draw）都在这里串行完成；
//  3. 收 ShouldClose：请求关闭的窗口逐个 CloseWindow。
//
// 空闲时等待 Loop.Wake（任务入队即时打断）或 idleWait 超时（感知平台事件）。
// 全部窗口关闭（或 Host.Close）后返回 nil；本路径没有自驱窗口，不存在并行
// Run 的错误汇总语义。
func (h *Host) Run() error {
	// 统一终止路径（评审 P1）：最后一个窗口正常关闭导致 Run 返回时，也必须走
	// Close 的收尾——否则 shutdownBackends() 只在显式 Close() 里被调用，正常
	// 点关闭按钮退出的进程会漏掉 ShutdownBackend()（快捷键/托盘等资源不释放）。
	// Close 幂等（closed 早退 + inited=nil），显式 Close 与此处 defer 不会重复 Shutdown。
	defer func() { _ = h.Close() }()
	for {
		h.mu.Lock()
		wins := append([]*hostWindow(nil), h.windows...)
		h.mu.Unlock()
		if len(wins) == 0 {
			return nil
		}

		for _, w := range wins {
			h.pollWindow(w)
		}
		h.loopq.DrainTurn()
		for _, w := range wins {
			if w.win.(HostedWindow).ShouldClose() {
				_ = h.CloseWindow(w.app)
			}
		}

		select {
		case <-h.wake:
		case <-time.After(h.idleWait):
		}
	}
}

// pollWindow 取一轮窗口事件。panic 或错误都归因上报并熔断该窗口
// （CloseWindow 移除后主循环不再轮询它），其余窗口不受影响。
func (h *Host) pollWindow(w *hostWindow) {
	panicked := false
	err := func() (err error) {
		defer func() {
			if r := recover(); r != nil {
				panicked = true
				h.reportFault(w, "poll", r)
				err = fmt.Errorf("app: 窗口 %q Poll panic（已隔离）: %v", w.win.Config().Title, r)
			}
		}()
		return w.win.(HostedWindow).Poll()
	}()
	if err != nil {
		if !panicked {
			h.reportFault(w, "poll", nil)
		}
		_ = h.CloseWindow(w.app)
	}
}

// initBackend 探测后端是否实现 BackendInitializer，是则幂等 Init 一次
// （首个窗口创建前的进程级钩子：字体库预热 / 协议握手 / 全局资源）。
func (h *Host) initBackend(b Backend) error {
	ini, ok := b.(BackendInitializer)
	if !ok {
		return nil
	}
	h.mu.Lock()
	// 审查 P1：closing/closed 状态拒绝新的后端 Init。旧实现只看 closed bool，
	// InitBackend 在锁外慢速执行期间 Close 已推进收尾，Init 完成后仍登记到
	// 已清空的 inited，造成永不 Shutdown 的后端泄漏。
	if h.state != hostActive {
		h.mu.Unlock()
		return fmt.Errorf("app: Host 正在关闭，拒绝初始化后端 %q", b.Name())
	}
	if h.inited[b] {
		h.mu.Unlock()
		return nil
	}
	// 在途 Init 计数（锁内 Add）：Close 置 closing 后会 Wait(inits)，确保本
	// Init 结束才进入收尾，杜绝 InitBackend 与 ShutdownBackend 交错。
	h.inits.Add(1)
	h.mu.Unlock()
	// 审查修复：Done 用 defer 注册，确保覆盖「InitBackend + 补偿 Shutdown」的
	// 完整生命周期。旧实现在补偿 Shutdown 之前就 Done，Close 的 Wait 随即返回，
	// 可能在补偿关闭尚未执行完时就完成收尾并返回，破坏同步语义；且 InitBackend
	// 若 panic，显式 Done 会被跳过令 Wait 永久阻塞。defer 同时堵住这两个缺口。
	defer h.inits.Done()

	// 评审 P1：先执行 Init，成功后才登记。旧实现在调用前就置 inited[b]=true，
	// 一旦 InitBackend 失败，后续开窗会因 need=false 跳过重试，后端永久不可用。
	err := ini.InitBackend()

	h.mu.Lock()
	// Init 期间 Close 可能已推进到 closing/closed。此时本次 Init 的成果必须
	// 就地补偿 Shutdown，且不登记 inited——否则 Close 的 shutdownBackends
	// 看不到它，残留一个永不释放的后端。
	compensate := err == nil && h.state != hostActive
	if err == nil && h.state == hostActive {
		if h.inited == nil {
			h.inited = map[Backend]bool{}
		}
		h.inited[b] = true
	}
	h.mu.Unlock()

	// 补偿关闭放在 defer h.inits.Done() 之前：Close 的 Wait 会等到它完成。
	// 补偿路径同样隔离 Shutdown 的 panic，避免污染调用方且确保 Done 执行。
	if compensate {
		func() {
			defer func() {
				if r := recover(); r != nil {
					h.reportFault(&hostWindow{backend: b.Name()}, "init-compensate", r)
				}
			}()
			ini.ShutdownBackend()
		}()
	}
	return err
}

// shutdownBackends 对已 Init 的后端逐个 Shutdown（幂等，错误收集为日志级忽略）。
// 审查 P1：单个后端 ShutdownBackend panic 必须隔离，不能阻断其余后端与 Loop 停止。
func (h *Host) shutdownBackends() {
	h.mu.Lock()
	inited := h.inited
	h.inited = nil
	h.mu.Unlock()
	for b := range inited {
		if ini, ok := b.(BackendInitializer); ok {
			func() {
				defer func() {
					if r := recover(); r != nil {
						h.reportFault(&hostWindow{backend: b.Name()}, "close", r)
					}
				}()
				ini.ShutdownBackend()
			}()
		}
	}
}

// WindowOf 返回某窗口的 Window 实例（未知 App 返回 nil）。装配层需要调用
// 后端专属扩展（如 rustbackend 的 SetDispatcher）时用它取回并自行断言类型。
func (h *Host) WindowOf(app *App) Window {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, w := range h.windows {
		if w.app == app {
			return w.win
		}
	}
	return nil
}

// Close 关闭全部窗口、停掉 UI Loop 并拒绝后续新窗口。幂等。
func (h *Host) Close() error {
	h.mu.Lock()
	// 审查 P1：状态机替代 closed bool。只有 active → closing 的第一个调用者
	// 执行收尾；并发 Close / openEntry 看到 closing/closed 立即返回，杜绝双重
	// Shutdown 与「关闭中途又被新窗口/inited 登记穿插」。
	if h.state != hostActive {
		h.mu.Unlock()
		return nil
	}
	h.state = hostClosing
	wins := h.windows
	h.windows = nil
	h.mu.Unlock()
	// 审查 P1：无论收尾路径发生什么，状态都必须落到 closed——否则 state 永久
	// 停在 closing，后续 Close 永远早退，shutdownBackends 再无机会执行。
	defer func() {
		h.mu.Lock()
		h.state = hostClosed
		h.mu.Unlock()
	}()

	// 审查 P1：等待在途 InitBackend 完成后再收尾。否则 Init 与 Shutdown 可能
	// 交错：Close 已 shutdown 完 inited，在途 Init 又登记一个永不释放的后端。
	h.inits.Wait()
	// 审查 P1（问题9）：inits 只覆盖 InitBackend，不覆盖 NewWindow / OpenWith /
	// UIExecutor 注入等其余窗口创建慢路径。opens 覆盖 openEntry 全程——必须等它
	// 归零，才能保证 Close 返回时没有任何在途窗口创建与后端 Shutdown 交错。
	// openEntry 末尾发现 state!=closing 时会自行回收 app，不写入 h.windows，
	// 故此处 Wait 不会与下方 wins 遍历冲突（wins 已在置 closing 时快照）。
	h.opens.Wait()

	var first error
	for _, w := range wins {
		// 审查 P1：逐窗口隔离 App.Close panic。App.Close 内部会 repanic 收集到
		// 的 cleanup/teardown 异常；旧实现不隔离，第一个窗口的 panic 会跳过
		// 其余窗口关闭、shutdownBackends 与 loopq.Stop，造成资源泄漏与悬挂。
		func() {
			defer func() {
				if r := recover(); r != nil {
					h.reportFault(w, "close", r)
					if first == nil {
						first = fmt.Errorf("app: 关闭窗口 %q panic（已隔离）: %v", w.app.cfg.Title, r)
					}
				}
			}()
			if err := w.app.Close(); err != nil {
				h.reportFault(w, "close", nil)
				if first == nil {
					first = err
				}
			}
		}()
	}
	// 审查 P1：后端 Shutdown 与 Loop 停止必须执行——即便某个后端的
	// ShutdownBackend 实现 panic，也不能阻断其余后端收尾与 Loop 停止。
	h.shutdownBackends()
	_ = h.loopq.Stop() // 丢弃未执行任务（Dropped 计数）；正在执行的任务自然返回
	return first
}

// reportFault 归因上报窗口故障（无实例 handler 且无全局 hook 时忽略）。
func (h *Host) reportFault(w *hostWindow, phase string, p any) {
	globalFaultMu.RLock()
	ghook := globalFaultHook
	globalFaultMu.RUnlock()
	h.mu.Lock()
	fh := h.fault
	backend := ""
	wid := 0
	if w != nil {
		backend = w.backend
		wid = w.id
	}
	h.mu.Unlock()
	if fh == nil && ghook == nil {
		return
	}
	// 只有真正捕获 panic 才取栈（当前调用点仍在 defer 内，debug.Stack 可见触发帧）。
	var stack string
	if p != nil {
		stack = string(debug.Stack())
	}
	f := Fault{WindowID: wid, Backend: backend, Phase: phase, Panic: p, Recovered: true, Stack: stack}
	// 评审 P2-#10：handler 自身的 panic 必须隔离。reportFault 多在 defer
	// recover() 内被调用，handler 的二次 panic 无法被同一个 recover 捕获，会
	// 带崩 goroutine/进程；两个 handler 也互不阻断。各自 runFuncSafely 包裹。
	if fh != nil {
		_ = runFuncSafely(func() { fh(f) })
	}
	if ghook != nil {
		_ = runFuncSafely(func() { ghook(f) })
	}
}

// ---- 接入层：gx.use(Backend) 的 Go 落点 ----

// Handle 是绑定某个后端的窗口组句柄：每次 Render 开一扇新窗，Run 统一主循环。
// 非并发安全：Render / Run / Close 应在装配 goroutine（通常 main）串行调用。
type Handle struct {
	h       *Host
	backend Backend // nil = 内置 Headless（无头测试）
}

// Use 是 GX `gx.use(Backend)` 的 Go 落点：注入后端接口实现，返回窗口组句柄。
//
// 后端实现形状（app.Backend，见 backend.go）：
//
//	type RustBackend struct{}
//	func (RustBackend) Name() string { return "rust" }
//	func (RustBackend) NewWindow(cfg app.WindowConfig) (app.Window, error) {
//	    return NewWindow(), nil
//	}
//
// 传 nil 等价内置 headless（无头测试）。
func Use(backend Backend) *Handle {
	return &Handle{h: NewHost(), backend: backend}
}

// Host 返回底层宿主（Windows() 快照、Loop()、故障回调等高级用法）。
func (hd *Handle) Host() *Host { return hd.h }

// Render 打开一个新窗口并渲染根组件（GX: app.render(() => <App/>, cfg)）。
//
// 每次调用 = 一扇独立窗口 + 独立 App（独立场景树 / signal Runtime）。
// 若后端实现 WindowBinder（rustbackend），Render 完成后自动 BindApp 启用增量流。
func (hd *Handle) Render(build func() any, cfg WindowConfig) (*App, error) {
	cfg = cfg.normalize()
	entry, err := hd.h.openEntry(cfg, hd.backend, nil)
	if err != nil {
		return nil, err
	}
	if err := entry.app.Render(build); err != nil {
		_ = hd.h.CloseWindow(entry.app)
		return nil, fmt.Errorf("app: 渲染窗口 %q 失败: %w", cfg.Title, err)
	}
	if binder, ok := entry.win.(WindowBinder); ok {
		binder.BindApp(entry.app)
	}
	return entry.app, nil
}

// WindowOf 返回某窗口的 Window 实例（代理到 Host.WindowOf）。
func (hd *Handle) WindowOf(app *App) Window { return hd.h.WindowOf(app) }

// Run 启动唯一主循环并阻塞，直到所有窗口关闭（代理到 Host.Run）。
func (hd *Handle) Run() error { return hd.h.Run() }

// Close 关闭全部窗口（代理到 Host.Close）。
func (hd *Handle) Close() error { return hd.h.Close() }
