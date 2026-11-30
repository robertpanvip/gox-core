package gxapp

import (
	"github.com/robertpanvip/gox-core/runtime/scheduler"
)

// SetFrameClock 启用统一帧调度（BACKEND_ARCHITECTURE_V2 阶段 1：Signal 更新与
// Present 解耦）。必须在首次 Render 之前调用。
//
// 启用后的行为变化：
//
//   - Signal 更新不再立即触发绘制，只标脏 + 向平台时钟预约一帧；
//     同一刷新周期内的多次更新合并为一次提交（验收标准）。
//   - 绘制发生在平台的帧时机上（RAF / Choreographer / vsync 对齐），
//     60/90/120/144Hz 由平台时钟决定，不是 Go 定时器硬编码。
//   - 无变化时不预约帧、不绘制（无变化零持续绘制的 Host 侧保证；
//     动画由 RAF 续帧机制经由同一时钟请求下一帧）。
//   - 动画（el.requestAnimationFrame 续帧）统一由 FrameClock 驱动，
//     取代「goroutine 异步续帧 / skia dirty 维持 / Android paint.Event」
//     三套后端各自的续帧机制。
//
// 未调用时行为完全不变（InlineDispatcher / UIExecutorDispatcher 老路径），
// headless 与既有测试零影响。
//
// 典型用法：
//
//	clock := scheduler.NewManualClock()            // 测试 / headless
//	clock := scheduler.NewTickerClock(time.Second/60) // 桌面兜底
//	// Web/Android 后端各自提供 RAF/Choreographer 实现的 FrameClock
//	app.SetFrameClock(clock)
func (a *App) SetFrameClock(clock scheduler.FrameClock) {
	if a == nil || clock == nil || a.closed.Load() {
		return
	}
	a.frameClock = clock
	s := scheduler.New(clock)
	s.SetOnFrame(func(ft scheduler.FrameTime) { _ = a.drawNowErr() })
	a.frameSched = s
}

// FrameScheduler 返回统一帧调度器（未启用 FrameClock 时返回 nil）。
// 平台可在窗口事件里直接操作它：后台暂停 Pause / 恢复 Resume / 取消帧 CancelFrame。
func (a *App) FrameScheduler() *scheduler.Scheduler { return a.frameSched }

// requestDrawFrame 统一派发一次「重绘请求」：启用 FrameClock 时走 Scheduler
// （合并到下一个平台帧时机），否则走 FrameDispatcher（老路径，行为不变）。
// 所有绘制入口（帧边界 / RAF 续帧 / 命令式写回 / Draw）统一经过这里。
func (a *App) requestDrawFrame() {
	if a.frameSched != nil {
		a.frameSched.RequestFrame()
		return
	}
	a.dispatcher.RequestFrame()
}

// FlushInteractive 在一次交互事件（点击/键盘/滚轮等离散输入）处理完毕后调用：
// 若本轮 signal 写入已向 FrameClock 预约了帧，则撤销预约并立即同步绘制一帧。
//
// 背景：交互事件经 bridge.dispatch 写 signal，effect 同步更新场景树，但重绘由
// AfterEffects → requestDrawFrame 只标 pending，要等下一轮 Host Poll 的
// pollFrameClock 才 Present；而 active/hover 伪状态走 Rust 端 request_redraw，
// 两者错开一帧，表现为「点下去慢一拍 / UI 变完才 active」。交互场景要求最低
// 延迟——把已预约的帧当场提交，让 UI 内容与交互态汇入同一轮 RedrawRequested。
//
// 语义：
//   - 无 pending（本轮无变化）→ no-op，不产生空帧；
//   - 有 pending → CancelFrame 撤销平台帧预约（避免下一轮重复绘制），同步 drawNow；
//   - 动画续帧由 drawNowErr 末尾 scheduleRAFNext 重新预约，不受影响。
//
// 必须在 UI 线程（dispatch 派发栈）调用，与绘制同线程串行，满足 commit gate 契约。
func (a *App) FlushInteractive() {
	if a == nil || a.closed.Load() || a.frameSched == nil {
		return
	}
	if !a.frameSched.HasPending() {
		return
	}
	// 撤销已预约的平台帧，避免本帧同步画完后下一轮 Poll 再画一次。
	a.frameSched.CancelFrame()
	_ = a.drawNowErr()
}

// closeFrameClock 释放帧调度资源（App.Close 调用）：停调度器与兜底时钟。
func (a *App) closeFrameClock() {
	if a.frameSched != nil {
		a.frameSched.Close()
	}
	if a.frameClock != nil {
		if c, ok := a.frameClock.(interface{ Close() }); ok {
			c.Close()
		}
	}
}
