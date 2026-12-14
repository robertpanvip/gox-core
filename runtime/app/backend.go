// Package app 的 Backend 契约入口。
//
// 本文件是分散在 app.go / frame.go / dispatcher.go 的后端协议面的权威说明，
// 并引入可选的 Backend 注册表。契约类型（Window / FramePresenter / UIExecutor /
// Frame）本身定义在各自文件里，本文件不复制别名、不改变任何既有类型，
// 因此 host 与所有已实现后端零改动。
//
// # 两层契约模型（Contract + Adapter）
//
// Go 的 interface 只能约束 Go 类型；Rust 后端若以独立进程 / 动态库 / WASM
// 形式运行，无法直接实现一个 Go interface。因此契约显式分两层：
//
//	┌───────────────────── Backend Contract（本文件，Go-facing）──────────────────┐
//	│  Window            窗口生命周期：Open / Draw / Run / Close / Config        │
//	│  FramePresenter    可选：接收 Frame{Root,Changes,Version,FullSync} 提交    │
//	│  UIExecutor        可选：把绘制回调投递到正确 UI 执行环境                  │
//	│  FrameDispatcher   帧合并与派发策略                                        │
//	│  WindowConfig / Frame / Node / Change / 事件约定                           │
//	└────────────────────────────────────────────────────────────────────────────┘
//	          ▲ 实现                              ▲ 实现
//	          │                                    │
//	   Go Backend（如 backend/skia）        Go Adapter（cgo/WASM IPC stub）
//	   直接实现 Go interface              把 Contract 调用翻译成 Wire 调用
//	                                              │ Wire Contract（跨语言）
//	                                              ▼
//	                                   Rust Runtime（C ABI / 二进制协议 / 事件）
//
//	核心 app 只依赖 Contract 与注册表，不 import 任何具体后端实现；具体后端
//	由装配层（main / examples）通过 Register 注入。这样每个后端都能独立成仓：
//	  - gox                 核心：compiler + runtime + Contract + Registry
//	  - gox-backend-go      Go 原生实现（直接实现 Contract）
//	  - gox-backend-rust    Rust 实现（Go Adapter + Rust Runtime + Wire 协议）
//
// 依赖方向严格单向：后端 → host；host 永不反向依赖后端。
package app

import (
	"fmt"
	"io"
	"os"
	"sort"
	"sync"
)

// ---- 契约类型 ----
//
// 后端契约统一使用原始名字 Window / FramePresenter / UIExecutor / Frame，
// 不再另设 BackendXxx 别名——两套命名只会增加认知负担，且不提供任何额外能力。
//
// # Backend 注入：OpenWith 是基础，Register 是可选便利
//
// 核心架构只依赖 OpenWith(cfg, win)——装配层直接构造后端实例注入即可工作，
// 这是拆仓后各后端接入的基础机制。Register / OpenBackend 只是建立在 OpenWith
// 之上的可选便利层：便于按 cfg.Backend 名字集中装配。核心能力不依赖注册表。
// Register 允许同名覆盖（后注册者胜），因此注册顺序会影响 OpenBackend 最终选到的实现；
// 这是有意的替换机制，装配层应保证同名只注册一次或明确覆盖顺序。

// BackendFactory 构造一个后端实例。装配层实现它并注册到注册表。
// 传入的是已规范化的配置；工厂可据此选择具体窗口实现。
//
// Deprecated: 注册表（Register / OpenBackend）是遗留的窗口级装配便利层。新后端
// 请直接实现 Backend 接口并经 Use(backend) 注入，无需工厂与字符串注册。
type BackendFactory func(cfg WindowConfig) (Window, error)

// ---- Backend 接入接口（gx.use(Backend) 的注入点）----
//
// 接入层的后端可插拔走接口注入：app 只定义接口形状，具体后端实现它并在
// 装配处传入（app.Use(rb.NewBackend())）。核心不 import 任何具体后端，
// 也不做字符串分发——Use(接口值) 是唯一接入路径；注册表（Register /
// OpenBackend）是窗口级装配的遗留便利层，与接入层无关。

// Backend 是后端接入接口：接入层只依赖这个形状。
//
// 必需段只有 Name / NewWindow；其余的进程级能力按**可选能力接口**分段，
// 后端按需实现、Host 装配时探测（与 Window 的 UIExecutor / WindowBinder
// 同一模式）。这样接口不会做肥：没有某能力的后端不必返回假实现。
type Backend interface {
	// Name 返回后端标识（故障归因 Fault.Backend / 调试输出用）。
	Name() string
	// NewWindow 为一扇窗口创建 Window 实例。Host 多窗口下每窗调用一次，
	// 后端可据此为每窗分配独立资源（事件循环 / 渲染上下文）。
	// 返回的 Window 生命周期：Host 依次 Open → Draw → Run → Close。
	NewWindow(cfg WindowConfig) (Window, error)
}

// ---- Backend 可选能力段（按需实现 + Host 探测）----

// BackendInitializer 进程级生命周期钩子：首个窗口创建前 Init（每个 Backend
// 实例幂等一次），Host / Handle 全部关闭后 Shutdown。字体库预热、协议握手、
// 全局资源分配放这里；不需要的后端不实现即可。
type BackendInitializer interface {
	InitBackend() error
	ShutdownBackend()
}

// BackendInfo 是后端的静态描述（诊断输出 / 能力协商依据）。
type BackendInfo struct {
	Name     string // 后端名（同 Backend.Name()）
	Version  string // 后端版本串（如 "gxbackend-rust 0.3.0"）
	Protocol string // 渲染协议（如 "GRX3" / "GRX2" / "frame-callback"）
	Renderer string // 渲染器标识（如 "wgpu+glyphon" / "skia-cpu"）
}

// BackendDescriptor 能力接口：返回后端静态描述。Host 不解析内容，仅供
// 装配层诊断打印 / 上层按协议版本分支。
type BackendDescriptor interface {
	Describe() BackendInfo
}

// Capabilities 是后端运行期能力声明：装配层据此决定是否降级 / 告警。
// 声明 false 不代表功能禁用——后端仍可在 Open 时静默忽略不支持的配置。
type Capabilities struct {
	MultiWindow  bool // 单事件循环管理多窗口（P4 目标态）
	Transparent  bool // 透明 framebuffer（配合无边框做悬浮面板）
	Incremental  bool // 增量帧提交（FramePresenter / delta 协议）
	VSyncControl bool // 可编程 vsync（帧时钟硬件同步）

	// MousePassthrough 是「整窗或区域任一支持」的兼容位（旧消费者只读它）。
	// 精确能力请用 WindowPassthrough / RegionPassthrough：
	//   - WindowPassthrough：整窗级鼠标穿透（Linux/Windows/macOS 支持，Wayland 不支持）
	//   - RegionPassthrough：透明区域级穿透（XShape，仅 Linux/X11 支持）
	// 评审 P2：旧的单一布尔位无法表达「整窗支持、区域不支持」这类平台差异，
	// 上层据此误判会让 Windows/macOS 应用误用区域级穿透 API。
	MousePassthrough  bool // 兼容位：WindowPassthrough || RegionPassthrough
	WindowPassthrough bool // 整窗级鼠标穿透
	RegionPassthrough bool // 透明区域级鼠标穿透（XShape 命中形状）
}

// BackendCapabilities 能力接口：返回能力声明。
type BackendCapabilities interface {
	Capabilities() Capabilities
}

// backendAllowsMultiWindow 判定后端是否允许 Host 下开多扇窗口。
// 审查 P1：只有显式实现 BackendCapabilities 且声明 MultiWindow=false 的后端
// 才被拒绝多窗；未实现该接口的后端（含 nil / 测试桩 / 简单后端）一律放行，
// 保持向后兼容——很多轻量后端没有能力声明但多窗实际可用。
func backendAllowsMultiWindow(b Backend) bool {
	if b == nil {
		return true
	}
	bc, ok := b.(BackendCapabilities)
	if !ok {
		return true
	}
	return bc.Capabilities().MultiWindow
}

// registryBackend 是 Backend 的包内适配器：把注册表工厂包装成接口值，
// 只服务 Host.OpenBackendWindow（注册表便利层），不是接入路径——接入唯一
// 路径是 Use(接口值)。
type registryBackend struct {
	name    string
	factory BackendFactory
}

// Name 实现 Backend.Name。
func (b registryBackend) Name() string { return b.name }

// NewWindow 实现 Backend.NewWindow。
func (b registryBackend) NewWindow(cfg WindowConfig) (Window, error) {
	if b.factory == nil {
		return &HeadlessWindow{}, nil
	}
	return b.factory(cfg)
}

// 注意：registryBackend 刻意不实现 BackendCapabilities。注册表工厂签名只产
// Window，无法回溯到 Backend 的能力声明；若强行返回 MultiWindow=false 会误伤
// 实际支持多窗的注册后端。因此 OpenBackendWindow 路径对多窗能力保守放行，
// 精确检查由 Use(Backend) 直接注入路径承担（审查 P1）。

// ---- Backend 注册表 ----
//
// 核心只持有「名字 → 工厂」的映射，不 import 任何具体后端。装配层（main /
// examples）在启动时 Register 需要的后端，随后按 Config.Backend 选择。
// 這让后端可独立成仓：新增后端只需在装配层多一行 Register，核心零改动。

var registry = struct {
	mu   sync.RWMutex
	fact map[string]BackendFactory
}{fact: make(map[string]BackendFactory)}

// Register 注册一个命名后端工厂。重复注册同名会覆盖（后注册者胜），
// 便于装配层用自定义实现替换默认。name 非空且大小写敏感。
//
// Deprecated: 注册表是遗留的窗口级装配便利层。新后端请实现 Backend 接口，
// 经 Use(backend) 直接注入，无需字符串名字与工厂注册。
// 移除计划：本注册表入口（Register/OpenBackend/BackendFactory）将在下一个主版本
// 移除；新代码不得引用，不在其上扩展新能力。
func Register(name string, factory BackendFactory) error {
	if name == "" {
		return fmt.Errorf("app: Backend 名不能为空")
	}
	if factory == nil {
		return fmt.Errorf("app: Backend %q 的工厂不能为 nil", name)
	}
	registry.mu.Lock()
	registry.fact[name] = factory
	registry.mu.Unlock()
	return nil
}

// MustRegister 同 Register，但注册失败时 panic（适合初始化期确定性配置）。
//
// Deprecated: 同 Register，请改用 Use(backend) 接口注入。
func MustRegister(name string, factory BackendFactory) {
	if err := Register(name, factory); err != nil {
		panic(err)
	}
}

// Registered 报告指定名字是否已注册。
func Registered(name string) bool {
	registry.mu.RLock()
	_, ok := registry.fact[name]
	registry.mu.RUnlock()
	return ok
}

// Backends 返回已注册后端名的排序快照（供诊断/CLI 列举）。
func Backends() []string {
	registry.mu.RLock()
	out := make([]string, 0, len(registry.fact))
	for name := range registry.fact {
		out = append(out, name)
	}
	registry.mu.RUnlock()
	sort.Strings(out)
	return out
}

// lookupBackend 按名查注册表工厂（Host 多窗口装配用，不打开窗口）。
func lookupBackend(name string) (BackendFactory, bool) {
	registry.mu.RLock()
	f, ok := registry.fact[name]
	registry.mu.RUnlock()
	return f, ok
}

// headlessBackendImpl 是内置无头后端，实现 Backend 接口。
// 它把 HeadlessWindow 包装成可注入 app.Use 的接入值，让 core 自带示例与
// 测试无需引入外部后端即可走统一的 Use → Render → Run 入口；与 Open 一样
// 把场景树用 TextBackend 绘制到 Writer。
type headlessBackendImpl struct {
	out io.Writer // nil 表示丢弃输出（与 HeadlessWindow.Out 语义一致）
}

// HeadlessBackend 返回一个内置无头后端实例，供 app.Use(HeadlessBackend())
// 使用（GX 源码写 app.use(app.headlessBackend())）。输出的 Writer 可用
// WithHeadlessOutput 指定；默认写到 os.Stdout，与 Open 行为一致。
func HeadlessBackend() Backend { return headlessBackendImpl{out: os.Stdout} }

// WithHeadlessOutput 构造输出到指定 Writer 的无头后端，便于测试与离屏捕获。
func WithHeadlessOutput(w io.Writer) Backend { return headlessBackendImpl{out: w} }

// Name 实现 Backend.Name。
func (b headlessBackendImpl) Name() string { return "headless" }

// NewWindow 实现 Backend.NewWindow：每窗构造一个独立 HeadlessWindow。
func (b headlessBackendImpl) NewWindow(cfg WindowConfig) (Window, error) {
	return &HeadlessWindow{Out: b.out}, nil
}

// 编译期断言：内置无头后端满足 Backend 接入契约。
var _ Backend = headlessBackendImpl{}

// OpenBackend 按 cfg.Backend 从注册表选择后端并打开应用。
//
// "headless" 或空串走内置 HeadlessWindow（无需注册）；其余名字必须已 Register。
// Open / OpenWith 的行为不变——它们不查注册表，便于老代码零改动。
//
// Deprecated: 请改用 Use(backend) + Handle.Render，由 Host 统一装配后端；不再需要
// 按字符串名查注册表。本函数作为兼容入口保留，仍可工作。
func OpenBackend(cfg WindowConfig) (*App, error) {
	cfg = cfg.normalize()
	if cfg.Backend == "headless" {
		return Open(cfg)
	}
	registry.mu.RLock()
	factory, ok := registry.fact[cfg.Backend]
	registry.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("app: 未注册的 Backend %q（已注册: %v）", cfg.Backend, Backends())
	}
	win, err := factory(cfg)
	if err != nil {
		return nil, fmt.Errorf("app: 创建 Backend %q 失败: %w", cfg.Backend, err)
	}
	if win == nil {
		return nil, fmt.Errorf("app: Backend %q 的工厂返回 nil", cfg.Backend)
	}
	return OpenWith(cfg, win)
}
