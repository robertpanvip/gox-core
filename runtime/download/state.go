package download

import "encoding/json"

// Snapshot 是下载任务的实时状态快照（ref state() 与事件共用）。
// 后端实现 app.Downloader 时用它回传状态；字段与 scene.DownloadState 对齐。
type Snapshot struct {
	State    string  `json:"state"`    // idle/resolving/running/paused/done/error/canceled
	Loaded   int64   `json:"loaded"`   // 已下载字节
	Total    int64   `json:"total"`    // 总字节（未知为 0）
	Speed    float64 `json:"speed"`    // 瞬时速度 bytes/s
	Percent  float64 `json:"percent"`  // 0..100
	Threads  int     `json:"threads"`  // 线程数
	ErrorMsg string  `json:"errorMsg"` // 错误信息（state=error 时）
}

// EncodeSnapshot 编码为 JSON（后端事件 text / C ABI 往返用）。
func EncodeSnapshot(s Snapshot) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// DecodeSnapshot 解析 JSON；失败返回 ok=false。
func DecodeSnapshot(s string) (Snapshot, bool) {
	var v Snapshot
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		return Snapshot{}, false
	}
	return v, true
}

// SnapshotFromProgress 由 Progress 构造快照（保留调用方之前的 state）。
func SnapshotFromProgress(p Progress, state string) Snapshot {
	return Snapshot{
		State: state, Loaded: p.Loaded, Total: p.Total,
		Speed: p.Speed, Percent: p.Percent, Threads: p.Threads,
	}
}
