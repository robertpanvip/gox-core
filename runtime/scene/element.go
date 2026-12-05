package scene

import "log"

// 本文件实现 ref 命令式逃生口的运行期侧：Element 句柄 + 宿主能力注入。
//
// 设计要点（Host 架构评审）：
//   - ref 回调拿到的是 *Element 句柄，**不是**裸 NodeID。业务只见到 DOM 风格的
//     focus() / boundingClientRect() / measure()，节点身份（整数 NodeID）留在
//     host 内部，不流向业务代码。
//   - Element 的方法走一条可选的宿主能力通道（挂在共享 changeSink 上，由 app
//     在 Render 后注入）。没有注入（纯 scene / headless）时全部安全降级为 no-op /
//     零值——后端零改动。
//   - 能力沿 sink 共享：组件子树、条件分支、keyed 列表的子实例都共用同一 sink，
//     因此任意深度节点上的 ref 句柄都能访问同一份宿主能力。

// Rect 是 ref 句柄读到的布局矩形，单位为后端坐标系（像素）。
// 它刻意是纯值类型，不含 NodeID 或节点指针——业务拿到的是一份快照。
type Rect struct {
	X, Y   float32
	Width  float32
	Height float32
}

// hostCaps 是 app 注入到场景树的宿主能力集合。所有字段为 nil 时为空实现：
// 纯 scene 用法（RenderText / 单测）与 headless 后端都不需要实现它。
type hostCaps struct {
	// focus 让指定节点获得焦点；返回是否已被后端接受（headless 返回 false）。
	focus func(NodeID) bool
	// measure 同步读取布局；ok=false 表示后端没有该节点的布局（headless / 未布局）。
	measure func(NodeID) (w, h float32, ok bool)
	// computedStyle 读后端权威计算样式（含默认值/继承/动画插值）；state 为规整后的
	// 伪状态名（"" 表示基础样式）。返回 nil 表示后端放弃、由 Element 回退到 Props。
	computedStyle func(NodeID, string) map[string]string
	// videoState 读 video 节点的实时播放状态（currentTime/duration/paused/…）。
	// ok=false 表示后端放弃该节点，Element 回退到从节点 Props 还原控制意图。
	videoState func(NodeID) (VideoState, bool)
	// audioState 读 audio 节点的实时播放状态（currentTime/duration/volume/…）。
	// ok=false 表示后端放弃该节点，AudioHandle.State 回退到从节点 Props 还原意图。
	audioState func(NodeID) (AudioState, bool)
	// downloadState 读 downloader 节点的实时下载状态（loaded/total/speed/…）。
	// ok=false 表示后端放弃该节点，DownloadHandle.State 回退零值。
	downloadState func(NodeID) (DownloadState, bool)
	// downloadctl 向后端下发下载控制命令（start/pause/resume/cancel）。
	// 由 app.DownloadController 注入；nil 时命令式控制 silent no-op。
	downloadctl func(NodeID, string) bool
}

// SetDownloadStateCap 注入下载状态读取 + 控制能力。fn 返回 ok=false 表示放弃该节点。
func (i *Instance) SetDownloadStateCap(
	state func(NodeID) (DownloadState, bool),
	ctl func(NodeID, string) bool,
) {
	if i == nil || i.changes == nil {
		return
	}
	i.changes.mu.Lock()
	i.changes.caps.downloadState = state
	i.changes.caps.downloadctl = ctl
	i.changes.mu.Unlock()
}

// SetVideoStateCap 单独注入 video 实时状态读取能力，避免改动 SetElementCaps 签名。
// fn 返回 ok=false 表示放弃该节点，VideoHandle.State 回退到 Props。传 nil 清空。
func (i *Instance) SetVideoStateCap(fn func(NodeID) (VideoState, bool)) {
	if i == nil || i.changes == nil {
		return
	}
	i.changes.mu.Lock()
	i.changes.caps.videoState = fn
	i.changes.mu.Unlock()
}

// SetAudioStateCap 单独注入 audio 实时状态读取能力，避免改动 SetElementCaps 签名。
// fn 返回 ok=false 表示放弃该节点，AudioHandle.State 回退 Props。传 nil 清空。
func (i *Instance) SetAudioStateCap(fn func(NodeID) (AudioState, bool)) {
	if i == nil || i.changes == nil {
		return
	}
	i.changes.mu.Lock()
	i.changes.caps.audioState = fn
	i.changes.mu.Unlock()
}

// SetElementCaps 由 app 在 Render 拿到实例后调用，把窗口后端能力注入整棵共享树。
// 传 nil 函数表示该项能力缺失，对应 Element 方法安全降级。
func (i *Instance) SetElementCaps(focus func(NodeID) bool, measure func(NodeID) (float32, float32, bool)) {
	if i == nil || i.changes == nil {
		return
	}
	i.changes.mu.Lock()
	// 保留可能已单独注入的计算样式能力（SetComputedStyleCap），只更新 focus/measure。
	i.changes.caps.focus = focus
	i.changes.caps.measure = measure
	i.changes.mu.Unlock()
}

// SetComputedStyleCap 单独注入计算样式能力，避免改动既有 SetElementCaps 的签名。
// fn 返回 nil 表示放弃，Element.GetComputedStyle 回退到节点 Props。传 nil 清空。
func (i *Instance) SetComputedStyleCap(fn func(NodeID, string) map[string]string) {
	if i == nil || i.changes == nil {
		return
	}
	i.changes.mu.Lock()
	i.changes.caps.computedStyle = fn
	i.changes.mu.Unlock()
}

// Element 是 ref 回调收到的命令式句柄。
//
// 它内部只保存节点身份（NodeID）与共享 sink，不向业务暴露 ID：
//   - Focus()              请求后端把焦点移到该节点；
//   - BoundingClientRect() 同步读最近一次布局矩形（无布局时返回零值）；
//   - Measure(cb)          登记异步读布局：下一帧绘制后由 app 用最新布局回填 cb；
//   - GetComputedStyle()   读计算样式快照（DOM 风格 getPropertyValue）；
//   - GetContext()         类型为 canvas 时返回命令式 2D 绘制上下文；
//   - GetVideo()           类型为 video 时返回命令式播放句柄（play/pause/seek/…）。
//   - GetDownload()        类型为 downloader 时返回命令式下载句柄（start/pause/cancel/…）。
//
// GX 侧按小写书写（el.focus() / el.boundingClientRect() / el.measure(...)），
// 由编译器的 transformExternal 还原为上述首字母大写的方法。
type Element struct {
	id    NodeID
	sink  *changeSink
	node  *Node          // 对应场景节点，供命令式写回（如 canvas context）改 Props
	owner *Instance      // 记录变更所用的实例（按节点发 ChangeSetAttr）
	ctx      *CanvasContext  // getContext 的缓存句柄，同一节点多次调用返回同一上下文
	video    *VideoHandle    // getVideo 的缓存句柄，同一节点多次调用返回同一句柄
	audio    *AudioHandle    // getAudio 的缓存句柄，同一节点多次调用返回同一句柄
	download *DownloadHandle // getDownload 的缓存句柄，同一节点多次调用返回同一句柄
	// dead 在 ref 收到 nil（Dispose）后置位，之后所有方法变 no-op。
	dead bool
}

// newElement 为一个已分配 ID 的节点构造句柄。ID==NoNode 时返回 nil——
// 编译期保证 ref 挂在真实元素节点上（clone 阶段已分配 ID），这里是防御。
// node/owner 仅内部使用，供命令式绘制写回节点 Props 与变更流；不向业务暴露。
func newElement(id NodeID, sink *changeSink, node *Node, owner *Instance) *Element {
	if id == NoNode {
		return nil
	}
	return &Element{id: id, sink: sink, node: node, owner: owner}
}

// caps 读取当前注入的宿主能力。句柄方法在事件回调里调用，此时 Render 已完成、
// 能力已注入；读操作加锁，避免与注入并发。
func (e *Element) caps() hostCaps {
	if e == nil || e.dead || e.sink == nil {
		return hostCaps{}
	}
	e.sink.mu.Lock()
	c := e.sink.caps
	e.sink.mu.Unlock()
	return c
}

// focusWarn 是「焦点请求无法落焦」时的可观测性出口。默认写 stderr；测试可替换
// 捕获。按 sink 去重（changeSink.focusWarned），每个 sink 最多警告一次。
var focusWarn = func(format string, args ...any) { log.Printf(format, args...) }

// Focus 请求后端把键盘焦点移到该节点。返回「后端此刻是否接受」——入队不算落焦，
// 故仍返回 false（保持既有返回值契约，TestRefElementCaps 不变即通过）。
//
// 关键：ref 回调在 build 期触发、早于宿主能力注入，此时 caps.focus 为 nil。
// 若直接 return false 会静默丢弃「挂载即聚焦」请求（游戏画布/搜索框/输入框/
// 命令面板都依赖它）。这里改为：能力未就绪时把请求挂到 sink 的 pendingFocus
// 队列（与 rAF 同一套时序绕过思路），由 app 在首帧 Present 后 FlushPendingFocus
// 统一补执行——那时后端 DOM 镜像与布局已就绪。
// 已销毁 / 无 sink 时仍为 no-op。
func (e *Element) Focus() bool {
	if e == nil || e.dead || e.sink == nil {
		return false
	}
	c := e.caps()
	if c.focus == nil {
		// 能力未就绪：入队等 app 注入 + 首帧绘制后补执行，不丢弃。
		e.sink.addPendingFocus(e.id)
		return false
	}
	return c.focus(e.id)
}

// FlushPendingFocus 补执行 ref 期（build 期）登记的焦点请求。由 app 在首帧
// Present/Draw 之后调用——此时后端 DOM 镜像与布局已建立，focus 能真正落焦。
// 放在 installElementCaps 末尾无效：那时镜像还是空的，Web 后端 Window.Focus
// 查 w.nodes[id] 得 nil 会 no-op（第二层时序坑）。
//
// 能力仍未注入（headless / 后端未实现 Focuser）时无法落焦：保留队列供注入后
// 重试，并按 sink 去重输出一次警告，消除静默失败。返回本次成功落焦的请求数。
func (i *Instance) FlushPendingFocus() int {
	if i == nil || i.changes == nil {
		return 0
	}
	s := i.changes
	s.mu.Lock()
	focus := s.caps.focus
	// 能力未就绪且有请求：保留队列供注入后重试（不提前消费/丢弃），
	// 首次遇到时标记一次警告，避免静默失败与刷屏。
	shouldWarn := false
	if focus == nil && len(s.pendingFocus) > 0 && !s.focusWarned {
		s.focusWarned = true
		shouldWarn = true
	}
	var batch []NodeID
	if focus != nil {
		// 能力就绪：取走整批（保持登记顺序），交给下方逐个落焦。
		batch = s.pendingFocus
		s.pendingFocus = nil
	}
	pending := len(batch)
	s.mu.Unlock()

	if focus == nil {
		// 未就绪：pending 为 0，但队列里可能还有请求——用 s 记住数量以决定是否警告。
		if shouldWarn {
			focusWarn("[gox] Element.Focus(): 后端未注入 focus 能力（headless 或未实现 Focuser），" +
				"焦点请求暂无法落焦（已保留队列，待能力注入后重试）；" +
				"参见 docs: focusing-on-mount。")
		}
		return 0
	}
	if pending == 0 {
		return 0
	}
	ok := 0
	for _, id := range batch {
		if focus(id) {
			ok++
		}
	}
	return ok
}

// readMeasured 是该节点最近一次布局尺寸的**统一数据源**：
//  1. 优先读后端回流注册表（MeasuredSize）——Skia/Rust 在 Draw 后 PublishMeasured，
//     虚拟列表自动测量那套回流数据直接成为 ref 句柄的尺寸来源，无需后端额外实现接口；
//  2. 其次走 app 注入的可选 Measurer.measure（给不接回流、愿意同步提供尺寸的后端）；
//  3. 两者都没有时 ok=false。
func (e *Element) readMeasured() (w, h float32, ok bool) {
	if e == nil || e.dead {
		return 0, 0, false
	}
	if m, exists := MeasuredSize(e.id); exists {
		return float32(m.W), float32(m.H), true
	}
	if c := e.caps(); c.measure != nil {
		return c.measure(e.id)
	}
	return 0, 0, false
}

// BoundingClientRect 同步读该节点最近一次布局矩形。后端没有该节点布局、
// 或尚未注入能力时返回零值 Rect（Width/Height 均为 0）。
// 需要「等待下一帧布局」的语义请用 Measure。
func (e *Element) BoundingClientRect() Rect {
	w, h, ok := e.readMeasured()
	if !ok {
		return Rect{}
	}
	return Rect{Width: w, Height: h}
}

// Measure 登记一次异步布局读取。app 在下一帧 Present/Draw 后调用 cb 回填
// (w, h)；后端未实现 Measurer（含 headless）时以 (0, 0) 回填，不悬挂调用方。
// cb 为 nil 时忽略。
func (e *Element) Measure(cb func(w, h float32)) {
	if cb == nil {
		return
	}
	if w, h, ok := e.readMeasured(); ok {
		cb(w, h)
		return
	}
	// 同步拿不到布局：交给宿主在帧后重试/回填。未注入宿主时直接零值回调，
	// 保证纯 scene 用法也不会让 cb 悬挂。
	if hook := e.sink.measureHook(); hook != nil {
		hook(e.id, cb)
		return
	}
	cb(0, 0)
}

// RequestAnimationFrame 登记一个下一帧回调（Web rAF 语义），返回取消句柄。
// 回调在下一帧 Draw 之前执行；回调里可继续登记形成动画循环。登记后请求宿主
// 重绘一帧，保证「下一帧」真的发生（build 期 hook 未注入时由首帧 Render 兜底）。
// 已销毁句柄返回 0。
//
// GX 小写写法：el.requestAnimationFrame(fn)
func (e *Element) RequestAnimationFrame(fn func()) RAFHandle {
	if e == nil || e.dead || fn == nil || e.sink == nil {
		return 0
	}
	h := e.sink.addRAF(fn)
	e.sink.dirty() // 请求宿主安排下一帧；纯 scene/headless 下 no-op
	return h
}

// CancelAnimationFrame 取消一个尚未开始执行的下一帧回调（按 RequestAnimationFrame
// 返回的句柄）。已执行 / 已取消 / 未知句柄为 no-op。
//
// GX 小写写法：el.cancelAnimationFrame(handle)
func (e *Element) CancelAnimationFrame(h RAFHandle) {
	if e == nil || e.dead || e.sink == nil {
		return
	}
	e.sink.cancelRAF(h)
}

// disposeRef 把句柄标记为销毁态：之后所有方法 no-op。ref(nil) 由 applyAll 的
// 插槽清理路径触发，句柄本身不需要再回传。
func (e *Element) disposeRef() {
	if e != nil {
		e.dead = true
	}
}
