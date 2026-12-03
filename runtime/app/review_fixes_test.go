package app

import (
	"testing"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
	"github.com/robertpanvip/gox-core/runtime/signal"
)

// ---------- 评审 P0：帧边界 Hook 全局广播隔离 ----------

// reviewWin 记录 Draw 次数的最小 Window 实现（本包内复用，避免与 app_test
// 包的 countingWindow 重名）。
type reviewWin struct{ draws int }

func (w *reviewWin) Open(WindowConfig) error { return nil }
func (w *reviewWin) Draw(*scene.Node) error  { w.draws++; return nil }
func (w *reviewWin) Run() error              { return nil }
func (w *reviewWin) Close() error            { return nil }
func (w *reviewWin) Config() WindowConfig    { return WindowConfig{} }

func newReviewApp(t *testing.T, win *reviewWin, build func() *scene.Instance) *App {
	t.Helper()
	app, err := OpenWith(DefaultConfig(), win)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Render(func() any { return build() }); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	return app
}

// TestAfterEffectsScopedPerApp 验收评审 P0：帧边界 Hook 是 signal 层的全局广播，
// 任一 App 写 signal 都会触发所有已注册 hook。只改 App A 的 signal，不应重绘
// 无任何变化的 App B。
func TestAfterEffectsScopedPerApp(t *testing.T) {
	winA, winB := &reviewWin{}, &reviewWin{}
	valA := signal.New(0)
	_ = newReviewApp(t, winA, func() *scene.Instance {
		return scene.Render(scene.Template{Ops: []scene.Op{
			{Code: scene.OpElem, Arg: "div"}, {Code: scene.OpDynChild, Slot: 0}, {Code: scene.OpClose},
		}, N: 1}, func() any { return valA() })
	})
	valB := signal.New(0)
	_ = newReviewApp(t, winB, func() *scene.Instance {
		return scene.Render(scene.Template{Ops: []scene.Op{
			{Code: scene.OpElem, Arg: "div"}, {Code: scene.OpDynChild, Slot: 0}, {Code: scene.OpClose},
		}, N: 1}, func() any { return valB() })
	})

	drawA, drawB := winA.draws, winB.draws
	valA(1)
	if got := winA.draws - drawA; got != 1 {
		t.Errorf("变化的 App A 应重绘 1 帧, got=%d", got)
	}
	if got := winB.draws - drawB; got != 0 {
		t.Errorf("无变化的 App B 不应重绘, got=%d", got)
	}
}

// TestAfterEffectsScopedStillRedrawsDynamicSubtree 是 P0 修复的反向守护：
// 首帧 For 列表项内的叶子 signal 变化仍须重绘本 App。防止 App 级 drawPending
// 方案误伤经 rebindWith/adoptBind 重接的动态子树（评审明确要求覆盖这类子树）。
func TestAfterEffectsScopedStillRedrawsDynamicSubtree(t *testing.T) {
	win := &reviewWin{}
	items := signal.New([]int{1, 2, 3})
	leaf := signal.New("a")

	f := scene.NewFor(
		func() []any {
			out := []any{}
			for _, v := range items() {
				out = append(out, v)
			}
			return out
		},
		func(v any) any { return v },
		func(v any) *scene.Instance {
			return scene.Render(scene.Template{Ops: []scene.Op{
				{Code: scene.OpElem, Arg: "li"}, {Code: scene.OpDynChild, Slot: 0}, {Code: scene.OpClose},
			}, N: 1}, func() any { return leaf() })
		},
	)
	_ = newReviewApp(t, win, func() *scene.Instance {
		return scene.Render(scene.Template{Ops: []scene.Op{
			{Code: scene.OpElem, Arg: "ul"}, {Code: scene.OpFor, Slot: 0}, {Code: scene.OpClose},
		}, N: 1}, func() any { return f })
	})

	base := win.draws
	leaf("b") // 首帧 For 列表项内的叶子 signal 变化
	if got := win.draws - base; got != 1 {
		t.Errorf("动态子树叶子变化应重绘本 App 1 帧, got=%d", got)
	}
}

// TestAfterEffectsScopedBranchStillRedraws 同类守护：条件分支切换仍须重绘本 App。
func TestAfterEffectsScopedBranchStillRedraws(t *testing.T) {
	win := &reviewWin{}
	sel := signal.New(0)
	br := scene.NewBranch(
		func() int { return sel() },
		func() *scene.Instance {
			return scene.Render(scene.Template{Ops: []scene.Op{
				{Code: scene.OpElem, Arg: "span"}, {Code: scene.OpClose},
			}})
		},
		func() *scene.Instance {
			return scene.Render(scene.Template{Ops: []scene.Op{
				{Code: scene.OpElem, Arg: "b"}, {Code: scene.OpClose},
			}})
		},
	)
	_ = newReviewApp(t, win, func() *scene.Instance {
		return scene.Render(scene.Template{Ops: []scene.Op{
			{Code: scene.OpElem, Arg: "div"}, {Code: scene.OpBranch, Slot: 0}, {Code: scene.OpClose},
		}, N: 1}, func() any { return br })
	})

	base := win.draws
	sel(1) // 分支切换
	if got := win.draws - base; got != 1 {
		t.Errorf("条件分支切换应重绘本 App 1 帧, got=%d", got)
	}
}
