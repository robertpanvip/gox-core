package app

import (
	"sync"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
	gxdownload "github.com/robertpanvip/gox-core/runtime/download"
)

// DownloadManager 是宿主侧的下载任务管理器：按 NodeID 管理下载 Task，
// 实现 app.DownloadStater / app.DownloadController，三端共用。
//
// 下载引擎是纯 Go 的（runtime/download）。落盘走可注入的 download.Sink 协议：
// 默认 fileSink 用 os.WriteAt 随机写 + 断点续传（桌面/headless 零改动）；
// Web 后端注入 StreamSaver sink，把字节流直接写进浏览器下载器。这一点与
// video 不同（video 需各后端渲染帧/读解码器状态）——落盘由后端可选复写。
//
// 事件回投：构造时注入 dispatch 回调，宿主用它把进度/状态/错误交到 UI 线程
// 并派发到对应节点 handler（通常 findNodeByID + DispatchBubble + SetData）。
// dispatch 为 nil 时事件不回投，但状态查询/控制仍可用。
type DownloadManager struct {
	mu       sync.RWMutex
	tasks    map[scene.NodeID]*gxdownload.Task
	opts     map[scene.NodeID]gxdownload.Options
	lastProgress map[scene.NodeID]gxdownload.Progress // 最近一次进度快照，供 State 派生字段
	dispatch func(scene.NodeID, string, map[string]any) // nodeID, eventName, data
	sinkFactory func() gxdownload.Sink                  // 落盘 sink 工厂；nil 用默认 fileSink
}

// NewDownloadManager 创建管理器。dispatch 可为 nil。
func NewDownloadManager(dispatch func(scene.NodeID, string, map[string]any)) *DownloadManager {
	return &DownloadManager{
		tasks:    make(map[scene.NodeID]*gxdownload.Task),
		opts:     make(map[scene.NodeID]gxdownload.Options),
		lastProgress: make(map[scene.NodeID]gxdownload.Progress),
		dispatch: dispatch,
	}
}

// SetSinkFactory 设置落盘 sink 工厂，之后启动的任务都用它创建 sink。
// 传 nil 恢复默认 fileSink（本地文件随机写 + 断点续传）。
// 用于后端可选复写落盘：Web 端注入 StreamSaver sink。
func (m *DownloadManager) SetSinkFactory(fn func() gxdownload.Sink) {
	m.mu.Lock()
	m.sinkFactory = fn
	m.mu.Unlock()
}

// SetSinkProvider 从后端可选能力注入落盘工厂（便捷封装，见 app.DownloadSinkProvider）。
func (m *DownloadManager) SetSinkProvider(p DownloadSinkProvider) {
	if p == nil {
		m.SetSinkFactory(nil)
		return
	}
	m.SetSinkFactory(p.NewDownloadSink)
}

// SetDispatcher 设置/替换事件回投函数（宿主可后装）。
func (m *DownloadManager) SetDispatcher(fn func(scene.NodeID, string, map[string]any)) {
	m.mu.Lock()
	m.dispatch = fn
	m.mu.Unlock()
}

// Configure 登记/更新某节点的下载参数（src/dest/threads/header）。启动前调用。
func (m *DownloadManager) Configure(id scene.NodeID, opts gxdownload.Options) {
	m.mu.Lock()
	m.opts[id] = opts
	m.mu.Unlock()
}

// --- 实现 app.DownloadStater ---

// DownloadState 实现 DownloadStater，返回该节点下载任务的实时状态快照。
func (m *DownloadManager) DownloadState(id scene.NodeID) (scene.DownloadState, bool) {
	m.mu.RLock()
	t := m.tasks[id]
	m.mu.RUnlock()
	if t == nil {
		return scene.DownloadState{}, false
	}
	st, loaded, total := t.State()
	err := t.Err()
	ds := scene.DownloadState{State: st, Loaded: loaded, Total: total}
	// 速度/百分比由最近一次进度事件快照补充（Task.State 不含这些实时派生值）。
	m.mu.RLock()
	last := m.lastProgress[id]
	m.mu.RUnlock()
	ds.Speed = last.Speed
	ds.Percent = last.Percent
	ds.Threads = last.Threads
	if err != nil {
		ds.ErrorMsg = err.Error()
	}
	return ds, true
}

// --- 实现 app.DownloadController ---

// DownloadControl 实现 DownloadController，真正启动/暂停/恢复/取消下载。
func (m *DownloadManager) DownloadControl(id scene.NodeID, action string) bool {
	switch action {
	case gxdownload.ActionStart:
		return m.start(id)
	case gxdownload.ActionPause:
		m.mu.RLock()
		t := m.tasks[id]
		m.mu.RUnlock()
		if t == nil {
			return false
		}
		t.Pause()
		return true
	case gxdownload.ActionResume:
		m.mu.RLock()
		t := m.tasks[id]
		m.mu.RUnlock()
		if t == nil {
			return false
		}
		t.Resume()
		return true
	case gxdownload.ActionCancel:
		m.mu.RLock()
		t := m.tasks[id]
		m.mu.RUnlock()
		if t == nil {
			return false
		}
		t.Cancel()
		return true
	}
	return false
}

// start 创建或复用任务并启动。参数来自 Configure 或 CreateOptions。
func (m *DownloadManager) start(id scene.NodeID) bool {
	m.mu.Lock()
	opts, ok := m.opts[id]
	if !ok {
		m.mu.Unlock()
		return false
	}
	t := m.tasks[id]
	if t == nil {
		// 注入进度/状态/错误回调：经 dispatch 回投到 UI 线程与节点 handler。
		base := opts
		base.SinkFactory = m.sinkFactory // 后端可选落盘；nil 用默认 fileSink
		base.OnProgress = func(p gxdownload.Progress) {
			m.mu.Lock()
			m.lastProgress[id] = p
			m.mu.Unlock()
			m.emit(id, "onDownloadProgress", map[string]any{
				scene.EventFieldLoaded:  float64(p.Loaded),
				scene.EventFieldTotal:   float64(p.Total),
				scene.EventFieldSpeed:   p.Speed,
				scene.EventFieldPercent: p.Percent,
			})
		}
		base.OnState = func(s string) {
			m.emit(id, "onDownloadState", map[string]any{"state": s})
		}
		base.OnError = func(err error) {
			m.emit(id, "onDownloadError", map[string]any{
				scene.EventFieldError: err.Error(),
			})
		}
		t = gxdownload.NewTask(base)
		m.tasks[id] = t
	}
	m.mu.Unlock()
	t.Start()
	return true
}

// emit 经注入的 dispatch 回投事件（dispatch 为 nil 时忽略）。
func (m *DownloadManager) emit(id scene.NodeID, name string, data map[string]any) {
	m.mu.RLock()
	fn := m.dispatch
	m.mu.RUnlock()
	if fn != nil {
		fn(id, name, data)
	}
}

// Remove 移除并取消某节点的任务（节点销毁时调用）。
func (m *DownloadManager) Remove(id scene.NodeID) {
	m.mu.Lock()
	t := m.tasks[id]
	delete(m.tasks, id)
	delete(m.opts, id)
	delete(m.lastProgress, id)
	m.mu.Unlock()
	if t != nil {
		t.Cancel()
	}
}

// Close 取消所有任务。
func (m *DownloadManager) Close() {
	m.mu.RLock()
	all := make([]*gxdownload.Task, 0, len(m.tasks))
	for _, t := range m.tasks {
		all = append(all, t)
	}
	m.mu.RUnlock()
	for _, t := range all {
		t.Cancel()
	}
}

// CreateOptions 从节点 Props 构造下载参数（宿主建树后调用 Configure 前）。
func CreateOptions(src, dest string, threads int) gxdownload.Options {
	return gxdownload.Options{URL: src, Dest: dest, Threads: threads}
}
