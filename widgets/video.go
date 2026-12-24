// Video 是 GX 通用组件层的视频组件，与 Img 同构：只产出一个后端无关的
// scene 场景树节点（Kind="video"）。src 由后端内部读取并解码（ffmpeg 子进程
// 转 RGBA 帧贴纹理），播放意图经 Props 透传，进度/状态经事件回传；上层可用
// 普通 Button/Slider 组装控制条。没有 ffmpeg 时降级显示 poster + error 事件。
//
// 常用 props：
//   - src:        视频源（本地路径 / http(s) URL，交给宿主系统播放器）
//   - width/height: 显示尺寸
//   - object-fit: "fill"(默认) / "contain" / "cover"（与 Img 一致）
//   - border-radius / bg / opacity: 视觉样式
//   - poster:     封面图 src（首帧到达前占位）
//   - autoplay:   bool/"true" 自动播放
//   - loop:       bool/"true" 循环
//   - muted:      bool/"true" 静音
//   - playback-id: int，播放会话版本（变更时后端重新打开视频）
//   - playing:     bool，播放/暂停意图（后端据此暂停/恢复解码进程）
//   - seek-to:     float64，目标时间秒（变更时后端 seek）
//
// 命令式控制（ref）：除了上面的声明式 Props，video 节点还支持 ref 句柄，与 canvas
// 的 getContext 同构：
//
//	func onMount(el *scene.Element) {
//	    v := el.getVideo()          // 拿命令式句柄
//	    v.play(); v.pause(); v.stop(); v.seek(12.5)
//	    v.setMuted(true); v.setLoop(false); v.setPlaybackRate(2.0); v.setVolume(0.8)
//	    t := v.currentTime(); d := v.duration(); p := v.paused(); e := v.ended()
//	    vol := v.volume(); m := v.muted(); lp := v.loop(); r := v.playbackRate()
//	    st := v.state()             // 一次读全量 VideoState
//	}
//	// <video ref={onMount} src="a.mp4" />
//
// 写方法（play/pause/seek/…）写回与声明式相同的 Props，三端共用；读方法
// （currentTime/duration/paused/…）由后端实现 VideoStater 时读实时值，未实现的
// 后端/headless 从 Props 降级还原控制意图、实时值返回零值，安全不崩溃。
package widgets

import (
	scene "github.com/robertpanvip/gox-core/runtime/scene"
	gxvideo "github.com/robertpanvip/gox-core/runtime/video"
)

// Video 视频组件。产出 Kind="video" 节点；解码/绘制由后端完成。
//
//	<widgets.Video src="sample.mp4" width="640" height="360" object-fit="contain" autoplay={true} loop={true} playback-id={1}/>
 type VideoProps struct {
	 Src any
	 Poster any
	 ObjectFit any
	 Width any
	 Height any
	 BorderRadius any
	 Bg any
	 Opacity any
	 Autoplay any
	 Loop any
	 Muted any
	 PlaybackID any
	 SeekTo any
	 Playing any
}

 func Video(props VideoProps) *scene.Instance {
	ops := []scene.Op{
		el(gxvideo.Kind),
	}
	// 字符串属性透传（含视觉样式与 src/poster/object-fit）。
	for _, kv := range []struct{ k string; v any }{
		{gxvideo.PropSrc, props.Src},
		{gxvideo.PropPoster, props.Poster},
		{gxvideo.PropObjectFit, props.ObjectFit},
		{"width", props.Width},
		{"height", props.Height},
		{"border-radius", props.BorderRadius},
		{"bg", props.Bg},
		{"opacity", props.Opacity},
	} {
		if v := stringFrom(kv.v)(); v != "" {
			ops = append(ops, attr(kv.k, v))
		}
	}
	// 布尔属性：只有为真才写入（后端缺省视为 false）。
	for _, kv := range []struct{ k string; v any }{
		{gxvideo.PropAutoplay, props.Autoplay},
		{gxvideo.PropLoop, props.Loop},
		{gxvideo.PropMuted, props.Muted},
	} {
		if boolFrom(kv.v, false)() {
			ops = append(ops, attr(kv.k, "true"))
		}
	}
	// 数值控制属性：playback-id / seek-to。
	for _, kv := range []struct{ k string; v any }{
		{gxvideo.PropPlaybackID, props.PlaybackID},
		{gxvideo.PropSeekTo, props.SeekTo},
	} {
		if kv.v != nil {
			ops = append(ops, attr(kv.k, gxvideo.NumString(kv.v)))
		}
	}
	// playing 意图（bool 或 getter）：驱动后端暂停/恢复解码。
	if props.Playing != nil {
		ops = append(ops, attr(gxvideo.PropPlaying, gxvideo.BoolProp(boolFrom(props.Playing, false)())))
	}
	ops = append(ops, closeEl())
	return scene.Render(scene.Template{Ops: ops, N: 0})
}
