package gxapp

import (
	"time"
)

// RouterFrameScheduler 把 App 的 RAF 帧时钟适配成 router.FrameScheduler 的
// 结构接口（AfterFrame(func(int64))），供 gxrouter.SetFrameScheduler 注入。
//
// 用法（.gx / Go）：
//
//	r := gxrouter.New()
//	app := gxapp.MustOpen(cfg)
//	app.Render(func() any { return r.View() })
//	r.SetFrameScheduler(app.RouterFrames())
//
// 适配后路由转场走平台真实帧（Web rAF / Rust LoopClock / Android PaintClock），
// 在 UI 线程按帧推进 opacity，与三端帧时钟严格对齐；未注入时 router 用短
// 定时器触发一次目标切换，由后端 CSS transition / Animator 自行插值。
//
// 注意：必须在 app.Render 之后取用——Render 前 inst 为 nil，RAF 登记返回 0
// 且回调不会执行。
type RouterFrameScheduler struct {
	app *App
}

// RouterFrames 返回一个绑定本 App 帧时钟的调度器。
func (a *App) RouterFrames() *RouterFrameScheduler { return &RouterFrameScheduler{app: a} }

// AfterFrame 在下一帧（Draw 之前）执行 fn，时间戳为本帧的单调毫秒数。
// 回调内再次调用 AfterFrame 可形成逐帧动画循环。
func (s *RouterFrameScheduler) AfterFrame(fn func(nowMS int64)) {
	if s == nil || s.app == nil || fn == nil {
		return
	}
	s.app.RequestAnimationFrame(func() {
		fn(time.Now().UnixMilli())
	})
}
