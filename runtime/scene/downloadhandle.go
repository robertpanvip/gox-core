package scene

import (
	"strings"
	"sync"

	gxdownload "github.com/robertpanvip/gox-core/runtime/download"
)

// DownloadState 是 downloader 节点的下载状态快照（对齐 download.Snapshot）。
type DownloadState struct {
	State    string  // idle/resolving/running/paused/done/error/canceled
	Loaded   int64   // 已下载字节
	Total    int64   // 总字节（未知为 0）
	Speed    float64 // 瞬时速度 bytes/s
	Percent  float64 // 0..100
	Threads  int     // 线程数
	ErrorMsg string  // 错误信息
}

// DownloadHandle 是 downloader 节点的命令式句柄。同一节点多次 GetDownload()
// 返回同一实例（缓存在 Element 上）。
//
// 写方向（Start/Pause/Resume/Cancel）：走后端注入的 downloadctl 能力真正执行；
// 未注入后端时把意图写回 Props（download-action）+ dirty，供声明式后端消费，
// 绝不崩溃。读方向（State/Loaded/…）：走 downloadState 能力读实时值；未注入
// 时返回零值（安全降级）。
type DownloadHandle struct {
	mu sync.Mutex
	el *Element
}

func newDownloadHandle(el *Element) *DownloadHandle {
	return &DownloadHandle{el: el}
}

// GetDownload 在 downloader 节点上返回命令式下载句柄；非 downloader 节点返回 nil。
func (e *Element) GetDownload() *DownloadHandle {
	if e == nil || e.dead || e.node == nil || !strings.EqualFold(e.node.Kind, gxdownload.Kind) {
		return nil
	}
	if e.download == nil {
		e.download = newDownloadHandle(e)
	}
	return e.download
}

// ---- 写方向：命令式控制 ----

// ctl 下发控制命令。优先走后端注入能力；降级写 Props 意图。
func (d *DownloadHandle) ctl(action string) bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	el := d.el
	d.mu.Unlock()
	if el == nil || el.dead || el.node == nil {
		return false
	}
	// 优先后端能力：真正执行控制。
	if c := el.caps(); c.downloadctl != nil {
		if c.downloadctl(el.id, action) {
			return true
		}
	}
	// 降级：写 Props 意图（声明式后端/无后端时不崩溃）。
	if el.node.Props == nil {
		el.node.Props = map[string]any{}
	}
	el.node.Props[gxdownload.PropAction] = action
	if el.owner != nil {
		el.owner.record(ChangeSetAttr, el.node, gxdownload.PropAction, action)
	}
	if el.sink != nil {
		el.sink.dirty()
	}
	return false
}

// Start 启动/继续下载。GX: d.start()
func (d *DownloadHandle) Start() bool { return d.ctl(gxdownload.ActionStart) }

// Pause 暂停下载。GX: d.pause()
func (d *DownloadHandle) Pause() bool { return d.ctl(gxdownload.ActionPause) }

// Resume 恢复下载。GX: d.resume()
func (d *DownloadHandle) Resume() bool { return d.ctl(gxdownload.ActionResume) }

// Cancel 取消下载（不可恢复）。GX: d.cancel()
func (d *DownloadHandle) Cancel() bool { return d.ctl(gxdownload.ActionCancel) }

// ---- 读方向：后端实时状态 / 零值降级 ----

// State 读取当前下载状态快照。
func (d *DownloadHandle) State() DownloadState {
	if d == nil {
		return DownloadState{State: gxdownload.StateIdle}
	}
	d.mu.Lock()
	el := d.el
	d.mu.Unlock()
	if el == nil || el.dead || el.node == nil {
		return DownloadState{State: gxdownload.StateIdle}
	}
	if c := el.caps(); c.downloadState != nil {
		if got, ok := c.downloadState(el.id); ok {
			return got
		}
	}
	// 降级：从 Props 还原控制意图，实时值零值。
	st := DownloadState{State: gxdownload.StateIdle}
	if v, ok := el.node.Props[gxdownload.PropState]; ok {
		if s, ok := v.(string); ok {
			st.State = s
		}
	}
	return st
}

func (d *DownloadHandle) Loaded() int64   { return d.State().Loaded }
func (d *DownloadHandle) Total() int64    { return d.State().Total }
func (d *DownloadHandle) Speed() float64  { return d.State().Speed }
func (d *DownloadHandle) Percent() float64 { return d.State().Percent }
func (d *DownloadHandle) IsDone() bool    { return d.State().State == gxdownload.StateDone }
func (d *DownloadHandle) IsRunning() bool { return d.State().State == gxdownload.StateRunning }
