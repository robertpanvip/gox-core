// Package router 提供 GoX 的三端统一路由内核。
//
// 设计要点：
//   - 纯 runtime 包，不依赖任何后端；路径状态用 signal，页切换用 gxscene 的
//     OpDynComp（动态组件插槽），与 app.Render 的响应式接线无缝对接。
//   - 路由表把 path 模式映射到「返回 *gxscene.Instance 的构造函数」，切换时按
//     模板身份比较：同页保状态、异页销毁重建（Solid <Dynamic> 语义）。
//   - 转场由 Transition 描述，切换路径时驱动一个 opacity signal；Web 端靠 CSS
//     transition 原生插值，Skia/Rust 靠各自 Animator 对 opacity 插值（fade 三端
//     一致生效）。slide 的 transform 仅 Web 落地，Skia/Rust 自动降级为 fade。
//
// 用法（.gx 或 Go）：
//
//	r := router.New()
//	r.Register("/", homeView)
//	r.Register("/about/:id", aboutView)
//	app.Render(func() any { return r.View() })
//	r.Navigate("/about/42") // 触发切页 + 转场
package router

import (
	"fmt"
	"strings"
	"sync"

	gxscene "github.com/robertpanvip/gox-core/runtime/scene"
	"github.com/robertpanvip/gox-core/runtime/signal"
)

// View 是一个页面视图构造函数：接收 Router（用 Param 读响应式参数），
// 返回页面根节点实例。
//
// 同一组件模板在参数变化时会被 OpDynComp 复用（保局部状态），因此页面里必须
// 用 r.Param("id")() 这样的 getter 读参数，而不是构造时的静态值——否则从
// /user/1 切到 /user/2 时旧子树不会更新。
type View func(r *Router) *gxscene.Instance

// Params 是从路径里解析出的命名参数（":id"）与查询串（?k=v）。
type Params map[string]string

// Get 读一个参数；缺失返回空串。
func (p Params) Get(key string) string {
	if p == nil {
		return ""
	}
	return p[key]
}

// Route 是一条路由规则。
type Route struct {
	Pattern string // 路径模式，如 "/"、"/user/:id"
	View    View
	parts   []string // 预切分的模式段（编译期缓存）
}

// entry 是历史栈里的一项。
type entry struct {
	path   string
	params Params
}

// Router 是路由内核。零值不可用，请用 New。
type Router struct {
	mu      sync.RWMutex
	routes  []Route
	stack   []entry
	idx     int
	initial string

	// pathSig 是当前完整路径（含 query）的响应式信号；切页由它驱动 OpDynComp。
	pathSig signal.Signal[string]
	// paramsSig 是当前参数的响应式信号。
	paramsSig signal.Signal[Params]
	// opacitySig 是转场透明度（0..1），挂在稳定的包装节点上供三端插值。
	opacitySig signal.Signal[float64]
	// trans 是当前转场配置。
	trans Transition

	viewInst   *gxscene.Instance
	viewOnce   sync.Once
	transition *transitionDriver
}

// New 创建一个路由器。可传 Option 定制初始路径/转场。
func New(opts ...Option) *Router {
	r := &Router{
		pathSig:    signal.New("/"),
		paramsSig:  signal.New(Params{}),
		opacitySig: signal.New[float64](1),
		trans:      DefaultTransition(),
		idx:        -1,
	}
	for _, o := range opts {
		o(r)
	}
	if r.initial == "" {
		r.initial = "/"
	}
	r.pathSig(r.initial)
	r.paramsSig(r.matchPath(r.initial).params)
	r.stack = []entry{{path: r.initial, params: r.paramsSig()}}
	r.idx = 0
	r.transition = newTransitionDriver(r)
	return r
}

// propagateSubtreeOpacity 把转场透明度写到页面子树所有节点（ScopeSubtree 模式）。
// 包装节点自身保持 1，避免与后端组透明度叠加导致 opacity 相乘。遍历 viewInst
// 整棵树（含稳定包装节点与其下 OpDynComp 挂载的当前页），对每个节点写 opacity 与
// transition（让 Web CSS / Skia-Rust Animator 在目标变化时插值）。
func (r *Router) propagateSubtreeOpacity(v float64) {
	if r.viewInst == nil {
		return
	}
	r.mu.RLock()
	t := r.trans
	r.mu.RUnlock()
	root := r.viewInst.Root()
	// 结构是 #root → [包装 div] → 当前页子树。包装节点自己不写（保持 1），
	// 只遍历它的 children（即页面子树），避免与组透明度叠加。
	var wrapper *gxscene.Node
	if len(root.Children) > 0 {
		wrapper = root.Children[0]
	}
	var walk func(n *gxscene.Node)
	walk = func(n *gxscene.Node) {
		if n == nil {
			return
		}
		if n.Props == nil {
			n.Props = map[string]any{}
		}
		n.Props["opacity"] = v
		if css := t.cssTransition(); css != "" {
			n.Props["transition"] = css
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	if wrapper != nil {
		for _, c := range wrapper.Children {
			walk(c)
		}
	}
}

// Register 注册一条路由。重复注册同一 Pattern 会覆盖旧规则。
func (r *Router) Register(pattern string, view View) {
	if !strings.HasPrefix(pattern, "/") {
		pattern = "/" + pattern
	}
	route := Route{Pattern: pattern, View: view, parts: splitPath(pattern)}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.routes {
		if r.routes[i].Pattern == pattern {
			r.routes[i] = route
			return
		}
	}
	r.routes = append(r.routes, route)
}

// Current 返回当前路径（含 query）。
func (r *Router) Current() string {
	return r.pathSig()
}

// Params 返回当前路由参数（含 query）的快照。
func (r *Router) Params() Params {
	return r.paramsSig()
}

// Param 返回一个响应式参数 getter。页面 View 里应写 r.Param("id")() 读取，
// 这样同一模板在参数变化（/user/1 → /user/2）时能保鲜——OpDynComp 会复用
// 旧子树，只有经由 signal 读取的值才会更新，静态快照不会。
func (r *Router) Param(key string) func() string {
	return func() string {
		return r.paramsSig()[key]
	}
}

// CanBack / CanForward 报告历史栈是否可回退/前进。
func (r *Router) CanBack() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.idx > 0
}

func (r *Router) CanForward() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.idx < len(r.stack)-1
}

// Navigate 导航到目标路径，压入历史栈（丢弃当前位置之后的前进记录）。
// 若目标不在路由表，仍会切换（渲染 fallback 错误页），便于统一处理 404。
func (r *Router) Navigate(path string) {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	r.mu.Lock()
	if r.idx >= 0 && r.idx < len(r.stack) && r.stack[r.idx].path == path {
		r.mu.Unlock()
		return // 同路径不重复导航
	}
	r.stack = append(r.stack[:r.idx+1], entry{path: path})
	r.idx = len(r.stack) - 1
	r.mu.Unlock()
	r.apply(path)
}

// Replace 替换当前历史项（不增加栈深度），常用于登录后的重定向。
func (r *Router) Replace(path string) {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	r.mu.Lock()
	if r.idx >= 0 && r.idx < len(r.stack) {
		r.stack[r.idx] = entry{path: path}
	}
	r.mu.Unlock()
	r.apply(path)
}

// Back 回退一项，返回是否发生了切换。
func (r *Router) Back() bool {
	r.mu.Lock()
	if r.idx <= 0 {
		r.mu.Unlock()
		return false
	}
	r.idx--
	path := r.stack[r.idx].path
	r.mu.Unlock()
	r.apply(path)
	return true
}

// Forward 前进一项，返回是否发生了切换。
func (r *Router) Forward() bool {
	r.mu.Lock()
	if r.idx >= len(r.stack)-1 {
		r.mu.Unlock()
		return false
	}
	r.idx++
	path := r.stack[r.idx].path
	r.mu.Unlock()
	r.apply(path)
	return true
}

// History 返回历史路径快照（从最早到最新）。
func (r *Router) History() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.stack))
	for _, e := range r.stack {
		out = append(out, e.path)
	}
	return out
}

// SetTransition 更新转场配置（对后续导航生效）。
func (r *Router) SetTransition(t Transition) {
	r.mu.Lock()
	r.trans = t.normalized()
	r.mu.Unlock()
}

// Transition 返回当前转场配置。
func (r *Router) TransitionConfig() Transition {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.trans
}

// apply 把路径写进 signal 并启动转场。signal 写入触发已接线的 OpDynComp
// effect 切页，同时 opacity 从 0 回升到 1 驱动淡入。
func (r *Router) apply(path string) {
	m := r.matchPath(path)
	r.pathSig(path)
	r.paramsSig(m.params)
	if r.transition != nil {
		r.transition.play(r.trans)
	}
	// ScopeSubtree：切页 effect 完成后再广播一次起点 opacity，确保新页子树
	// （OpDynComp 挂载的页面）拿到起始值；后续逐帧由 driver.Step 持续广播。
	r.mu.RLock()
	scope := r.trans.Scope
	r.mu.RUnlock()
	if scope == ScopeSubtree && r.viewInst != nil {
		r.propagateSubtreeOpacity(r.opacitySig())
	}
}

// matchPath 在路由表里找第一个匹配的 Pattern，解析命名参数与 query。
func (r *Router) matchPath(path string) struct {
	route  *Route
	params Params
} {
	pathOnly, query := splitQuery(path)
	seg := splitPath(pathOnly)
	r.mu.RLock()
	routes := make([]Route, len(r.routes))
	copy(routes, r.routes)
	r.mu.RUnlock()

	params := Params{}
	for i := range routes {
		rt := &routes[i]
		if len(rt.parts) != len(seg) {
			continue
		}
		ok := true
		for j, p := range rt.parts {
			if strings.HasPrefix(p, ":") {
				params[strings.TrimPrefix(p, ":")] = seg[j]
				continue
			}
			if p != seg[j] {
				ok = false
				break
			}
		}
		if ok {
			for k, v := range query {
				params[k] = v
			}
			return struct {
				route  *Route
				params Params
			}{rt, params}
		}
	}
	// 未匹配：保留 query 作为 params，route 为 nil（View 渲染 404）。
	for k, v := range query {
		params[k] = v
	}
	return struct {
		route  *Route
		params Params
	}{nil, params}
}

// View 返回路由的根实例。整个应用生命周期内调用一次即可（app.Render 的
// build 函数里）；内部是稳定的包装节点 + OpDynComp 当前页插槽。
//
// 包装节点承载 opacity / transition / transform 三个动态属性：路由切换时
// opacity signal 变化触发三端淡入；Web 端 transition 由 CSS 原生插值，
// Skia/Rust 由 Animator 对 opacity 插值。
func (r *Router) View() *gxscene.Instance {
	r.viewOnce.Do(func() {
		tpl := gxscene.Template{
			Ops: []gxscene.Op{
				{Code: gxscene.OpElem, Arg: "div"},
				{Code: gxscene.OpDynAttr, Key: "style", Slot: 0},
				{Code: gxscene.OpDynComp, Slot: 1},
				{Code: gxscene.OpClose},
			},
			N: 2,
		}
		r.viewInst = gxscene.Render(tpl,
			r.styleGetter,
			r.pageGetter,
		)
	})
	return r.viewInst
}

// styleGetter 生成包装节点的 style map：opacity + transition（+ Web 的 transform）。
// 用 map 让 setStyleValue 逐键下发，Web 走 style.setProperty，Skia/Rust 走 parseStyle。
func (r *Router) styleGetter() any {
	r.mu.RLock()
	t := r.trans
	r.mu.RUnlock()
	// ScopeSubtree 时包装节点保持不透明——透明度已由 propagateSubtreeOpacity
	// 写到子树每个节点；若包装节点也写，组透明度后端会相乘导致过淡。
	opacity := r.opacitySig()
	if t.Scope == ScopeSubtree {
		opacity = 1
	}
	style := map[string]any{
		"opacity":    opacity,
		"transition": t.cssTransition(),
	}
	if t.Kind == TransitionSlide && t.transform != "" {
		style["transform"] = t.transform
	}
	return style
}

// pageGetter 返回当前页实例，供 OpDynComp 按模板身份切换。
func (r *Router) pageGetter() any {
	path := r.pathSig()
	m := r.matchPath(path)
	if m.route == nil || m.route.View == nil {
		return r.notFound()
	}
	return m.route.View(r)
}

// notFound 生成 404 占位页。
func (r *Router) notFound() *gxscene.Instance {
	msg := "404 Not Found: " + r.pathSig()
	return gxscene.Render(gxscene.Template{
		Ops: []gxscene.Op{
			{Code: gxscene.OpElem, Arg: "div"},
			{Code: gxscene.OpAttr, Key: "class", Arg: "gx-router-404"},
			{Code: gxscene.OpChildText, Arg: msg},
			{Code: gxscene.OpClose},
		},
	})
}

// splitPath 去掉首尾斜杠后按 "/" 切分；根路径返回空切片。
func splitPath(p string) []string {
	p = strings.Trim(p, "/")
	if p == "" {
		return []string{}
	}
	parts := strings.Split(p, "/")
	out := make([]string, 0, len(parts))
	for _, s := range parts {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// splitQuery 拆分路径与查询串。
func splitQuery(path string) (string, Params) {
	if i := strings.IndexByte(path, '?'); i >= 0 {
		q := path[i+1:]
		path = path[:i]
		params := Params{}
		for _, kv := range strings.Split(q, "&") {
			if kv == "" {
				continue
			}
			parts := strings.SplitN(kv, "=", 2)
			k := parts[0]
			v := ""
			if len(parts) > 1 {
				v = parts[1]
			}
			params[k] = v
		}
		return path, params
	}
	return path, Params{}
}

// String 实现 fmt.Stringer，便于调试。
func (r *Router) String() string {
	return fmt.Sprintf("Router(current=%q, history=%v)", r.Current(), r.History())
}

// Option 定制 Router。
type Option func(*Router)

// WithInitialPath 设置初始路径（默认 "/"）。
func WithInitialPath(path string) Option {
	return func(r *Router) { r.initial = path }
}

// WithTransition 设置初始转场配置。
func WithTransition(t Transition) Option {
	return func(r *Router) { r.trans = t.normalized() }
}
