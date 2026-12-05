// Package audio 定义 <audio> 原语的跨端协议。
//
// 设计目标：与 video 同构、零新增编译依赖。src 由后端内部读取并解码——
// Web 用原生 HTMLAudioElement；桌面端（Skia/Rust）用 ffmpeg 子进程解码成 PCM
// 直出平台音频设备（pulse/coreaudio/wasapi），并维护播放状态供 ref 查询。
// 解码/播放不阻塞 UI，缺 ffmpeg 时安全降级（状态 idle、控制不崩溃）。
//
// 与 video 的差异：audio 无帧要贴，是纯听觉原语；故没有 poster/object-fit，
// 但保留 loop/muted/volume/seek/playback-rate 等 DOM MediaElement 语义。
//
// Props（host 写入，后端读取）：
//
//	src           音频源（本地路径 / http(s) URL / data: URI，交给 ffmpeg -i）
//	autoplay/loop/muted  bool 播放意图
//	playback-id   播放会话版本（变更=重新打开/重启解码）
//	playing       bool，"true"=播放中，"false"=暂停
//	seek-to       float，目标时间秒（变化=seek）
//	volume        float 0..1
//	playback-rate float 播放速率
//
// 事件（后端 → host，经现有事件通道，node_id=audio 节点）：
//
//	EventStateChange  text=state 常量（playing/paused/ended/error）
//	EventMeta         text=JSON{duration}
//	EventTimeUpdate   text=当前秒数（节流）
package audio

import (
	"encoding/json"
	"strconv"
)

// Kind 是 audio 节点在场景树里的 Kind 标签。
const Kind = "audio"

// Props 键名（host 与后端共享）。
const (
	PropSrc        = "src"
	PropAutoplay   = "autoplay"
	PropLoop       = "loop"
	PropMuted      = "muted"
	PropPlaybackID = "playback-id"
	PropPlaying    = "playing"
	PropSeekTo     = "seek-to"
	PropVolume     = "volume"
	PropRate       = "playback-rate"
)

// 播放状态（EventStateChange 的 text 值）。
const (
	StateIdle    = "idle"
	StatePlaying = "playing"
	StatePaused  = "paused"
	StateEnded   = "ended"
	StateError   = "error"
)

// 事件 Kind（后端 → host）。
const (
	EventStateChange = "audiostate"
	EventMeta        = "audiometa"
	EventTimeUpdate  = "audiotime"
)

// Meta 是 EventMeta 的 JSON 载荷。
type Meta struct {
	Duration float64 `json:"duration"`
}

func EncodeMeta(m Meta) string {
	b, _ := json.Marshal(m)
	return string(b)
}

func DecodeMeta(s string) (Meta, bool) {
	var m Meta
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		return Meta{}, false
	}
	return m, true
}

func BoolProp(v bool) string { return strconv.FormatBool(v) }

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
