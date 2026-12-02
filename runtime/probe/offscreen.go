// Package probe —— Offscreen / Headless 作为 GX 的正式运行能力（P0 基础设施）。
//
// 术语区分（不要混用）：
//   - Headless：不依赖真实显示器与桌面交互环境运行应用；进程里没有窗口系统。
//   - Offscreen：不需要把窗口内容呈现到真实屏幕，但仍执行**完整**的布局与绘制，
//     并能读取渲染结果（像素 / 节点树 / Render Trace）。Offscreen 可以是无窗口的
//     （CI），也可以挂在一个不可见窗口下；GX 优先建设无窗口 Offscreen。
//
// 本文件只定义协议与数据结构，不 import 任何具体后端，也不重新实现布局/渲染。
// 真实后端通过实现 AppDriver 把「真实 GX 应用」跑在离屏 Surface 上：
//   - CPU Offscreen：软件光栅（Skia raster / tiny-skia），可 readback 像素；
//   - GPU Offscreen：真实 GPU 离屏 RenderTarget + readback，不得用 CPU 结果冒充。
//
// 关键约束（来自架构评审，写在这里防止后续实现走偏）：
//  1. 不为了 Offscreen 再实现一套 Layout；
//  2. 不创建独立的 Mock Renderer；
//  3. 不绕过组件生命周期与响应式调度（必须走 gxapp.Render → drawNow → bindReactive）；
//  4. GPU 测试必须走真实 GPU 绘制路径；
//  5. 测试期固定时钟、字体、DPI、窗口尺寸；
//  6. Offscreen 与正常窗口模式共享同一套后端绘制逻辑。
package probe

import (
	"fmt"
	"sort"
	"sync"
	"time"
)

// RenderMode 是离屏渲染模式。三种模式必须分别测试，不能互相替代：
// CPU 通过不代表 GPU 正确。
type RenderMode string

const (
	// RenderModeCPURaster 软件光栅（Skia raster / tiny-skia）。CI 默认，
	// 像素可 readback，结果确定。
	RenderModeCPURaster RenderMode = "cpu-raster"
	// RenderModeGPUOffscreen 真实 GPU 离屏 RenderTarget + readback。
	// 必须走真实 GPU 绘制链路（wgpu + WGSL），不得回退 CPU 冒充。
	RenderModeGPUOffscreen RenderMode = "gpu-offscreen"
	// RenderModeNativeWindow 正常窗口模式（真实显示器/合成器）。保留用于
	// 覆盖 Offscreen 无法覆盖的窗口生命周期路径。
	RenderModeNativeWindow RenderMode = "native-window"
	// RenderModeDOMMirror 结构化 DOM 镜像离屏模式（Web 后端）。
	// 布局/事件/节点树来自真实浏览器 DOM 镜像（memDriver），但不产生光栅像素——
	// 既不是 cpu-raster（无像素回读）也不是 gpu-offscreen（无 GPU）。
	// 独立成模式，避免 Web 冒充光栅后端；视觉对比（L3）应标 UNSUPPORTED。
	RenderModeDOMMirror RenderMode = "dom-mirror"
)

// ValidRenderMode 报告 m 是否为已知模式。
func ValidRenderMode(m RenderMode) bool {
	switch m {
	case RenderModeCPURaster, RenderModeGPUOffscreen, RenderModeNativeWindow, RenderModeDOMMirror:
		return true
	}
	return false
}

// DeterminismConfig 固定测试环境，保证截图/布局可重复。
// 全部为零值时表示使用后端默认（不保证跨次一致）。
type DeterminismConfig struct {
	// FixedClockUnixNano >0 时，动画/transition 采样这个固定时刻；0 表示真实时钟。
	FixedClockUnixNano int64 `json:"fixed_clock_unix_nano,omitempty"`
	// DPR 设备像素比；<=0 视为 1。布局在逻辑坐标进行，绘制按 DPR 光栅化。
	DPR float32 `json:"dpr,omitempty"`
	// FontFamily 固定字体族名（后端按此解析，为空用后端默认）。
	FontFamily string `json:"font_family,omitempty"`
}

// FixedClock 返回固定时刻（供后端注入动画采样）。零值返回零 time.Time，
// 后端据此判断"未固定"。
func (d DeterminismConfig) FixedClock() time.Time {
	if d.FixedClockUnixNano <= 0 {
		return time.Time{}
	}
	return time.Unix(0, d.FixedClockUnixNano)
}

// OffscreenConfig 是一次离屏运行的环境声明。
type OffscreenConfig struct {
	Mode        RenderMode        `json:"mode"`
	Determinism DeterminismConfig `json:"determinism"`
	Width       int               `json:"width"`
	Height      int               `json:"height"`
	App         string            `json:"app,omitempty"`
}

// Normalize 补齐默认视口（800×600）并把 CPU 作为缺失模式的默认值。
func (c OffscreenConfig) Normalize() OffscreenConfig {
	if c.Width <= 0 {
		c.Width = 800
	}
	if c.Height <= 0 {
		c.Height = 600
	}
	if c.Mode == "" {
		c.Mode = RenderModeCPURaster
	}
	if c.Determinism.DPR <= 0 {
		c.Determinism.DPR = 1
	}
	return c
}

// ---- Render Trace：绘制过程的结构化可观测面 ----

// DrawOpTrace 是最近一帧一条绘制指令的后端无关表示。
// 它是由后端 DrawLog 翻译而来，不重新计算绘制，只做结构化投影。
type DrawOpTrace struct {
	Kind   string  `json:"kind"` // rect/text/image/grad/clip/...
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	W      float64 `json:"w"`
	H      float64 `json:"h"`
	Color  string  `json:"color,omitempty"`
	Text   string  `json:"text,omitempty"`
	NodeID string  `json:"node_id,omitempty"`
}

// HitTrace 是最近一帧一个命中矩形（布局结果的可观测面）。
type HitTrace struct {
	NodeID string  `json:"node_id"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	W      float64 `json:"w"`
	H      float64 `json:"h"`
}

// FrameTrace 是一帧的绘制轨迹摘要。完整 DrawOp 只在首帧/请求帧展开，
// 避免长会话 Trace 体积爆炸。
type FrameTrace struct {
	Index    int           `json:"index"`
	OpCount  int           `json:"op_count"`
	HitCount int           `json:"hit_count"`
	Ops      []DrawOpTrace `json:"ops,omitempty"`
	Hits     []HitTrace    `json:"hits,omitempty"`
	// OpsPlaceholder=true 表示 Ops 是按真实指令计数投影的占位记录
	// （后端尚未逐条导出指令内容），不能用于定位具体图元；OpCount 仍是真实计数。
	// 架构整改阶段 2 要求：占位数据必须显式声明，不得伪装成真实 Trace。
	OpsPlaceholder bool `json:"ops_placeholder,omitempty"`
}

// RenderTrace 是一次离屏会话累计的渲染轨迹。AI 据此观察"绘制确实发生、
// 走了哪些图元、布局命中了哪些节点"，而不只看最终截图。
type RenderTrace struct {
	Backend string       `json:"backend"`
	Mode    RenderMode   `json:"mode"`
	Frames  []FrameTrace `json:"frames"`
}

// ResourceStats 是后端资源状态（诊断渲染是否正常/是否泄漏）。
//
// 架构整改阶段 2：FramesDrawn 必须与 PipelineOps 分离。此前 GPU driver 把
// "GPU 管线 prepare/draw 活动次数"当作 FramesDrawn，一帧多次 draw 会让帧数
// 虚高，性能报告失真。语义约定：
//   - FramesPresented：真正提交呈现的帧数（帧提交点 +1）；
//   - PipelineOps：pipeline prepare/draw 调用次数（可 >> 帧数）；
//   - FramesDrawn：兼容旧字段，等价于 FramesPresented；新代码优先用前者。
type ResourceStats struct {
	FramesDrawn     int `json:"frames_drawn"`
	FramesPresented int `json:"frames_presented,omitempty"`
	PipelineOps     int `json:"pipeline_ops,omitempty"`
	FontsCached     int `json:"fonts_cached,omitempty"`
	TextureCount    int `json:"texture_count,omitempty"`
	CacheHits       int `json:"cache_hits,omitempty"`
	// TraceComplete 表示 Trace 是否来自真实逐条绘制指令（false 表示为计数投影的占位数据）。
	TraceComplete bool `json:"trace_complete,omitempty"`
}

// Normalize 兼容旧实现：只填了 FramesDrawn 时，把它投影到 FramesPresented。
func (r *ResourceStats) Normalize() {
	if r.FramesPresented == 0 && r.FramesDrawn > 0 {
		r.FramesPresented = r.FramesDrawn
	}
	if r.FramesDrawn == 0 && r.FramesPresented > 0 {
		r.FramesDrawn = r.FramesPresented
	}
}

// ---- 真实应用注册表 ----

// AppBlueprint 描述一个可离屏运行的真实 GX 应用。
//
// Build 是应用的建树函数（等价于 app.Render 的入参 func() any，实际返回
// *gxscene.Instance）。协议层不 type assert、不装配套路——由 AppDriver 实现
// 内部走 gxapp.OpenWith + app.Render(build) 完整生命周期，确保不绕过响应式。
//
// Kind 区分能否 Offscreen：
//   - "gx"：GX 场景树应用，可离屏；
//   - "tui"：终端字符 UI（如 gox-term/bubbletea），不产生场景树，不可离屏。
type AppBlueprint struct {
	Name   string     `json:"name"`
	Title  string     `json:"title"`
	Width  int        `json:"width"`
	Height int        `json:"height"`
	Kind   string     `json:"kind"`
	Note   string     `json:"note,omitempty"`
	Build  func() any `json:"-"`
	// UnsupportedReason 非空表示已知无法在 Offscreen 运行，须列出原因并保留其他模式。
	UnsupportedReason string `json:"unsupported_reason,omitempty"`
}

var appRegistry = struct {
	mu    sync.RWMutex
	items map[string]*AppBlueprint
}{items: make(map[string]*AppBlueprint)}

// RegisterApp 注册一个真实应用蓝图。重复注册同名会覆盖（后注册者胜）。
func RegisterApp(b *AppBlueprint) error {
	if b == nil || b.Name == "" {
		return fmt.Errorf("probe: 应用蓝图 name 不能为空")
	}
	appRegistry.mu.Lock()
	appRegistry.items[b.Name] = b
	appRegistry.mu.Unlock()
	return nil
}

// LookupApp 按名查蓝图。
func LookupApp(name string) (*AppBlueprint, bool) {
	appRegistry.mu.RLock()
	b, ok := appRegistry.items[name]
	appRegistry.mu.RUnlock()
	return b, ok
}

// Apps 返回所有已注册蓝图的排序快照（供 CLI 列举 / 能力清单）。
func Apps() []*AppBlueprint {
	appRegistry.mu.RLock()
	out := make([]*AppBlueprint, 0, len(appRegistry.items))
	for _, b := range appRegistry.items {
		cp := *b
		out = append(out, &cp)
	}
	appRegistry.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// ---- AppDriver：真实应用离屏运行的可选能力 ----

// AppDriver 是对 Driver 的可选升级接口。实现它的后端能把真实 GX 应用
// （而非声明式测试组件）跑在离屏 Surface 上，并暴露 Render Trace / 资源状态。
// 未实现的后端保持声明式 Scene 路径，能力清单如实声明。
type AppDriver interface {
	Driver

	// LoadApp 用真实应用的建树函数装载并走完整生命周期：
	// gxapp.OpenWith(cfg, offscreenWindow) → app.Render(blueprint.Build)。
	// 因此组件生命周期、signal/effect、首帧绘制均走正常链路，不绕过。
	LoadApp(blueprint *AppBlueprint, cfg OffscreenConfig) error

	// Trace 返回累计的渲染轨迹（结构化 DrawOp/Hits）。
	Trace() (*RenderTrace, error)

	// Resources 返回后端资源状态。
	Resources() (*ResourceStats, error)

	// Resize 调整离屏视口，走真实窗口 Resize 路径（不是重建一棵假树）。
	Resize(width, height int) error

	// Reload 走真实 app.Render(build) 全量重建场景树，复现桌面主题切换/Run/
	// 拖拽分隔条那条全量重建路径，供锚点自洽等测试覆盖。
	Reload() error

	// WaitIdle 等待布局、响应式更新、绘制与异步任务稳定。
	// 后端无异步任务时立即返回。
	WaitIdle() error
}
