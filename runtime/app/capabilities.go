package app

import (
	gxdownload "github.com/robertpanvip/gox-core/runtime/download"
	scene "github.com/robertpanvip/gox-core/runtime/scene"
)

// 本文件定义 ref Element 句柄所需的「宿主可选能力」契约：Focuser / Measurer。
//
// 两者都是**可选接口**：后端实现即获得能力，不实现则对应功能安全降级——
// Focus 变 no-op、Measure 以 (0,0) 回填。headless 与现有 Skia / Rust 后端
// 零改动即可继续工作（它们不实现这两个接口时行为完全不变）。
//
// 依赖方向：app 只声明契约并适配到 scene 的共享 sink，不 import 任何具体后端。

// Focuser 是可选的焦点能力。后端实现后，ref 句柄的 el.Focus() 会把键盘焦点
// 移到该 NodeID 对应的原生控件；未实现时 Focus() 为 no-op 并返回 false。
type Focuser interface {
	Focus(id scene.NodeID)
}

// Measurer 是可选的布局读取能力。后端在 Draw/Present 完成后应能按 NodeID
// 返回该节点最近一次布局的宽高。ok=false 表示没有该节点的布局
// （headless / 尚未布局 / 节点已销毁）。
//
// 实现是可选的：未实现的后端走 app 的零值回填（w=h=0, ok=false），
// el.BoundingClientRect() 得到零矩形，el.Measure(cb) 以 (0,0) 回调。
type Measurer interface {
	Measure(id scene.NodeID) (w, h float32, ok bool)
}

// ComputedStyler 是可选的计算样式能力。后端实现后，ref 句柄的
// el.getComputedStyle() 得以拿到该节点**真正计算后**的样式（含默认值、继承、
// 伪状态命中、动画插值——即后端绘制时实际采用的值），而不是 host 节点 Props
// 里仅有的声明值。
//
// state 为规整后的伪状态名（"" 基础样式 / "hover" / "active" / "focus" /
// "disabled"）。返回 nil 表示放弃该节点（或该状态）——Element 会回退到读取
// 节点 Props 的展平声明样式，故后端可只覆盖自己真正计算过的属性。
//
// 实现是可选的：未实现的后端（含 headless、当前 Skia/Rust）零改动，
// getComputedStyle 走 Props 回退，返回声明样式快照。
type ComputedStyler interface {
	ComputedStyle(id scene.NodeID, state string) map[string]string
}

// VideoStater 是可选的 video 实时状态读取能力。后端实现后，ref 句柄的
// el.getVideo().currentTime()/duration()/paused() 等能读到解码器的实时值；
// 未实现时 VideoHandle 从节点 Props 还原控制意图（paused/muted/loop/rate），
// 实时值（currentTime/duration/ended）返回零值——安全降级，不崩溃。
//
// ok=false 表示后端放弃该节点（无解码器 / 节点非 video），Element 回退 Props。
type VideoStater interface {
	VideoState(id scene.NodeID) (scene.VideoState, bool)
}

// AudioStater 是可选的 audio 实时状态读取能力。后端实现后，ref 句柄的
// el.getAudio().currentTime()/duration()/paused() 等能读到播放器的实时值；
// 未实现时 AudioHandle 从节点 Props 还原控制意图（paused/muted/loop/volume），
// 实时值（currentTime/duration/ended）返回零值——安全降级。
//
// ok=false 表示后端放弃该节点（无播放器 / 节点非 audio），Element 回退 Props。
type AudioStater interface {
	AudioState(id scene.NodeID) (scene.AudioState, bool)
}

// DownloadStater 是可选的下载状态读取能力。后端实现后，ref 句柄的
// el.getDownload().state()/loaded()/percent() 等能读到下载引擎的实时值。
// 未实现时 DownloadHandle 从节点 Props 还原状态意图、实时值零值——安全降级。
type DownloadStater interface {
	DownloadState(id scene.NodeID) (scene.DownloadState, bool)
}

// DownloadController 是可选的下载控制能力。后端实现后，ref 句柄的
// start()/pause()/resume()/cancel() 会真正下发到下载引擎；未实现时降级写
// Props 意图（download-action），声明式后端仍可消费。action 见 download 包常量。
// 返回 true 表示后端已接受该命令。
type DownloadController interface {
	DownloadControl(id scene.NodeID, action string) bool
}

// DownloadSinkProvider 是可选的「落盘能力」——Backend 协议层的核心扩展点。
//
// 后端实现它后，其 DownloadManager 用 NewDownloadSink 产出的 sink 代替默认
// fileSink。桌面后端不实现即走默认本地文件随机写（行为零变化）；Web 后端
// 实现它并返回 StreamSaver sink，把字节流直接写进浏览器下载器——绕开 wasm
// 沙箱无法 os.OpenFile 的限制。
//
// 工厂每次调用须产出一个全新 sink（sink 持有单次下载状态）。
type DownloadSinkProvider interface {
	NewDownloadSink() gxdownload.Sink
}

// ---- App 侧：把后端能力适配进场景树 ----

// measureReq 是一条待回填的异步布局读取请求。
type measureReq struct {
	id scene.NodeID
	cb func(w, h float32)
}

// installElementCaps 在 Render 拿到实例后调用：把窗口后端的 Focuser/Measurer
// 适配成 scene 的能力函数注入共享 sink，使任意深度节点上的 ref 句柄可用。
// 同时注入异步布局回填钩子：Element.Measure 同步读不到时登记到 a.pendingMeasures，
// 帧后由 flushMeasures 回填。
func (a *App) installElementCaps(inst *scene.Instance) {
	if inst == nil {
		return
	}
	var focus func(scene.NodeID) bool
	if _, ok := a.win.(Focuser); ok {
		focus = func(id scene.NodeID) bool {
			a.win.(Focuser).Focus(id)
			return true
		}
	}
	var measure func(scene.NodeID) (float32, float32, bool)
	if _, ok := a.win.(Measurer); ok {
		measure = func(id scene.NodeID) (float32, float32, bool) {
			return a.win.(Measurer).Measure(id)
		}
	}

	// 计算样式能力（可选）：注入后 el.getComputedStyle 优先读后端权威值。
	// 与 Focuser/Measurer 一样按窗口动态类型探测，未实现则保持 nil 走 Props 回退。
	if _, ok := a.win.(ComputedStyler); ok {
		inst.SetComputedStyleCap(func(id scene.NodeID, state string) map[string]string {
			return a.win.(ComputedStyler).ComputedStyle(id, state)
		})
	}

	// video 实时状态能力（可选）：注入后 el.getVideo() 的读方法拿到后端权威值。
	// 未实现的后端（含 headless / Web）零改动，读方法走 Props 回退。
	if vs, ok := a.win.(VideoStater); ok {
		inst.SetVideoStateCap(func(id scene.NodeID) (scene.VideoState, bool) {
			return vs.VideoState(id)
		})
	}

	// audio 实时状态能力（可选）：注入后 el.getAudio() 的读方法拿到后端权威值。
	// 未实现的后端零改动走 Props 回退——与 video 同构。
	if aus, ok := a.win.(AudioStater); ok {
		inst.SetAudioStateCap(func(id scene.NodeID) (scene.AudioState, bool) {
			return aus.AudioState(id)
		})
	}

	// download 状态+控制能力：App 统一持有 DownloadManager（纯 Go 引擎，落盘由
	// 后端可选复写），故以 manager 为权威来源注入——三端零改动即可让
	// el.getDownload().start()/state() 真正生效。
	//
	// 后端若自行实现了 DownloadStater/DownloadController（自定义下载引擎的
	// 高级场景），则优先用后端实现，App manager 退居其位；但落盘 sink 仍按
	// DownloadSinkProvider 能力注入给 App manager 供声明式启动路径使用。
	if a.downloadMgr != nil {
		// 落盘能力：后端可选实现（Web=StreamSaver，桌面=默认 fileSink）。
		if sp, ok := a.win.(DownloadSinkProvider); ok {
			a.downloadMgr.SetSinkProvider(sp)
		}
		ds := func(id scene.NodeID) (scene.DownloadState, bool) {
			return a.downloadMgr.DownloadState(id)
		}
		dc := func(id scene.NodeID, action string) bool {
			return a.downloadMgr.DownloadControl(id, action)
		}
		if st, ok := a.win.(DownloadStater); ok {
			ds = func(id scene.NodeID) (scene.DownloadState, bool) { return st.DownloadState(id) }
		}
		if ctl, ok := a.win.(DownloadController); ok {
			dc = func(id scene.NodeID, action string) bool { return ctl.DownloadControl(id, action) }
		}
		inst.SetDownloadStateCap(ds, dc)
	} else {
		// 兜底（如手工构造的 App）：仍尊重后端可选能力。
		var ds func(scene.NodeID) (scene.DownloadState, bool)
		var dc func(scene.NodeID, string) bool
		if st, ok := a.win.(DownloadStater); ok {
			ds = func(id scene.NodeID) (scene.DownloadState, bool) { return st.DownloadState(id) }
		}
		if ctl, ok := a.win.(DownloadController); ok {
			dc = func(id scene.NodeID, action string) bool { return ctl.DownloadControl(id, action) }
		}
		if ds != nil || dc != nil {
			inst.SetDownloadStateCap(ds, dc)
		}
	}

	// 异步回填钩子：Element.Measure 同步拿不到布局时把请求挂到这里。
	inst.SetMeasureHook(func(id scene.NodeID, cb func(w, h float32)) {
		if cb == nil {
			return
		}
		a.pendingMu.Lock()
		a.pendingMeasures = append(a.pendingMeasures, measureReq{id: id, cb: cb})
		a.pendingMu.Unlock()
	})

	// 需要回填钩子时把 focus/measure 一起注入；没有 Measurer 时 measure 仍注入
	// （返回 ok=false），Element.BoundingClientRect 得到零矩形——语义一致。
	inst.SetElementCaps(focus, measure)

	// 命令式写回（CanvasContext / el.requestAnimationFrame）的重绘请求通道。
	inst.SetDirtyHook(a.requestCAPaintDirty)
}

// ---- RAF（requestAnimationFrame）帧调度 ----

// drainRAF 在帧首执行所有已登记的「下一帧」回调。放在 Present/Draw 之前，
// 于是回调里 ctx.fillRect / el.requestAnimationFrame 的效果本帧即可见。
//
// inRAF 置位期间抑制回调内部的重绘请求（见 requestCAPaintDirty）：本帧 Drain
// 后紧接着就 Present，写回已包含在本次绘制里，无需再派发一帧——这也避免在
// drawNowErr 持 commit gate 时因同步派发而递归重入。
func (a *App) drainRAF(inst *scene.Instance) {
	if inst == nil {
		return
	}
	// 上一帧的预约已被本次绘制消费，释放去抖标志，使帧末能为下一帧重新预约。
	// 必须在 drain 回调之前清：InlineDispatcher 下 RequestFrame 同步完成整帧，
	// 帧末 scheduleRAFNext 就在同一调用栈内，标志此时须为 false。
	a.rafPending.Store(false)
	a.inRAF.Store(true)
	inst.DrainRAF(func(fn func()) {
		// 单个回调 panic 不拖垮整帧（与浏览器 rAF 语义一致）。
		defer func() { _ = recover() }()
		fn()
	})
	a.inRAF.Store(false)
}

// scheduleRAFNext 在帧末检查回调是否登记了下一帧，有则预约一帧。
// 用 goroutine 异步派发：此时仍在 drawNowErr 的 commit gate 内，同步派发会让
// InlineDispatcher 立即重入 drawNowErr；异步则等本帧解锁后再画下一帧。
// rafPending 去抖，防止事件里高频登记 RAF 导致帧堆积。
func (a *App) scheduleRAFNext(inst *scene.Instance) {
	if inst == nil || a.closed.Load() || !inst.HasRAF() {
		return
	}
	if !a.rafPending.CompareAndSwap(false, true) {
		return
	}
	// FrameClock 模式下 RequestFrame 只是标脏+预约（非阻塞、不重入 commit gate），
	// 无需 goroutine 隔离；老路径保持 goroutine 异步派发（Inline 同步会重入）。
	if a.frameSched != nil {
		a.rafPending.Store(false)
		a.requestDrawFrame()
		return
	}
	go func() {
		if a.closed.Load() {
			a.rafPending.Store(false)
			return
		}
		a.dispatcher.RequestFrame()
	}()
}

// requestCAPaintDirty 是命令式写回（ctx.fillRect / el.requestAnimationFrame）
// 触发的重绘请求（注入到 sink 的 onDirty）。drain 期间抑制：本帧会画出写回结果。
func (a *App) requestCAPaintDirty() {
	if a.closed.Load() || a.inRAF.Load() {
		return
	}
	a.requestDrawFrame()
}

// flushMeasures 在一帧 Present/Draw 成功后调用：把挂起的异步布局读取用最新
// 布局回填。后端实现 Measurer 且能给出布局时用真实值；否则（含 headless、
// 节点尚未布局）以 (0,0) 回填，保证回调不悬挂。回调在锁外执行——用户代码
// 可能写 signal 触发新的 effect，持 pendingMu 会造成重入死锁。
func (a *App) flushMeasures() {
	a.pendingMu.Lock()
	reqs := a.pendingMeasures
	a.pendingMeasures = nil
	a.pendingMu.Unlock()
	if len(reqs) == 0 {
		return
	}
	var m Measurer
	if mm, ok := a.win.(Measurer); ok {
		m = mm
	}
	for _, r := range reqs {
		// 优先读后端回流注册表（Draw 里已 PublishMeasured），其次可选 Measurer，
		// 都没有则 (0,0)——headless 与未接回流的后端零改动。
		var w, h float32
		if measured, exists := scene.MeasuredSize(r.id); exists {
			w, h = float32(measured.W), float32(measured.H)
		} else if m != nil {
			mw, mh, ok := m.Measure(r.id)
			if ok {
				w, h = mw, mh
			}
		}
		r.cb(w, h)
	}
}

// Measure 登记一次异步布局读取：下一帧 Present/Draw 后用最新布局回调 cb。
// 这是 App 级的公开 API，供不用 ref 句柄、只知道 NodeID 的高级调用方使用
// （如组件内部想读某个子节点尺寸）。cb 为 nil 时忽略。
func (a *App) Measure(id scene.NodeID, cb func(w, h float32)) {
	if a == nil || cb == nil {
		return
	}
	a.pendingMu.Lock()
	a.pendingMeasures = append(a.pendingMeasures, measureReq{id: id, cb: cb})
	a.pendingMu.Unlock()
}

// RequestAnimationFrame 登记一个下一帧回调（Web rAF 语义），App 级入口，
// 返回取消句柄。等价于在任意拿得到 Element 的地方调 el.requestAnimationFrame
// ——队列挂在场景树的共享 sink 上，回调在下一帧 Draw 之前执行，可再次登记
// 形成动画循环。用 CancelAnimationFrame 取消尚未开始执行的回调。
// Render 之前（inst 为 nil）返回 0。
func (a *App) RequestAnimationFrame(fn func()) scene.RAFHandle {
	if a == nil || fn == nil || a.inst == nil {
		return 0
	}
	return a.inst.RequestAnimationFrame(fn)
}

// CancelAnimationFrame 取消一个尚未开始执行的下一帧回调（App 级入口）。
// 句柄来自本 App 的 RequestAnimationFrame 或 el.requestAnimationFrame。
// 已执行 / 已取消 / 未知句柄均为 no-op。
func (a *App) CancelAnimationFrame(h scene.RAFHandle) {
	if a == nil || a.inst == nil {
		return
	}
	a.inst.CancelAnimationFrame(h)
}
