package router

import (
	"strings"
	"testing"
	"time"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
)

// mkView 生成一个带标识文本的页面构造函数，便于断言当前渲染的是哪页。
func mkView(label string) View {
	return func(r *Router) *scene.Instance {
		return scene.Render(scene.Template{
			Ops: []scene.Op{
				{Code: scene.OpElem, Arg: "div"},
				{Code: scene.OpAttr, Key: "class", Arg: label},
				{Code: scene.OpChildText, Arg: label},
				{Code: scene.OpClose},
			},
		})
	}
}

func TestRegisterAndCurrent(t *testing.T) {
	r := New(WithTransition(NoTransition()))
	r.Register("/", mkView("home"))
	r.Register("/about", mkView("about"))

	if got := r.Current(); got != "/" {
		t.Fatalf("初始路径 = %q, 期望 /", got)
	}
	if !r.viewTextHas("home") {
		t.Fatalf("初始应渲染 home: %s", r.renderText())
	}
	r.Navigate("/about")
	r.viewInst.Update() // 真实 app 由 effect 自动触发，headless 测试手动驱动
	if got := r.Current(); got != "/about" {
		t.Fatalf("导航后路径 = %q", got)
	}
	if !r.viewTextHas("about") {
		t.Fatalf("导航后应渲染 about: %s", r.renderText())
	}
}

func TestNamedParams(t *testing.T) {
	r := New(WithTransition(NoTransition()))
	r.Register("/user/:id", func(r *Router) *scene.Instance {
		id := r.Param("id")
		return scene.Render(scene.Template{
			Ops: []scene.Op{
				{Code: scene.OpElem, Arg: "div"},
				{Code: scene.OpDynChild, Slot: 0},
				{Code: scene.OpClose},
			},
			N: 1,
		}, func() any { return id() })
	})
	r.Navigate("/user/42")
	if got := r.Params().Get("id"); got != "42" {
		t.Fatalf("id = %q, 期望 42", got)
	}
	if !r.viewTextHas("42") {
		t.Fatalf("应渲染参数 42: %s", r.renderText())
	}
}

func TestQueryParams(t *testing.T) {
	r := New(WithTransition(NoTransition()))
	r.Register("/search", mkView("search"))
	r.Navigate("/search?q=hello&page=2")
	p := r.Params()
	if p.Get("q") != "hello" || p.Get("page") != "2" {
		t.Fatalf("query 参数错误: %v", p)
	}
}

func TestHistoryBackForward(t *testing.T) {
	r := New(WithTransition(NoTransition()))
	r.Register("/", mkView("home"))
	r.Register("/a", mkView("a"))
	r.Register("/b", mkView("b"))

	if r.CanBack() || r.CanForward() {
		t.Fatal("初始不应可回退/前进")
	}
	r.Navigate("/a")
	r.Navigate("/b")
	if !r.CanBack() {
		t.Fatal("导航两次后应可回退")
	}
	if r.CanForward() {
		t.Fatal("导航到末尾不应可前进")
	}
	if h := r.History(); len(h) != 3 || h[2] != "/b" {
		t.Fatalf("历史 = %v", h)
	}

	if !r.Back() || r.Current() != "/a" {
		t.Fatalf("Back 后路径 = %q", r.Current())
	}
	if !r.CanForward() {
		t.Fatal("Back 后应可前进")
	}
	if !r.Forward() || r.Current() != "/b" {
		t.Fatalf("Forward 后路径 = %q", r.Current())
	}
}

func TestTruncateForwardOnNavigate(t *testing.T) {
	r := New(WithTransition(NoTransition()))
	r.Register("/", mkView("home"))
	r.Register("/a", mkView("a"))
	r.Register("/b", mkView("b"))
	r.Register("/c", mkView("c"))
	r.Navigate("/a")
	r.Navigate("/b")
	r.Back() // 回到 /a，前进栈有 /b
	r.Navigate("/c")
	if r.CanForward() {
		t.Fatal("导航后应丢弃前进记录")
	}
	if h := r.History(); len(h) != 3 || h[2] != "/c" {
		t.Fatalf("历史 = %v", h)
	}
}

func TestReplace(t *testing.T) {
	r := New(WithTransition(NoTransition()))
	r.Register("/", mkView("home"))
	r.Register("/login", mkView("login"))
	r.Register("/dash", mkView("dash"))
	r.Navigate("/login")
	r.Replace("/dash")
	if h := r.History(); len(h) != 2 || h[1] != "/dash" {
		t.Fatalf("Replace 不应增加栈深度: %v", h)
	}
	if r.Current() != "/dash" {
		t.Fatalf("Replace 后路径 = %q", r.Current())
	}
}

func TestDuplicateNavigateIgnored(t *testing.T) {
	r := New(WithTransition(NoTransition()))
	r.Register("/", mkView("home"))
	r.Navigate("/")
	if h := r.History(); len(h) != 1 {
		t.Fatalf("同路径重复导航应忽略: %v", h)
	}
}

func TestNotFound(t *testing.T) {
	r := New(WithTransition(NoTransition()))
	r.Register("/", mkView("home"))
	r.Navigate("/missing")
	if !strings.Contains(r.renderText(), "404") {
		t.Fatalf("未匹配路径应渲染 404: %s", r.renderText())
	}
}

func TestInitialPath(t *testing.T) {
	r := New(WithInitialPath("/a"), WithTransition(NoTransition()))
	r.Register("/a", mkView("a"))
	if r.Current() != "/a" || !r.viewTextHas("a") {
		t.Fatalf("初始路径错误: %q %s", r.Current(), r.renderText())
	}
}

func TestParamReactiveOnSameTemplate(t *testing.T) {
	// 同一 View 模板，参数变化应保鲜（经 Param getter + signal）。
	r := New(WithTransition(NoTransition()))
	r.Register("/user/:id", func(r *Router) *scene.Instance {
		id := r.Param("id")
		return scene.Render(scene.Template{
			Ops: []scene.Op{
				{Code: scene.OpElem, Arg: "div"},
				{Code: scene.OpDynChild, Slot: 0},
				{Code: scene.OpClose},
			},
			N: 1,
		}, func() any { return "id=" + id() })
	})
	r.Navigate("/user/1")
	if !r.viewTextHas("id=1") {
		t.Fatalf("首次应渲染 id=1: %s", r.renderText())
	}
	r.Navigate("/user/2")
	r.viewInst.Update()
	if !r.viewTextHas("id=2") || r.viewTextHas("id=1") {
		t.Fatalf("参数变化后应更新为 id=2: %s", r.renderText())
	}
}

// viewTextHas 用 TextBackend 渲染检查文本节点（带引号的叶子文本，
// 避免误匹配 opacity="1" 这类属性值）。
func (r *Router) viewTextHas(s string) bool {
	return strings.Contains(r.renderText(), `"`+s+`"`)
}

func (r *Router) renderText() string {
	return (scene.TextBackend{}).Paint(r.View().Root())
}

// ---------- 转场状态机 ----------

func TestSampleEasing(t *testing.T) {
	cases := []struct {
		e    Easing
		p    float64
		want float64
	}{
		{EaseLinear, 0, 0},
		{EaseLinear, 0.5, 0.5},
		{EaseLinear, 1, 1},
		{EaseIn, 0.5, 0.25},
		{EaseOut, 0.5, 0.75},
	}
	for _, c := range cases {
		got := Sample(c.p, c.e)
		if diff := got - c.want; diff > 0.001 || diff < -0.001 {
			t.Errorf("Sample(%v,%s) = %v, 期望 %v", c.p, c.e, got, c.want)
		}
	}
	// in-out 对称
	if got := Sample(0.25, EaseInOut); got > 0.125+0.001 || got < 0.125-0.001 {
		t.Errorf("Sample(0.25,ease-in-out) = %v", got)
	}
	if got := Sample(0.75, EaseInOut); got < 0.875-0.001 {
		t.Errorf("Sample(0.75,ease-in-out) = %v", got)
	}
}

func TestTransitionNormalize(t *testing.T) {
	tr := Transition{Kind: TransitionSlide, Duration: 300 * time.Millisecond}.normalized()
	if tr.Easing == "" || tr.Direction == "" || tr.transform == "" {
		t.Fatalf("normalize 未补默认: %+v", tr)
	}
	css := tr.cssTransition()
	if !strings.Contains(css, "opacity") || !strings.Contains(css, "transform") || !strings.Contains(css, "300ms") {
		t.Fatalf("slide css = %q", css)
	}
	none := NoTransition().cssTransition()
	if none != "" {
		t.Fatalf("none 转场不应有 transition: %q", none)
	}
}

func TestTransitionOpacitySignal(t *testing.T) {
	// 用注入的帧调度器精确控制，验证 play 把 opacity 从 0 推到 1。
	r := New(WithTransition(Fade(100 * time.Millisecond)))
	sched := &manualScheduler{}
	r.SetFrameScheduler(sched)
	r.Register("/", mkView("home"))
	r.Register("/a", mkView("a"))

	r.Navigate("/a")
	if got := r.opacitySig(); got != 0 {
		t.Fatalf("导航后 opacity 起点应为 0, 得到 %v", got)
	}
	sched.fire()
	if got := r.opacitySig(); got != 1 {
		t.Fatalf("下一帧后 opacity 应为 1, 得到 %v", got)
	}
}

func TestTransitionStep(t *testing.T) {
	r := New(WithTransition(Fade(100 * time.Millisecond)))
	tr := r.transition
	tr.Step(Fade(100*time.Millisecond), 50*time.Millisecond)
	got := r.opacitySig()
	if got < 0.7 || got > 0.8 {
		t.Fatalf("Step 半程 opacity = %v, 期望约 0.75", got)
	}
}

// ---------- 转场作用域（方案 B：子树广播兜底）----------

// TestScopeGroupDefault：默认作用域是 group，opacity 只写包装节点。
func TestScopeGroupDefault(t *testing.T) {
	r := New(WithTransition(Fade(100 * time.Millisecond)))
	if got := r.trans.Scope; got != ScopeGroup {
		t.Fatalf("默认 scope = %q, 期望 group", got)
	}
	r.Register("/", mkView("home"))
	r.View()
	r.Navigate("/a")
	wrapper := r.View().Root().Children[0]
	if _, ok := wrapper.Props["opacity"]; !ok {
		t.Fatal("ScopeGroup 包装节点应带 opacity")
	}
}

// TestScopeSubtreeBroadcast：subtree 模式把 opacity 写到子树每个节点，
// 包装节点保持 1（不与组透明度相乘）。
func TestScopeSubtreeBroadcast(t *testing.T) {
	r := New(WithTransition(Fade(100 * time.Millisecond).WithScope(ScopeSubtree)))
	r.Register("/", mkView("home"))
	r.Register("/a", func(r *Router) *scene.Instance {
		return scene.Render(scene.Template{Ops: []scene.Op{
			{Code: scene.OpElem, Arg: "div"},
			{Code: scene.OpAttr, Key: "bg", Arg: "#ff0000"},
			{Code: scene.OpElem, Arg: "div"},
			{Code: scene.OpChildText, Arg: "sub"},
			{Code: scene.OpClose},
			{Code: scene.OpClose},
		}})
	})
	root := r.View().Root() // 先建树，driver 才能遍历子树
	r.Navigate("/a")
	r.View().Update() // 触发 OpDynComp 挂载完整新页子树
	// 模拟逐帧推进（真实 app 由 FrameScheduler 驱动）：Step 会把当前 opacity
	// 广播到已完整挂载的子树每个节点。
	r.transition.Step(r.trans, 50*time.Millisecond)

	wrapper := root.Children[0]
	if got, _ := wrapper.Props["opacity"].(string); got != "1" {
		t.Fatalf("ScopeSubtree 包装节点 opacity 应保持 1, got %v", wrapper.Props["opacity"])
	}
	// 子树每个节点（页面根 + 内层 div + 文本）都应拿到广播的 opacity。
	var found int
	var walk func(*scene.Node)
	walk = func(n *scene.Node) {
		if n == nil {
			return
		}
		if v, ok := n.Props["opacity"]; ok {
			if _, ok := v.(float64); ok {
				found++
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	for _, c := range wrapper.Children {
		walk(c)
	}
	if found < 2 {
		t.Fatalf("ScopeSubtree 应把 opacity 广播到子树节点（≥2），实际 %d", found)
	}
}

// TestTransitionFallbackPostsToUI 固化 P1-1 修复：无帧调度器时，AfterFunc 的
// 终点写回必须经 signal.Safe 投递到 UI Runtime，不得在后台 goroutine 裸写
// Signal/map（旧实现与宿主 Step() 并发写，go test -race 实测 23 处 data race）。
// 这里注入一个捕获型 poster 模拟 UI Runtime，断言终点写回经投递后可执行。
func TestTransitionFallbackPostsToUI(t *testing.T) {
	posted := make(chan func(), 4)

	r := New(WithTransition(Fade(20 * time.Millisecond)))
	// 注入专属投递器捕获终点写回，隔离全局 poster 状态（其他测试的 AfterFunc
	// 走各自 Router 的默认 signal.Safe，不会进到这里）。
	r.SetUIPoster(func(fn func()) bool { posted <- fn; return true })
	r.Register("/", mkView("home"))
	r.Register("/a", mkView("a"))

	r.Navigate("/a") // 无 sched → play 挂一个 time.AfterFunc(16ms)
	if got := r.opacitySig(); got != 0 {
		t.Fatalf("导航后 opacity 起点应为 0, 得到 %v", got)
	}

	// AfterFunc 到期后应把 advance 闭包投递给 UI Runtime，而非在后台裸写。
	select {
	case fn := <-posted:
		fn() // 模拟 UI Runtime 线程执行
	case <-time.After(2 * time.Second):
		t.Fatal("AfterFunc 终点写回未经 UI 投递器投递（后台裸写？）")
	}
	if got := r.opacitySig(); got != 1 {
		t.Fatalf("投递执行后 opacity 终点应为 1, 得到 %v", got)
	}
}

// manualScheduler 是可测试的帧调度器。
type manualScheduler struct {
	cbs []func(int64)
}

func (m *manualScheduler) AfterFrame(fn func(int64)) { m.cbs = append(m.cbs, fn) }
func (m *manualScheduler) fire() {
	cbs := m.cbs
	m.cbs = nil
	for _, fn := range cbs {
		fn(time.Now().UnixMilli())
	}
}
