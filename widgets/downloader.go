// Downloader 是 GX 通用组件层的下载组件：只产出一个后端无关的 scene 节点
// （Kind="downloader"）。下载由后端注入的 app.Downloader 能力完成（多线程
// Range 分块 + 断点续传），进度/状态经事件回传，上层用普通 Button/Slider
// 组装控制条。无后端时安全降级（零值状态、控制写 Props 意图不崩溃）。
//
// 常用 props：
//   - src:      下载链接。支持 http/https/ftp 直链，及 thunder://、ed2k://、
//               magnet: 链接（后者需外部 P2P 下载器，如 aria2）
//   - dest:     目标文件路径（可选，缺省自动推断文件名）
//   - threads:  并发线程数（可选，默认 4，范围 1..32）
//   - start:    bool/"true" 声明式启动意图
//   - width/height/bg/opacity 等视觉样式（进度条 UI 由普通节点叠加）
//
// 事件（后端 → host）：
//   - onDownloadProgress(ctx)：ctx.data() 读 loaded/total/speed/percent
//   - onDownloadState(ctx)：ctx.data() 读 state（running/paused/done/…）
//   - onDownloadError(ctx)：ctx.data() 读 error
//
// 命令式控制（ref）：与 canvas getContext / video getVideo 同构：
//
//	func onMount(el *scene.Element) {
//	    d := el.getDownload()
//	    d.start(); d.pause(); d.resume(); d.cancel()
//	    s := d.state()   // DownloadState{State/Loaded/Total/Speed/Percent/...}
//	    _ = d.loaded(); _ = d.total(); _ = d.percent(); _ = d.speed()
//	}
//	// <downloader ref={onMount} src="https://..." threads={8} />
package widgets

import (
	scene "github.com/robertpanvip/gox-core/runtime/scene"
	gxdownload "github.com/robertpanvip/gox-core/runtime/download"
)

// Downloader 下载组件。产出 Kind="downloader" 节点；下载由后端能力执行。
//
//	<widgets.Downloader src="https://example.com/big.zip" dest="/tmp/big.zip" threads={8} start={true}/>
 type DownloaderProps struct {
	 Src any
	 Dest any
	 Width any
	 Height any
	 Bg any
	 Opacity any
	 BorderRadius any
	 Threads any
	 Start any
}

 func Downloader(props DownloaderProps) *scene.Instance {
	ops := []scene.Op{
		el(gxdownload.Kind),
	}
	// 字符串属性透传（src/dest/视觉样式）。
	for _, kv := range []struct{ k string; v any }{
		{gxdownload.PropSrc, props.Src},
		{gxdownload.PropDest, props.Dest},
		{"width", props.Width},
		{"height", props.Height},
		{"bg", props.Bg},
		{"opacity", props.Opacity},
		{"border-radius", props.BorderRadius},
	} {
		if v := stringFrom(kv.v)(); v != "" {
			ops = append(ops, attr(kv.k, v))
		}
	}
	// 数值属性：threads。
	if props.Threads != nil {
		ops = append(ops, attr(gxdownload.PropThreads, gxdownload.NumString(props.Threads)))
	}
	// 布尔启动意图：start。
	if boolFrom(props.Start, false)() {
		ops = append(ops, attr(gxdownload.PropStart, "true"))
	}
	ops = append(ops, closeEl())
	return scene.Render(scene.Template{Ops: ops, N: 0})
}
