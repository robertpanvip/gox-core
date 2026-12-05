package scene

// 本文件实现 ref 句柄的命令式 audio 上下文，与 VideoHandle 完全同构。
//
//   - 写方向（play/pause/stop/seek/loop/muted/volume/rate）：写回 audio 节点
//     Props，后端每帧读取这些 Props 驱动播放器——写 Props 即真正生效。
//   - 读方向（currentTime/duration/paused/ended/volume/…）：走 hostCaps.audioState
//     可选能力（由 app 从后端 AudioStater 注入）；无后端时从 Props 还原意图、
//     实时值零值——安全降级。
//   - GX 小写写法（el.getAudio().play()）由 transformExternal 机械还原为大写。

import (
	"strconv"
	"strings"
	"sync"

	gxaudio "github.com/robertpanvip/gox-core/runtime/audio"
)

// AudioState 是一次读取拿到的音频播放状态快照（DOM HTMLMediaElement 风格）。
type AudioState struct {
	CurrentTime  float64
	Duration     float64
	Volume       float64
	PlaybackRate float64
	Paused       bool
	Ended        bool
	Muted        bool
	Loop         bool
}

// AudioHandle 是 audio 节点的命令式句柄。同一节点多次 GetAudio 返回同一实例。
type AudioHandle struct {
	mu sync.Mutex
	el *Element
}

func newAudioHandle(el *Element) *AudioHandle {
	return &AudioHandle{el: el}
}

// GetAudio 返回该元素的 audio 命令式句柄。非 audio 节点 / 已销毁返回 nil。
// GX 小写写法：el.getAudio()
func (e *Element) GetAudio() *AudioHandle {
	if e == nil || e.dead || e.node == nil || !strings.EqualFold(e.node.Kind, gxaudio.Kind) {
		return nil
	}
	if e.audio == nil {
		e.audio = newAudioHandle(e)
	}
	return e.audio
}

// writeProp 写一个 audio 控制属性到节点 Props，记 ChangeSetAttr，请求重绘。
func (a *AudioHandle) writeProp(key string, value any) {
	if a == nil {
		return
	}
	a.mu.Lock()
	el := a.el
	a.mu.Unlock()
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

// Play 请求开始/继续播放。GX: a.play()
func (a *AudioHandle) Play() { a.writeProp(gxaudio.PropPlaying, "true") }

// Pause 请求暂停。GX: a.pause()
func (a *AudioHandle) Pause() { a.writeProp(gxaudio.PropPlaying, "false") }

// Stop 停止并回到开头（递增 playback-id 重启 + seek-to=0）。GX: a.stop()
func (a *AudioHandle) Stop() {
	a.nextPlaybackID()
	a.Seek(0)
}

func (a *AudioHandle) nextPlaybackID() {
	if a == nil {
		return
	}
	a.mu.Lock()
	el := a.el
	a.mu.Unlock()
	if el == nil || el.dead || el.node == nil {
		return
	}
	cur := 0
	if el.node.Props != nil {
		switch x := el.node.Props[gxaudio.PropPlaybackID].(type) {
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
	a.writeProp(gxaudio.PropPlaybackID, cur+1)
}

// Seek 跳到指定秒数。GX: a.seek(sec)
func (a *AudioHandle) Seek(sec float64) {
	if sec < 0 {
		sec = 0
	}
	a.writeProp(gxaudio.PropSeekTo, gxaudio.NumString(sec))
}

// SetLoop 设置循环。GX: a.setLoop(on)
func (a *AudioHandle) SetLoop(on bool) { a.writeProp(gxaudio.PropLoop, gxaudio.BoolProp(on)) }

// SetMuted 设置静音。GX: a.setMuted(on)
func (a *AudioHandle) SetMuted(on bool) { a.writeProp(gxaudio.PropMuted, gxaudio.BoolProp(on)) }

// SetVolume 设置音量 0..1。GX: a.setVolume(v)
func (a *AudioHandle) SetVolume(vol float64) {
	if vol < 0 {
		vol = 0
	} else if vol > 1 {
		vol = 1
	}
	a.writeProp(gxaudio.PropVolume, gxaudio.NumString(vol))
}

// SetPlaybackRate 设置播放速率。GX: a.setPlaybackRate(r)
func (a *AudioHandle) SetPlaybackRate(r float64) {
	if r <= 0 {
		r = 1
	}
	a.writeProp(gxaudio.PropRate, gxaudio.NumString(r))
}

// State 读取当前播放状态快照。后端注入 AudioStater 时读实时值；否则从 Props 还原意图。
// GX: a.state()
func (a *AudioHandle) State() AudioState {
	if a == nil {
		return AudioState{PlaybackRate: 1}
	}
	a.mu.Lock()
	el := a.el
	a.mu.Unlock()
	if el == nil || el.dead || el.node == nil {
		return AudioState{PlaybackRate: 1}
	}
	if c := el.caps(); c.audioState != nil {
		if got, ok := c.audioState(el.id); ok {
			return got
		}
	}
	st := AudioState{PlaybackRate: 1}
	p := el.node.Props
	if _, hasPlaying := p[gxaudio.PropPlaying]; hasPlaying {
		st.Paused = !propBool(p, gxaudio.PropPlaying)
	} else {
		st.Paused = !propBool(p, gxaudio.PropAutoplay)
	}
	st.Muted = propBool(p, gxaudio.PropMuted)
	st.Loop = propBool(p, gxaudio.PropLoop)
	if s, ok := p[gxaudio.PropVolume].(string); ok {
		st.Volume, _ = strconv.ParseFloat(s, 64)
	}
	if s, ok := p[gxaudio.PropRate].(string); ok {
		if r, err := strconv.ParseFloat(s, 64); err == nil && r > 0 {
			st.PlaybackRate = r
		}
	}
	return st
}

func (a *AudioHandle) CurrentTime() float64  { return a.State().CurrentTime }
func (a *AudioHandle) Duration() float64     { return a.State().Duration }
func (a *AudioHandle) Paused() bool          { return a.State().Paused }
func (a *AudioHandle) Ended() bool           { return a.State().Ended }
func (a *AudioHandle) Volume() float64       { return a.State().Volume }
func (a *AudioHandle) Muted() bool           { return a.State().Muted }
func (a *AudioHandle) Loop() bool            { return a.State().Loop }
func (a *AudioHandle) PlaybackRate() float64 { return a.State().PlaybackRate }
