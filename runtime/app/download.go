package app

import (
	"strconv"
	"strings"

	gxdownload "github.com/robertpanvip/gox-core/runtime/download"
	scene "github.com/robertpanvip/gox-core/runtime/scene"
	"github.com/robertpanvip/gox-core/runtime/signal"
)

// 本文件实现 App 级的「下载能力统一接线」。
//
// 设计取舍：下载引擎是纯 Go 的（runtime/download），落盘已由 download.Sink
// 协议抽象、各后端可选复写（Web 用 StreamSaver）。与 video 不同——video 需要
// 各后端解码帧并读解码器状态，故 VideoStater 由后端实现；下载没有这种后端
// 私有状态，因此由 App 统一持有一个 DownloadManager，建树时自动发现 downloader
// 节点并注入能力，三端零改动即可让 el.getDownload().start()/state() 真正生效。
//
// 职责：
//   - OpenWith 时创建 manager；dispatch 经 a.Dispatch 回投 UI 线程，再按 NodeID
//     找到节点、构造 SyntheticEvent 冒泡到 handler。
//   - installElementCaps：若 win 实现 DownloadSinkProvider 则注入落盘工厂；把
//     manager 作为 DownloadStater/DownloadController 注入场景树共享 sink。
//   - Render 建树后 configureDownloads：遍历场景树，对 downloader 节点 Configure，
//     并按 start 意图自动启动。
//   - Close 时 Close manager，取消所有在途任务。

// downloadDispatch 把下载事件从后台线程回投到 UI 线程，再派发到节点 handler。
// data 里的键写入 SyntheticEvent.Data（与后端 writeFullEventFields 同口径），
// handler 用 ctx.data() 读取。
func (a *App) downloadDispatch(id scene.NodeID, name string, data map[string]any) {
	if a == nil || id == scene.NoNode {
		return
	}
	fire := func() {
		// 与 Close/teardownTree 的拆树互斥：headless 同步降级路径下本闭包在下载
		// 后台 goroutine 执行，读 a.inst 与拆树写 a.inst=nil 曾并发（全库 -race 实测）。
		a.instLifeMu.RLock()
		defer a.instLifeMu.RUnlock()
		if a.closed.Load() || a.inst == nil {
			return
		}
		node := findNodeByID(a.inst.Root(), id)
		if node == nil || node.Handler(name) == nil {
			return
		}
		se := scene.NewSyntheticEvent(name, node, nil)
		for k, v := range data {
			se.SetData(k, v)
		}
		node.DispatchBubble(name, scene.EventContext{Synthetic: se})
	}
	// 有 UIExecutor 时经 UI Runtime 投递：下载回调在 worker goroutine，直接触碰
	// 场景树会与 Draw/Scene Mutation 竞态。无 UIExecutor（headless/单线程测试）
	// 时 Runtime.poster 为空、Dispatch 返回 ErrUIRuntimeNotInitialized，此时同步
	// 执行——与 InlineDispatcher 的同步语义一致，也保证事件不丢。其它错误
	// （已关闭/被拒绝）代表不应执行，静默丢弃。
	if err := a.Dispatch(fire); err == signal.ErrUIRuntimeNotInitialized {
		fire()
	}
}

// findNodeByID 深度优先遍历场景树，按 NodeID 找节点。downloader 节点通常是
// 叶子且数量少，线性遍历开销可忽略；ID 全局唯一，命中首个即返回。
func findNodeByID(n *scene.Node, id scene.NodeID) *scene.Node {
	if n == nil {
		return nil
	}
	if n.ID == id {
		return n
	}
	for _, c := range n.Children {
		if got := findNodeByID(c, id); got != nil {
			return got
		}
	}
	return nil
}

// collectNodes 深度优先收集满足 predicate 的节点。
func collectNodes(n *scene.Node, pred func(*scene.Node) bool, out *[]*scene.Node) {
	if n == nil {
		return
	}
	if pred(n) {
		*out = append(*out, n)
	}
	for _, c := range n.Children {
		collectNodes(c, pred, out)
	}
}

// isDownloadNode 判定是否为 downloader 节点（Kind 大小写不敏感，与 GetDownload 一致）。
func isDownloadNode(n *scene.Node) bool {
	return n != nil && strings.EqualFold(n.Kind, gxdownload.Kind)
}

// configureDownloads 在建树后遍历场景树，把 downloader 节点的 Props 登记到 manager，
// 并按 start 意图自动启动。这样声明式 <downloader start src="..."/> 与命令式
// el.getDownload().start() 都走同一 manager，状态/控制能力对 ref 真正可用。
//
// 注意：只对「尚未 Configure」的节点设参数，避免覆盖宿主在 onMount 里手动
// Configure 的更完整参数（如自定义 Header）。start 意图只在首次登记时下发。
func (a *App) configureDownloads(inst *scene.Instance) {
	if a == nil || inst == nil || a.downloadMgr == nil {
		return
	}
	var nodes []*scene.Node
	collectNodes(inst.Root(), isDownloadNode, &nodes)
	for _, n := range nodes {
		src := propString(n, gxdownload.PropSrc)
		if src == "" {
			continue // 没有 src 的 downloader 节点不登记（等待 onMount 配置）
		}
		opts := gxdownload.Options{
			URL:     src,
			Dest:    propString(n, gxdownload.PropDest),
			Threads: propThreads(n),
		}
		a.downloadMgr.Configure(n.ID, opts)
		if isTrue(propString(n, gxdownload.PropStart)) {
			// start=true 是声明式启动意图；命令式 start() 会走同一 DownloadControl。
			a.downloadMgr.DownloadControl(n.ID, gxdownload.ActionStart)
		}
	}
}

// propString 读取节点 Props 的字符串值（数值/布尔也转字符串）。
func propString(n *scene.Node, key string) string {
	if n == nil || n.Props == nil {
		return ""
	}
	return gxdownload.NumString(n.Props[key])
}

// propThreads 读取线程数：空值返回 0（由 download 包用默认值 4），非法值返回 0。
func propThreads(n *scene.Node) int {
	s := propString(n, gxdownload.PropThreads)
	if s == "" {
		return 0
	}
	v, err := strconv.Atoi(s)
	if err != nil || v < 1 {
		return 0
	}
	if v > 32 {
		return 32
	}
	return v
}

// isTrue 把 start 意图归一化为布尔（"true"/"1"/true/1）。
func isTrue(v string) bool {
	return strings.EqualFold(v, "true") || v == "1"
}
