// Package probe 定义 AI UI 探针的 backend-agnostic 协议。
//
// 设计目标（两阶段）：
//   - P0 观察：screenshot / tree / layout / 自动启动 → AI 能"看" UI
//   - P1 测试：click / input / scroll / assert / golden diff → AI 能"测" UI
//
// 本包只依赖 gxscene，**不依赖任何后端**，因此三端（Skia/Rust/Web）各自实现
// Driver 接口即可接入。所有对外数据用可 JSON 序列化的结构表达，便于 CLI、
// HTTP 服务或 MCP 工具消费。刻意不做 AI 视觉评判——那需要建立在结构化的
// Snapshot 之上，是更上层的事。
package probe

import (
	"strings"
	"sync/atomic"

	gxscene "github.com/robertpanvip/gox-core/runtime/scene"
)

// sceneIDSeq 为声明式场景分配稳定节点 ID。用高位段起始，避免与真实 app 的
// host 分配 ID（从 1 递增）冲突——声明式场景与真实 app 通常不同时驻留。
var sceneIDSeq atomic.Uint64

func nextSceneID() gxscene.NodeID {
	return gxscene.NodeID(1<<40 + sceneIDSeq.Add(1))
}

// Rect 是屏幕坐标系下的矩形（左上角原点，单位 CSS 像素）。
type Rect struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// TreeNode 是场景树的一个结构化节点（P0 节点树观测面）。
// ID 为后端稳定节点身份（对应 gxscene.NodeID 的字符串形式），Parent 为父 ID。
type TreeNode struct {
	ID       string            `json:"id"`
	Parent   string            `json:"parent,omitempty"`
	Kind     string            `json:"kind"`            // div/span/text/#root/#frag...
	Text     string            `json:"text,omitempty"`  // 仅文本节点
	Name     string            `json:"name,omitempty"`  // gx-name 属性（稳定选择器）
	Props    map[string]string `json:"props,omitempty"` // 关键样式/属性快照
	Rect     *Rect             `json:"rect,omitempty"`  // 布局结果（P0 布局信息）
	Clip     *Rect             `json:"clip,omitempty"`  // 祖先 overflow 裁剪盒
	Children []*TreeNode       `json:"children,omitempty"`
}

// Snapshot 是一次 P0 观测的完整产物：截图 + 结构化节点树 + 视口。
// 这是 AI 观察 UI 的原子单位，也是 Golden Diff 的基线。
type Snapshot struct {
	Backend   string      `json:"backend"`          // skia / rust / web
	Viewport  Rect        `json:"viewport"`         // 视口尺寸
	PNGPath   string      `json:"png,omitempty"`    // 截图文件路径（若请求）
	PNGSha256 string      `json:"sha256,omitempty"` // 截图内容哈希（便于精确 diff）
	Tree      []*TreeNode `json:"tree,omitempty"`   // 结构化节点树（森林）
	Frames    int         `json:"frames,omitempty"` // 已绘制帧数
	Error     string      `json:"error,omitempty"`  // 局部失败说明

	// Offscreen 观测面（P0）：绘制轨迹与资源状态，让 AI 能验证"真实绘制确实发生"
	// 及后端资源健康，而不只依赖最终截图。仅实现 AppDriver 的后端填充。
	Trace     *RenderTrace   `json:"trace,omitempty"`
	Resources *ResourceStats `json:"resources,omitempty"`
	Mode      RenderMode     `json:"mode,omitempty"`
}

// Action 是一条 P1 交互指令（统一三端坐标系：CSS 像素，左上角原点）。
//
// 阶段 3（真实应用自动化）扩展：
//   - NodeID 支持属性选择器（gx-name / class=xx / data-action=xx / data-index=N /
//     text=xx / id=N），使 AI 脚本无需硬编码坐标即可定位真实应用节点；
//   - 新增 longpress / drag / wait 动作及终点坐标与时长，覆盖复杂交互密集场景。
type Action struct {
	Kind   string  `json:"kind"`        // click | dblclick | longpress | drag | input | scroll | wheel | key | focus | hover | resize | wait | wait_idle
	X      float64 `json:"x,omitempty"` // click/wheel/hover/drag 起点的屏幕坐标
	Y      float64 `json:"y,omitempty"`
	NodeID string  `json:"node_id,omitempty"` // 选择器：id / gx-name / class=xx / data-action=xx / data-index=N / text=xx
	ToNode string  `json:"to_node,omitempty"` // drag 终点选择器
	ToX    float64 `json:"to_x,omitempty"`    // drag 终点坐标
	ToY    float64 `json:"to_y,omitempty"`
	Value  string  `json:"value,omitempty"`   // input 的文本 / key 的键名
	DeltaX float64 `json:"dx,omitempty"`      // wheel 水平位移
	DeltaY float64 `json:"dy,omitempty"`      // wheel 垂直位移
	Top    float64 `json:"top,omitempty"`     // scroll 的 scrollTop
	Left   float64 `json:"left,omitempty"`    // scroll 的 scrollLeft
	Mods   string  `json:"mods,omitempty"`    // key 修饰键（如 "ctrl"）
	W      int     `json:"w,omitempty"`       // resize 的新宽度
	H      int     `json:"h,omitempty"`       // resize 的新高度
	Ms     int     `json:"ms,omitempty"`      // longpress 持续时长 / wait 毫秒；0 取默认
}

// Assertion 是一条 P1 断言（backend-agnostic，基于 Snapshot 的树/矩形面）。
type Assertion struct {
	Kind  string   `json:"kind"`            // text | rect | attrs | exists | count | node
	Text  string   `json:"text,omitempty"`  // text：文本节点包含
	Node  string   `json:"node,omitempty"`  // 目标：gx-name / 节点 ID / kind（按 kind 匹配第一个）
	Attr  string   `json:"attr,omitempty"`  // attrs：属性名
	Value string   `json:"value,omitempty"` // attrs/rect/text 的期望值
	X     *float64 `json:"x,omitempty"`     // rect 期望坐标（指针区分未给）
	Y     *float64 `json:"y,omitempty"`
	W     *float64 `json:"w,omitempty"`
	H     *float64 `json:"h,omitempty"`
	Count *int     `json:"count,omitempty"` // count：期望节点数
	Tol   float64  `json:"tol,omitempty"`   // 数值容差，默认 1
}

// AssertResult 是单条断言结果。
type AssertResult struct {
	OK     bool   `json:"ok"`
	Kind   string `json:"kind"`
	Detail string `json:"detail"`
}

// DiffKind 区分 Golden Diff 的比对维度。
type DiffKind string

const (
	DiffKindPixels DiffKind = "pixels" // 像素级（截图像素差）
	DiffKindTree   DiffKind = "tree"   // 结构级（节点树/属性/矩形差）
)

// DiffEntry 是一条差异明细。
type DiffEntry struct {
	Path string `json:"path"` // 差异定位（像素坐标或树路径）
	Want string `json:"want"`
	Got  string `json:"got"`
}

// DiffResult 是 Golden Diff 结果。
type DiffResult struct {
	Kind     DiffKind    `json:"kind"`
	Equal    bool        `json:"equal"`
	Total    int         `json:"total,omitempty"`     // 比较总数（像素数/节点数）
	Mismatch int         `json:"mismatch,omitempty"`  // 不一致数
	Ratio    float64     `json:"ratio,omitempty"`     // mismatch/total
	MaxDelta float64     `json:"max_delta,omitempty"` // 像素最大通道差
	Entries  []DiffEntry `json:"entries,omitempty"`   // 前 N 条差异
	Error    string      `json:"error,omitempty"`
}

// Capabilities 描述一个后端适配器具备哪些探针能力。
// 三端能力不等（如 Rust 无截图 readback、Web 无 headless 原生窗口），
// 用能力声明让 CLI/AI 明确知道哪些动作可用，而不是静默失败。
type Capabilities struct {
	Backend    string `json:"backend"`
	Screenshot bool   `json:"screenshot"`
	Tree       bool   `json:"tree"`
	Layout     bool   `json:"layout"`
	Click      bool   `json:"click"`
	Input      bool   `json:"input"`
	Scroll     bool   `json:"scroll"`
	Key        bool   `json:"key"`
	Focus      bool   `json:"focus"`
	Notes      string `json:"notes,omitempty"`

	// ---- 平台输入能力（架构整改阶段 2）----
	// 未支持的能力必须显式为 false，并在 Unsupported 中给出原因；
	// 不允许把 Unsupported 当成 Pass。
	Keyboard      bool `json:"keyboard,omitempty"`
	Mouse         bool `json:"mouse,omitempty"`
	Touch         bool `json:"touch,omitempty"`
	IME           bool `json:"ime,omitempty"`
	NativeWindow  bool `json:"native_window,omitempty"`
	GPU           bool `json:"gpu,omitempty"`
	PixelReadback bool `json:"pixel_readback,omitempty"`

	// InputPath 声明 Apply 的事件路径，决定测试能证明什么：
	//   - "native-translation"：经过 Backend 原生输入转换（坐标→命中→事件→Host 分发）
	//   - "synthetic-tree"：直接向场景树派发合成事件，未经过原生链路
	// 只有 native-translation 可宣称"验证了完整 Backend 输入链路"。
	InputPath string `json:"input_path,omitempty"`

	// ---- Offscreen / Headless 能力声明（P0 基础设施）----
	// Headless：无真实显示器/桌面环境即可运行。
	Headless bool `json:"headless"`
	// Offscreen：完整布局+绘制且不呈现到真实屏幕，可读取渲染结果。
	Offscreen bool `json:"offscreen"`
	// RenderModes 明确列出本后端支持的离屏模式（cpu-raster / gpu-offscreen）。
	RenderModes []RenderMode `json:"render_modes,omitempty"`
	// AppLoading：能否加载真实 GX 应用（实现 AppDriver.LoadApp）。
	AppLoading bool `json:"app_loading"`
	// Readback：能否从离屏 Surface 读回像素做 Golden Diff。
	Readback bool `json:"readback"`
	// Unsupported 列出本后端明确无法在 Offscreen 下运行的能力及原因。
	Unsupported []string `json:"unsupported,omitempty"`
}

// Supports 报告能力声明是否包含指定能力名（大小写不敏感）。
// 用于 CLI/AI 在测试前判定"这是 Unsupported 而不是 Fail/Skip"。
func (c Capabilities) Supports(name string) bool {
	switch strings.ToLower(name) {
	case "screenshot":
		return c.Screenshot
	case "tree":
		return c.Tree
	case "layout":
		return c.Layout
	case "click":
		return c.Click
	case "input":
		return c.Input
	case "scroll":
		return c.Scroll
	case "key", "keyboard":
		return c.Key || c.Keyboard
	case "focus":
		return c.Focus
	case "touch":
		return c.Touch
	case "ime":
		return c.IME
	case "native_window":
		return c.NativeWindow
	case "gpu":
		return c.GPU
	case "pixel_readback", "readback":
		return c.PixelReadback || c.Readback
	case "offscreen":
		return c.Offscreen
	case "headless":
		return c.Headless
	case "app_loading":
		return c.AppLoading
	}
	return false
}

// Driver 是 backend-agnostic 探针驱动接口。三端各实现一个。
// 生命周期：Load → [Snapshot / Apply / Assert] × N → Close。
type Driver interface {
	// Name 返回后端名（skia/rust/web）。
	Name() string
	// Capabilities 声明本后端具备的能力。
	Capabilities() Capabilities
	// Load 装载场景树并开发一个会话（width/height 为 CSS 像素视口）。
	Load(root *gxscene.Node, width, height int) error
	// Snapshot 产出一次 P0 观测。opts 控制是否包含截图/树。
	Snapshot(opts SnapshotOpts) (*Snapshot, error)
	// Apply 执行一条 P1 交互指令。
	Apply(a Action) error
	// Close 释放后端资源。
	Close() error
}

// SnapshotOpts 控制 Snapshot 的产物范围。
type SnapshotOpts struct {
	Screenshot bool   `json:"screenshot"`  // 是否导出 PNG
	PNGPath    string `json:"png_path"`    // PNG 输出路径；空则由后端决定
	WithTree   bool   `json:"with_tree"`   // 是否包含结构化节点树+布局
	PropsLimit int    `json:"props_limit"` // 每节点保留的属性条数上限，0=默认
}

// Scene 是场景描述（可 JSON 序列化，供 CLI/AI 声明式构造 UI）。
// 与 threeway cases.json 的 node 结构一致，便于复用既有用例。
type Scene struct {
	Viewport []int     `json:"viewport"` // [w,h]
	Root     SceneNode `json:"root"`
}

// SceneNode 是声明式场景节点。kind=text 时读 text，否则读 props/children。
type SceneNode struct {
	Kind     string            `json:"kind"`
	Text     string            `json:"text,omitempty"`
	Props    map[string]string `json:"props,omitempty"`
	Name     string            `json:"name,omitempty"`
	Children []SceneNode       `json:"children,omitempty"`
}

// BuildScene 把声明式 SceneNode 转成 gxscene.Node 树（props 原样字符串透传）。
func BuildScene(n SceneNode) *gxscene.Node {
	node := &gxscene.Node{ID: nextSceneID()}
	if n.Kind == "text" {
		node.Type = gxscene.NodeText
		node.Text = n.Text
	} else {
		node.Type = gxscene.NodeDiv
		node.Kind = n.Kind
		if node.Kind == "" {
			node.Kind = "div"
		}
	}
	if len(n.Props) > 0 || n.Name != "" {
		node.Props = make(map[string]any, len(n.Props)+1)
		for k, v := range n.Props {
			node.Props[k] = v
		}
		if n.Name != "" {
			node.Props["gx-name"] = n.Name
		}
	}
	for _, c := range n.Children {
		node.Children = append(node.Children, BuildScene(c))
	}
	return node
}
