package download

import "strconv"

// NumString 把数值/字符串归一化为后端可读字符串（与 video.NumString 同构）。
func NumString(v any) string {
	switch x := v.(type) {
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(x), 'f', -1, 32)
	case string:
		return x
	case func() int:
		return strconv.Itoa(x())
	case func() float64:
		return strconv.FormatFloat(x(), 'f', -1, 64)
	default:
		return ""
	}
}

// BoolProp 把 bool 归一化为 "true"/"false"。
func BoolProp(v bool) string { return strconv.FormatBool(v) }

// Kind 是 downloader 节点在场景树里的 Kind 标签。
const Kind = "downloader"

// Props 键名（host 与后端共享）。
const (
	PropSrc     = "src"             // 下载链接（http/https/thunder/ed2k/magnet；ftp 不支持）
	PropDest    = "dest"            // 目标文件路径（可空，自动推断）
	PropThreads = "threads"         // 线程数（可空，默认 4）
	PropStart   = "start"           // bool/"true"：声明式启动意图
	PropAction  = "download-action" // 命令式控制意图（start/pause/resume/cancel）
	PropState   = "download-state"  // 状态文本（后端回写/降级还原）
)

// 控制动作（PropAction 的值，也是 app.DownloadController 的 action 参数）。
const (
	ActionStart  = "start"
	ActionPause  = "pause"
	ActionResume = "resume"
	ActionCancel = "cancel"
)
