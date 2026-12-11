// Audio 是 GX 通用组件层的音频组件，与 Video 同构：只产出一个后端无关的
// scene 场景树节点（Kind="audio"）。src 由后端内部读取并解码播放（Web 用
// HTMLAudioElement；桌面用 ffmpeg 子进程直出音频设备），播放意图经 Props 透传，
// 进度/状态经事件回传；上层用普通 Button/Slider 组装控制条。
//
// 常用 props：
//   - src:            音频源（本地路径 / http(s) URL，交给后端解码）
//   - autoplay:       bool/"true" 自动播放
//   - loop:           bool/"true" 循环
//   - muted:          bool/"true" 静音
//   - volume:         float 0..1
//   - playback-rate:  float 播放速率
//   - playback-id:    int，播放会话版本（变更时后端重新打开）
//   - playing:        bool，播放/暂停意图
//   - seek-to:        float64，目标时间秒
//
// 命令式控制（ref）：与 canvas getContext / video getVideo 同构：
//
//	func onMount(el *scene.Element) {
//	    a := el.getAudio()          // 拿命令式句柄
//	    a.play(); a.pause(); a.stop(); a.seek(12.5)
//	    a.setMuted(true); a.setLoop(false); a.setVolume(0.8); a.setPlaybackRate(2.0)
//	    t := a.currentTime(); d := a.duration(); p := a.paused(); e := a.ended()
//	    st := a.state()             // 一次读全量 AudioState
//	}
//	// <audio ref={onMount} src="song.mp3" />
package widgets

import (
	scene "github.com/robertpanvip/gox-core/runtime/scene"
	gxaudio "github.com/robertpanvip/gox-core/runtime/audio"
)

// Audio 音频组件。产出 Kind="audio" 节点；解码/播放由后端完成。
//
//	widgets.Audio(scene.Props{
//	    "src": "song.mp3", "autoplay": true, "loop": true, "volume": 0.8,
//	})
 func Audio(props scene.Props) *scene.Instance {
	ops := []scene.Op{
		el(gxaudio.Kind),
	}
	// 字符串属性透传（src）。
	if v := scene.Get[string](props, gxaudio.PropSrc)(); v != "" {
		ops = append(ops, attr(gxaudio.PropSrc, v))
	}
	// 布尔属性：只有为真才写入（后端缺省视为 false）。
	for _, k := range []string{gxaudio.PropAutoplay, gxaudio.PropLoop, gxaudio.PropMuted} {
		if scene.Get[bool](props, k)() {
			ops = append(ops, attr(k, "true"))
		}
	}
	// 数值属性：playback-id / seek-to / volume / playback-rate。
	for _, k := range []string{
		gxaudio.PropPlaybackID, gxaudio.PropSeekTo, gxaudio.PropVolume, gxaudio.PropRate,
	} {
		if v, ok := props[k]; ok {
			ops = append(ops, attr(k, gxaudio.NumString(v)))
		}
	}
	// playing 意图（bool 或 getter）。
	if v, ok := props[gxaudio.PropPlaying]; ok {
		var playing bool
		switch p := v.(type) {
		case bool:
			playing = p
		case func() bool:
			playing = p()
		}
		ops = append(ops, attr(gxaudio.PropPlaying, gxaudio.BoolProp(playing)))
	}
	ops = append(ops, closeEl())
	return scene.Render(scene.Template{Ops: ops, N: 0})
}
