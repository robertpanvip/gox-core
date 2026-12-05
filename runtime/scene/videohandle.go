package scene

// 本文件实现 ref 句柄的命令式 video 上下文，与 CanvasContext 完全同构。
//
// 设计要点：
//   - el.getVideo() 返回一个有状态的 *VideoHandle，业务用 Web 风格命令式调用
//     play() / pause() / seek() / currentTime() / duration() …，不必手动维护
//     playing / seek-to 等 Props 状态变量。
//   - **写方向**（play/pause/seek/muted/loop/rate）：写回 video 节点的 Props，
//     与 widgets.Video 声明式路径共用同一套 key，skia 后端 syncFromTree 每帧
//     读取这些 Props 并驱动解码器——因此写 Props 即真正生效，后端零改动即可
//     支持命令式控制。记一条 ChangeSetAttr 供增量后端，并请求宿主重绘。
//   - **读方向**（currentTime/duration/paused/ended/…）：走 hostCaps.videoState
//     可选能力（由 app 从后端 VideoStater 接口注入）。无后端 / headless 时安全
//     降级：从节点 Props 能读出的（paused/muted/loop/rate）读 Props，实时值
//     （currentTime/duration/ended）返回零值——不崩溃、不悬挂。
//   - GX 侧按规范小写书写（el.getVideo().play()），由 transformExternal 机械还原
//     为首字母大写的方法；句柄方法全部大写开头。

import (
	"strconv"
	"strings"
	"sync"

	gxvideo "github.com/robertpanvip/gox-core/runtime/video"
)

// VideoState 是一次读取拿到的视频播放状态快照（DOM HTMLMediaElement 风格）。
// 纯值类型，不含节点身份或解码器指针。
type VideoState struct {
	CurrentTime  float64 // 当前播放位置（秒）
	Duration     float64 // 总时长（秒）；未知为 0
	Volume       float64 // 音量 0..1
	PlaybackRate float64 // 播放速率；未设置为 1
	Paused       bool    // 是否暂停
	Ended        bool    // 是否播放结束
	Muted        bool    // 是否静音
	Loop         bool    // 是否循环
}

// VideoHandle 是一个 video 节点的命令式句柄。同一节点多次 el.GetVideo() 返回
// 同一实例（缓存在 Element 上），业务持有它即可反复调用。
type VideoHandle struct {
	mu sync.Mutex
	el *Element
}

func newVideoHandle(el *Element) *VideoHandle {
	return &VideoHandle{el: el}
}

// GetVideo 返回该元素持有的 video 命令式句柄。非 video 节点 / 已销毁句柄返回 nil。
// 同一节点的句柄缓存复用。
//
// GX 小写写法：el.getVideo()
func (e *Element) GetVideo() *VideoHandle {
	if e == nil || e.dead || e.node == nil || !strings.EqualFold(e.node.Kind, gxvideo.Kind) {
		return nil
	}
	if e.video == nil {
		e.video = newVideoHandle(e)
	}
	return e.video
}

// ---- 写方向：命令式控制 → 写回 Props ----

// writeProp 写一个 video 控制属性到节点 Props，记 ChangeSetAttr，请求重绘。
// 锁外执行写回与调度，避免与读方向的 caps 读取互相持锁。
func (v *VideoHandle) writeProp(key string, value any) {
	if v == nil {
		return
	}
	v.mu.Lock()
	el := v.el
	v.mu.Unlock()
	if el == nil || el.dead || el.node == nil {
		return
	}
	if el.node.Props == nil {
		el.node.Props = map[string]any{}
	}
	el.node.Props[key] = value
	if el.owner != nil {
		el.owner.record(ChangeSetAttr, el.node, key, value)
	}
	if el.sink != nil {
		el.sink.dirty()
	}
}

// Play 请求开始/继续播放（写 playing=true）。
// GX: v.play()
func (v *VideoHandle) Play() { v.writeProp(gxvideo.PropPlaying, "true") }

// Pause 请求暂停（写 playing=false）。
// GX: v.pause()
func (v *VideoHandle) Pause() { v.writeProp(gxvideo.PropPlaying, "false") }

// Stop 停止并回到开头（playback-id 递增重启解码 + seek-to=0）。
// GX: v.stop()
func (v *VideoHandle) Stop() {
	v.nextPlaybackID()
	v.Seek(0)
}

// nextPlaybackID 递增 playback-id，令后端重新打开播放会话。
func (v *VideoHandle) nextPlaybackID() {
	if v == nil {
		return
	}
	v.mu.Lock()
	el := v.el
	v.mu.Unlock()
	if el == nil || el.dead || el.node == nil {
		return
	}
	cur := 0
	if el.node.Props != nil {
		switch x := el.node.Props[gxvideo.PropPlaybackID].(type) {
		case int:
			cur = x
		case int64:
			cur = int(x)
		case float64:
			cur = int(x)
		case string:
			cur, _ = strconv.Atoi(x)
		}
	}
	v.writeProp(gxvideo.PropPlaybackID, cur+1)
}

// Seek 跳到指定秒数（写 seek-to）。后端以 seek-to 变化重建解码器并从该点起播。
// GX: v.seek(sec)
func (v *VideoHandle) Seek(sec float64) {
	if sec < 0 {
		sec = 0
	}
	v.writeProp(gxvideo.PropSeekTo, gxvideo.NumString(sec))
}

// SetLoop 设置是否循环。
// GX: v.setLoop(on)
func (v *VideoHandle) SetLoop(on bool) { v.writeProp(gxvideo.PropLoop, gxvideo.BoolProp(on)) }

// SetMuted 设置是否静音。
// GX: v.setMuted(on)
func (v *VideoHandle) SetMuted(on bool) { v.writeProp(gxvideo.PropMuted, gxvideo.BoolProp(on)) }

// SetVolume 设置音量 0..1（后端事件回传用；当前解码静音走 muted，音量仅状态记录）。
// GX: v.setVolume(v)
func (v *VideoHandle) SetVolume(vol float64) {
	if vol < 0 {
		vol = 0
	} else if vol > 1 {
		vol = 1
	}
	v.writeProp("volume", gxvideo.NumString(vol))
}

// SetPlaybackRate 设置播放速率（如 2.0 快进、0.5 慢放）。
// GX: v.setPlaybackRate(r)
func (v *VideoHandle) SetPlaybackRate(r float64) {
	if r <= 0 {
		r = 1
	}
	v.writeProp("playback-rate", gxvideo.NumString(r))
}

// ---- 读方向：后端注入能力 / Props 降级 ----

// State 读取当前播放状态快照。后端注入 VideoStater 时读实时值；否则从 Props
// 尽力还原控制意图（paused/muted/loop/rate/volume），实时值返回零值。
// GX: v.state()
func (v *VideoHandle) State() VideoState {
	if v == nil {
		return VideoState{PlaybackRate: 1}
	}
	v.mu.Lock()
	el := v.el
	v.mu.Unlock()
	if el == nil || el.dead || el.node == nil {
		return VideoState{PlaybackRate: 1}
	}

	st := VideoState{PlaybackRate: 1}

	// 实时状态：优先后端注入能力。
	if c := el.caps(); c.videoState != nil {
		if got, ok := c.videoState(el.id); ok {
			return got
		}
	}

	// 降级：从 Props 还原控制意图。
	p := el.node.Props
	if _, hasPlaying := p[gxvideo.PropPlaying]; hasPlaying {
		st.Paused = !propBool(p, gxvideo.PropPlaying)
	} else {
		st.Paused = !propBool(p, gxvideo.PropAutoplay)
	}
	st.Muted = propBool(p, gxvideo.PropMuted)
	st.Loop = propBool(p, gxvideo.PropLoop)
	if s, ok := p["volume"].(string); ok {
		st.Volume, _ = strconv.ParseFloat(s, 64)
	}
	if s, ok := p["playback-rate"].(string); ok {
		if r, err := strconv.ParseFloat(s, 64); err == nil && r > 0 {
			st.PlaybackRate = r
		}
	}
	return st
}

func propBool(m map[string]any, k string) bool {
	if m == nil {
		return false
	}
	switch x := m[k].(type) {
	case bool:
		return x
	case string:
		return x == "true" || x == "1"
	}
	return false
}

// CurrentTime 返回当前播放位置（秒）。GX: v.currentTime()
func (v *VideoHandle) CurrentTime() float64 { return v.State().CurrentTime }

// Duration 返回总时长（秒），未知为 0。GX: v.duration()
func (v *VideoHandle) Duration() float64 { return v.State().Duration }

// Paused 返回是否暂停。GX: v.paused()
func (v *VideoHandle) Paused() bool { return v.State().Paused }

// Ended 返回是否播放结束。GX: v.ended()
func (v *VideoHandle) Ended() bool { return v.State().Ended }

// Volume 返回音量。GX: v.volume()
func (v *VideoHandle) Volume() float64 { return v.State().Volume }

// Muted 返回是否静音。GX: v.muted()
func (v *VideoHandle) Muted() bool { return v.State().Muted }

// Loop 返回是否循环。GX: v.loop()
func (v *VideoHandle) Loop() bool { return v.State().Loop }

// PlaybackRate 返回播放速率。GX: v.playbackRate()
func (v *VideoHandle) PlaybackRate() float64 { return v.State().PlaybackRate }
