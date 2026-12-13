package router

import (
	"math"
	"strings"
	"sync"
	"time"

	"github.com/robertpanvip/gox-core/runtime/signal"
)

// TransitionKind 是转场类型。
type TransitionKind string

const (
	// TransitionNone 不做转场，直接切页。
	TransitionNone TransitionKind = "none"
	// TransitionFade 淡入淡出（opacity 0→1），三端一致生效。
	TransitionFade TransitionKind = "fade"
	// TransitionSlide 滑动淡入。Web 端用 transform 原生落地；Skia/Rust 的
	// transform 目前未接入绘制，自动降级为 fade（仍保留 opacity 动画）。
	TransitionSlide TransitionKind = "slide"
)

// TransitionDirection 是滑动方向。
type TransitionDirection string

const (
	DirectionRight TransitionDirection = "right" // 从右侧滑入
	DirectionLeft  TransitionDirection = "left"
	DirectionUp    TransitionDirection = "up"
	DirectionDown  TransitionDirection = "down"
)

// Easing 是缓动函数类型。
type Easing string

const (
	EaseLinear Easing = "linear"
	EaseIn     Easing = "ease-in"
	EaseOut    Easing = "ease-out"
	EaseInOut  Easing = "ease-in-out"
)

// Scope 决定转场透明度写到哪一层，是两条互补落地路径的选择开关：
//   - ScopeGroup（默认）：opacity 只写稳定包装节点，靠后端 CSS opacity 组语义
//     （Skia/Rust 的 applyGroupOpacity）作用于子树。这是正解，语义最干净。
//   - ScopeSubtree：切页时把 opacity 显式写到页面子树每个节点，包装节点保持 1。
//     用于不实现组透明度的第三方/未来后端——不依赖渲染层能力也能 fade。
//
// 两者互斥：任一时刻只有一种写入路径，叠加不会产生 opacity 相乘（过淡）。
type Scope string

const (
	ScopeGroup   Scope = "group"
	ScopeSubtree Scope = "subtree"
)

// Transition 描述一次页面转场。
type Transition struct {
	Kind      TransitionKind      `gx:"kind"`
	Duration  time.Duration       `gx:"duration"`
	Easing    Easing              `gx:"easing"`
	Direction TransitionDirection `gx:"direction"`
	// Scope 选择透明度落地层（默认 ScopeGroup，见类型注释）。
	Scope Scope `gx:"scope"`

	// transform 是 slide 生成的 Web 变换串（内部字段，normalized 时填充）。
	transform string
}

// WithScope 返回设定透明度作用域的转场副本（链式配置，默认 ScopeGroup）。
func (t Transition) WithScope(s Scope) Transition {
	t.Scope = s
	return t
}

// DefaultTransition 返回默认转场：200ms 淡入淡出。
func DefaultTransition() Transition {
	return Transition{Kind: TransitionFade, Duration: 200 * time.Millisecond, Easing: EaseOut}.normalized()
}

// NoTransition 返回无转场配置。
func NoTransition() Transition {
	return Transition{Kind: TransitionNone}
}

// Fade 构造淡入淡出转场。
func Fade(d time.Duration) Transition {
	return Transition{Kind: TransitionFade, Duration: d, Easing: EaseOut}.normalized()
}

// Slide 构造滑动转场。
func Slide(d time.Duration, dir TransitionDirection) Transition {
	return Transition{Kind: TransitionSlide, Duration: d, Easing: EaseOut, Direction: dir}.normalized()
}

// normalized 补全默认值并生成 transform 串。
func (t Transition) normalized() Transition {
	if t.Kind == "" {
		t.Kind = TransitionFade
	}
	if t.Duration <= 0 {
		t.Duration = 200 * time.Millisecond
	}
	if t.Easing == "" {
		t.Easing = EaseOut
	}
	if t.Direction == "" {
		t.Direction = DirectionRight
	}
	if t.Scope == "" {
		t.Scope = ScopeGroup
	}
	if t.Kind == TransitionSlide {
		t.transform = slideTransform(t.Direction)
	}
	return t
}

// cssTransition 生成 Web 端 transition 样式值。fade/slide 都插值 opacity；
// slide 额外插值 transform（仅 Web 落地，Skia/Rust 忽略未消费的属性）。
func (t Transition) cssTransition() string {
	if t.Kind == TransitionNone {
		return ""
	}
	ease := string(t.Easing)
	props := "opacity"
	if t.Kind == TransitionSlide {
		props += ", transform"
	}
	ms := t.Duration.Milliseconds()
	if ms <= 0 {
		ms = 200
	}
	return props + " " + itoa(ms) + "ms " + ease
}

// slideTransform 按方向生成起始 transform（元素从该位置滑入到 0）。
func slideTransform(dir TransitionDirection) string {
	switch dir {
	case DirectionLeft:
		return "translateX(-24px)"
	case DirectionUp:
		return "translateY(-24px)"
	case DirectionDown:
		return "translateY(24px)"
	case DirectionRight:
		fallthrough
	default:
		return "translateX(24px)"
	}
}

// Sample 是转场的纯采样函数：给定进度 p(0..1)，返回缓动后的 opacity(0..1)。
// 这是转场动画的核心逻辑，纯函数、可独立单测。
func Sample(p float64, e Easing) float64 {
	if p <= 0 {
		return 0
	}
	if p >= 1 {
		return 1
	}
	switch e {
	case EaseIn:
		return p * p
	case EaseOut:
		return 1 - (1-p)*(1-p)
	case EaseInOut:
		if p < 0.5 {
			return 2 * p * p
		}
		return 1 - math.Pow(-2*p+2, 2)/2
	case EaseLinear:
		fallthrough
	default:
		return p
	}
}

// FrameScheduler 是可选的帧调度接口。宿主注入后，转场用平台帧（RAF /
// Choreographer）精确推进 opacity；未注入时用短定时器触发一次目标值切换，
// 由 Web CSS transition / Skia-Rust Animator 自行插值。
type FrameScheduler interface {
	// AfterFrame 在下一帧调用 fn，参数为当前单调时刻（毫秒）。
	AfterFrame(fn func(nowMS int64))
}

// transitionDriver 在切页时驱动 opacity signal 完成入场动画。
type transitionDriver struct {
	router  *Router
	opacity signal.Signal[float64]
	sched   FrameScheduler
	// post 把后台回调投递到 UI 线程（默认 signal.Safe）。可注入以便宿主使用
	// 专属 Runtime，也便于测试隔离全局状态。返回 false 表示投递失败/未初始化。
	post func(fn func()) bool
	mu   sync.Mutex
	gen  uint64 // 代次：并发导航时只有最新一次生效
}

func newTransitionDriver(r *Router) *transitionDriver {
	return &transitionDriver{router: r, opacity: r.opacitySig, post: defaultUIPoster}
}

// defaultUIPoster 把 signal.Safe 的 error 语义适配为投递器 bool 语义。
func defaultUIPoster(fn func()) bool { return signal.Safe(fn) == nil }

// SetUIPoster 注入后台回调到 UI 线程的投递器（nil 恢复默认 signal.Safe）。
// 生产 App 已通过 SetUIExecutor 桥接全局 poster，通常无需调用；宿主若使用
// 专属 signal.Runtime，可传 rt.Dispatch 的适配函数。
func (r *Router) SetUIPoster(post func(fn func()) bool) {
	if r.transition != nil {
		if post == nil {
			post = defaultUIPoster
		}
		r.transition.post = post
	}
}

// setOpacity 是透明度写入的统一出口。ScopeGroup 时只写 signal（包装节点消费，
// 靠后端组透明度作用于子树）；ScopeSubtree 时同时把值广播到页面子树每个节点，
// 包装节点保持 1，供不实现组透明度的后端兜底。两种模式互斥、不双重透明。
func (d *transitionDriver) setOpacity(v float64) {
	d.opacity(v)
	r := d.router
	if r == nil || r.trans.Scope != ScopeSubtree {
		return
	}
	r.propagateSubtreeOpacity(v)
}

// SetFrameScheduler 注入帧调度器（App 适配后可用平台 RAF 驱动）。
func (r *Router) SetFrameScheduler(s FrameScheduler) {
	if r.transition != nil {
		r.transition.sched = s
	}
}

// play 启动一次入场转场：先把 opacity 置 0（起点），然后在下一帧把它推到 1，
// 由后端 transition 插值出淡入效果。none 类型直接保持 1。
func (d *transitionDriver) play(t Transition) {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.gen++
	gen := d.gen
	d.mu.Unlock()

	if t.Kind == TransitionNone {
		d.setOpacity(1)
		return
	}

	// 起点：透明。写 0 会让稳定包装节点的 opacity 属性变化。
	d.setOpacity(0)

	advance := func() {
		d.mu.Lock()
		latest := d.gen == gen
		d.mu.Unlock()
		if latest {
			// 终点：不透明。Web 的 CSS transition / Skia-Rust Animator 会在
			// 这个目标变化上做插值；injected FrameScheduler 之外仅此一帧跳转。
			d.setOpacity(1)
		}
	}

	if d.sched != nil {
		// 帧调度器由宿主在 UI 帧线程调用 AfterFrame 回调，终点写回已在 UI 线程。
		d.sched.AfterFrame(func(int64) { advance() })
	} else {
		// 无帧调度器：延迟一帧长度后切到终点，让浏览器至少渲染过 opacity=0。
		//
		// 线程契约（评审 P1-1）：time.AfterFunc 在后台 goroutine 触发，而 opacity
		// 是响应式 Signal、ScopeSubtree 还会写 router 子树 map——两者都只能在 UI
		// Runtime 单线程写。旧实现在这里裸调 advance()，与宿主 UI 线程的 Step()
		// 并发写同一 Signal/map，go test -race 实测 23 处 data race（甚至可能
		// fatal error: concurrent map writes）。统一经 signal.Safe 投递回 UI 线程：
		//   - 生产 App：SetUIExecutor 已桥接全局 UI poster，终点写回在 UI 线程执行；
		//   - headless / 未注入 Runtime：Safe 返回 ErrUIRuntimeNotInitialized 且不
		//     执行闭包——此时转场本无视图可动画，由宿主显式 Step() 推进，无竞态。
		delay := t.Duration
		if delay <= 0 {
			delay = 16 * time.Millisecond
		}
		if delay > 32*time.Millisecond {
			delay = 16 * time.Millisecond // 只需跨过一帧，插值交给后端
		}
		time.AfterFunc(delay, func() { _ = d.post(advance) })
	}
}

// Step 由注入了 FrameScheduler 的宿主在每帧调用：按 elapsed/duration 采样
// opacity 并写回 signal，实现逐帧精确动画（不依赖后端 transition 插值）。
func (d *transitionDriver) Step(t Transition, elapsed time.Duration) {
	if d == nil || t.Kind == TransitionNone {
		return
	}
	p := float64(elapsed) / float64(t.Duration)
	d.setOpacity(Sample(p, t.Easing))
}

// itoa 是 strconv.Itoa 的轻量替代，避免为一行引入 fmt/strconv 依赖歧义。
func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return strings.TrimSpace(string(buf[i:]))
}
