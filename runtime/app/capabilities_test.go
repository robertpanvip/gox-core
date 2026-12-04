package app_test

import (
	"testing"

	appapi "github.com/robertpanvip/gox-core/runtime/app"
	scene "github.com/robertpanvip/gox-core/runtime/scene"
)

// capableWindow 是一个实现了可选 Focuser/Measurer 的测试窗口。
type capableWindow struct {
	countingWindow
	lastFocus  scene.NodeID
	focusCalls int // 记录 Focus 被调用次数（挂载即聚焦 E2E 断言用）
	measure    map[scene.NodeID]struct{ w, h float32 }
}

func (w *capableWindow) Focus(id scene.NodeID) {
	w.lastFocus = id
	w.focusCalls++
}
func (w *capableWindow) Measure(id scene.NodeID) (float32, float32, bool) {
	r, ok := w.measure[id]
	if !ok {
		return 0, 0, false
	}
	return r.w, r.h, true
}

func newCapableWindow() *capableWindow {
	return &capableWindow{measure: map[scene.NodeID]struct{ w, h float32 }{}}
}

// stylingWindow 是实现了可选 ComputedStyler 的测试窗口。
type stylingWindow struct {
	countingWindow
	lastID    scene.NodeID
	lastState string
	values    map[string]string
}

func (w *stylingWindow) ComputedStyle(id scene.NodeID, state string) map[string]string {
	w.lastID, w.lastState = id, state
	return w.values
}

// TestRefElementComputedStyle 端到端验证：实现 ComputedStyler 后，ref 句柄的
// el.getComputedStyle() 优先读后端权威值，并收到规整后的伪状态；后端放弃（nil）
// 时回退到节点 Props 的声明样式。
func TestRefElementComputedStyle(t *testing.T) {
	win := &stylingWindow{values: map[string]string{"bg": "rgb(9,8,7)", "font-size": "16"}}
	app, err := appapi.OpenWith(appapi.DefaultConfig(), win)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	var el *scene.Element
	tpl := scene.Template{Ops: []scene.Op{
		{Code: scene.OpElem, Arg: "div"},
		{Code: scene.OpDynAttr, Key: "style", Slot: 0},
		{Code: scene.OpRef, Slot: 1},
		{Code: scene.OpClose},
	}, N: 2}
	st := scene.Style{Bg: "#fff", Color: "#000"}
	if err := app.Render(func() any {
		return scene.Render(tpl,
			func() any { return st },
			func() any { return func(e *scene.Element) { el = e } },
		)
	}); err != nil {
		t.Fatal(err)
	}
	if el == nil {
		t.Fatal("ref 未收到 Element 句柄")
	}

	// 能力命中：读后端值，state 规整为 hover。
	cs := el.GetComputedStyle(":hover")
	if got := cs.GetPropertyValue("bg"); got != "rgb(9,8,7)" {
		t.Fatalf("应读后端权威值，got %q", got)
	}
	if win.lastState != "hover" {
		t.Fatalf("后端应收到规整后的 state=hover，got %q", win.lastState)
	}
	if win.lastID == scene.NoNode {
		t.Fatal("后端能力应收到已分配的节点 ID（非 NoNode）")
	}

	// 后端放弃：回退到 Props 声明值，仍可用。
	win.values = nil
	fallback := el.GetComputedStyle()
	if got := fallback.GetPropertyValue("bg"); got != "#fff" {
		t.Fatalf("后端放弃时应回退 Props，got %q", got)
	}
}

// TestComputedStyleNoCapability 验证非 ComputedStyler 后端（含 headless）
// 零改动：getComputedStyle 走 Props 回退，不 panic、不返回 nil。
func TestComputedStyleNoCapability(t *testing.T) {
	win := &countingWindow{}
	app, err := appapi.OpenWith(appapi.DefaultConfig(), win)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	var el *scene.Element
	tpl := scene.Template{Ops: []scene.Op{
		{Code: scene.OpElem, Arg: "div"},
		{Code: scene.OpDynAttr, Key: "style", Slot: 0},
		{Code: scene.OpRef, Slot: 1},
		{Code: scene.OpClose},
	}, N: 2}
	st := scene.Style{Bg: "#123456"}
	if err := app.Render(func() any {
		return scene.Render(tpl,
			func() any { return st },
			func() any { return func(e *scene.Element) { el = e } },
		)
	}); err != nil {
		t.Fatal(err)
	}
	cs := el.GetComputedStyle()
	if cs == nil || cs.GetPropertyValue("bg") != "#123456" {
		t.Fatalf("非 ComputedStyler 后端应回退 Props，got %+v", cs)
	}
}

// TestMeasureBackfill 验证 App.Measure 登记的异步读取在下一帧 Draw 后回填真实布局。
func TestMeasureBackfill(t *testing.T) {
	win := newCapableWindow()
	app, err := appapi.OpenWith(appapi.DefaultConfig(), win)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if err := app.Render(func() any { return helloInst() }); err != nil {
		t.Fatal(err)
	}

	id := scene.NodeID(12345)
	win.measure[id] = struct{ w, h float32 }{200, 80}
	got := false
	app.Measure(id, func(w, h float32) {
		got = true
		if w != 200 || h != 80 {
			t.Fatalf("应回填 200x80，got (%v,%v)", w, h)
		}
	})
	if got {
		t.Fatal("登记后不应立即回调（需等帧后回填）")
	}
	if err := app.DrawNow(); err != nil {
		t.Fatal(err)
	}
	if !got {
		t.Fatal("帧后应回填 callback")
	}
}

// TestMeasureNoMeasurer 验证非 Measurer 后端（含 headless）零改动且以 (0,0) 回填，
// 不悬挂调用方。
func TestMeasureNoMeasurer(t *testing.T) {
	win := &countingWindow{}
	app, err := appapi.OpenWith(appapi.DefaultConfig(), win)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if err := app.Render(func() any { return helloInst() }); err != nil {
		t.Fatal(err)
	}

	called := false
	app.Measure(scene.NodeID(7), func(w, h float32) {
		called = true
		if w != 0 || h != 0 {
			t.Fatalf("非 Measurer 后端应回填 (0,0)，got (%v,%v)", w, h)
		}
	})
	if err := app.DrawNow(); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("非 Measurer 后端也必须回填，不能悬挂 callback")
	}
	// 普通 Window 仍正常绘制。
	if win.draws < 1 {
		t.Fatal("非 Measurer 后端应正常 Draw")
	}
}

// TestRefElementFocusAndMeasure 端到端验证：ref 句柄拿到 Element，Focus 经 Focuser
// 下发到后端；Measure 经 Measurer 在帧后回填。组件子树/普通后端零改动。
func TestRefElementFocusAndMeasure(t *testing.T) {
	win := newCapableWindow()
	app, err := appapi.OpenWith(appapi.DefaultConfig(), win)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	var el *scene.Element
	tpl := scene.Template{Ops: []scene.Op{
		{Code: scene.OpElem, Arg: "input"},
		{Code: scene.OpRef, Slot: 0},
		{Code: scene.OpClose},
	}, N: 1}
	if err := app.Render(func() any {
		return scene.Render(tpl, func() any {
			return func(e *scene.Element) { el = e }
		})
	}); err != nil {
		t.Fatal(err)
	}
	if el == nil {
		t.Fatal("ref 未收到 Element 句柄")
	}

	// Focus 能力：验证后端收到的 ID 与句柄内部节点一致。
	if !el.Focus() {
		t.Fatal("实现 Focuser 后 Focus 应返回 true")
	}
	if win.lastFocus == scene.NoNode {
		t.Fatal("Focus 未下发到后端")
	}

	// Measure 能力：后端有该节点布局 → BoundingClientRect 同步读到。
	// 用句柄内部 ID 注册布局（通过 Focus 下发的 ID 即节点 ID）。
	win.measure[win.lastFocus] = struct{ w, h float32 }{150, 30}
	r := el.BoundingClientRect()
	if r.Width != 150 || r.Height != 30 {
		t.Fatalf("BoundingClientRect 应为 150x30，got %+v", r)
	}
}

// TestMeasureHookAfterRender 验证 ref 句柄的 el.Measure 走 App 的 pending 回填：
// 同步拿不到布局时登记，DrawNow 后才回填。
func TestMeasureHookAfterRender(t *testing.T) {
	win := newCapableWindow()
	app, err := appapi.OpenWith(appapi.DefaultConfig(), win)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	var el *scene.Element
	tpl := scene.Template{Ops: []scene.Op{
		{Code: scene.OpElem, Arg: "img"},
		{Code: scene.OpRef, Slot: 0},
		{Code: scene.OpClose},
	}, N: 1}
	if err := app.Render(func() any {
		return scene.Render(tpl, func() any {
			return func(e *scene.Element) { el = e }
		})
	}); err != nil {
		t.Fatal(err)
	}

	// 无该节点布局：Measure 走 afterDraw 钩子登记。
	got := false
	el.Measure(func(w, h float32) {
		got = true
		if w != 0 || h != 0 {
			t.Fatalf("无布局时应回填 (0,0)，got (%v,%v)", w, h)
		}
	})
	if got {
		t.Fatal("登记后不应立即回填")
	}
	if err := app.DrawNow(); err != nil {
		t.Fatal(err)
	}
	if !got {
		t.Fatal("帧后应回填 el.Measure 的 callback")
	}
}

// TestFocusOnMountFlushedAfterFirstFrame 验证「挂载即聚焦」：ref 回调在 build 期
// 调用 el.Focus()（早于能力注入），请求应入队，并在 App.Render 的首帧 Present
// 之后补执行，使后端真正收到 Focus（Issue 1 回归）。
//
// 修复前：ref 期 caps.focus==nil，Focus 直接 return false 丢弃，focusCalls 恒为 0。
// 修复后：入队 → 首帧绘制后 FlushPendingFocus → focusCalls=1, lastFocus=目标节点。
func TestFocusOnMountFlushedAfterFirstFrame(t *testing.T) {
	win := newCapableWindow()
	app, err := appapi.OpenWith(appapi.DefaultConfig(), win)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	tpl := scene.Template{Ops: []scene.Op{
		{Code: scene.OpElem, Arg: "canvas"},
		{Code: scene.OpRef, Slot: 0},
		{Code: scene.OpClose},
	}, N: 1}
	var canvasEl *scene.Element
	refFocusReturn := true
	if err := app.Render(func() any {
		return scene.Render(tpl, func() any {
			// 这是 build 期的 ref 回调——正是 issue 描述的时序陷阱现场。
			return func(e *scene.Element) {
				canvasEl = e
				refFocusReturn = e.Focus() // 期望 false（入队不算落焦）
			}
		})
	}); err != nil {
		t.Fatal(err)
	}
	if canvasEl == nil {
		t.Fatal("ref 未收到 Element 句柄")
	}
	// 返回值契约：入队不算落焦，ref 期 Focus 仍返回 false。
	if refFocusReturn {
		t.Fatal("ref 期 Focus 应返回 false（入队不算落焦），否则返回值契约被破坏")
	}
	// 核心断言：首帧后焦点请求被补执行，后端确实收到一次 Focus。
	if win.focusCalls != 1 {
		t.Fatalf("挂载即聚焦应在首帧后补执行 1 次，实际 focusCalls=%d", win.focusCalls)
	}
	if win.lastFocus == scene.NoNode {
		t.Fatal("后端未收到焦点节点 ID")
	}
}

// TestFocusOnMountDedup 验证同一节点在 ref 期重复请求只落焦一次（去重）。
func TestFocusOnMountDedup(t *testing.T) {
	win := newCapableWindow()
	app, err := appapi.OpenWith(appapi.DefaultConfig(), win)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	tpl := scene.Template{Ops: []scene.Op{
		{Code: scene.OpElem, Arg: "input"},
		{Code: scene.OpRef, Slot: 0},
		{Code: scene.OpClose},
	}, N: 1}
	if err := app.Render(func() any {
		return scene.Render(tpl, func() any {
			return func(e *scene.Element) {
				e.Focus()
				e.Focus()
				e.Focus() // 同节点 3 次 → 去重为 1
			}
		})
	}); err != nil {
		t.Fatal(err)
	}
	if win.focusCalls != 1 {
		t.Fatalf("同一节点重复 Focus 应去重为 1 次落焦，实际 %d", win.focusCalls)
	}
}
