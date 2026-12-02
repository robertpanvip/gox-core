// Package probe —— WaitIdle 的公共稳定等待实现。
//
// 背景（架构整改阶段 2）：此前 GPUProbeDriver.WaitIdle() 直接 return nil，
// 让「等待响应式更新/布局/绘制/异步任务稳定」变成空操作——Action 之后立即
// 截图，断言随机失败或假通过。本文件提供**真实语义**的等待器：
//
//   - 用一个「状态探针」周期性采集后端当前版本（帧号、布局 dirty、任务数等）；
//   - 连续 quietRounds 轮状态不变且无 pending 才判定稳定；
//   - 超过 timeout 返回明确错误，附带最后一轮状态与未完成项，便于定位；
//   - 探针可以报告「未完成原因」（unfinished），超时后原样带出。
//
// 本包不 import 任何具体后端；后端把自身可查询状态适配成探针对接即可，
// 因此 Rust / GPUI / Skia / Web 复用同一套等待语义，不各自实现一套。
package probe

import (
	"fmt"
	"time"
)

// IdleState 是一次采样的稳定状态。后端据此报告"当前是否还在变化"。
type IdleState struct {
	// Version 是后端单调版本（如累积写入数 / 布局版本号）。
	// 连续 quietRounds 轮 Version 不变视为稳定。
	Version uint64
	// Pending 是当前未完成的异步任务数（Signal/Effect/定时器/IO 等）。
	// >0 且 Steady=false 表示尚未稳定。
	Pending int
	// Steady 表示"虽然 Pending>0，但变化速率已收敛"。
	// 用于动画/时钟驱动的应用：它们每帧都有固定量的 getter 更新（如 PULSE
	// 看板的呼吸动画），永远不归零，但更新量恒定即视为稳定。
	// WaitIdle 的目的是等 action 引发的更新波次完成，不是让应用绝对静止。
	Steady bool
	// Unfinished 列出未完成项的可读描述，超时后用于诊断。
	Unfinished []string
	// Err 非 nil 表示采样本身失败（如后端已关闭），立即终止等待。
	Err error
}

// Stable 报告该状态是否可视为"完成一轮稳定采样"。
// Pending 归零，或显式声明 Steady（更新收敛）都可稳定。
func (s IdleState) Stable() bool { return s.Err == nil && (s.Pending == 0 || s.Steady) }

// WaitIdleConfig 控制等待行为。
type WaitIdleConfig struct {
	// Timeout 总超时；<=0 使用默认值 5s。
	Timeout time.Duration
	// QuietRounds 连续多少个采样周期状态不变才算稳定；<=0 使用默认值 2。
	// >=2 可避免"刚好在两次采样之间完成一帧"导致的假稳定。
	QuietRounds int
	// Interval 采样间隔；<=0 使用默认值 4ms。
	Interval time.Duration
}

func (c WaitIdleConfig) normalize() WaitIdleConfig {
	if c.Timeout <= 0 {
		c.Timeout = 5 * time.Second
	}
	if c.QuietRounds <= 0 {
		c.QuietRounds = 2
	}
	if c.Interval <= 0 {
		c.Interval = 4 * time.Millisecond
	}
	return c
}

// WaitIdleError 是超时/失败的结构化诊断，携带最后一次采样状态。
type WaitIdleError struct {
	Config    WaitIdleConfig
	Last      IdleState
	StableHit int
	Elapsed   time.Duration
	Reason    string
}

func (e *WaitIdleError) Error() string {
	detail := ""
	if len(e.Last.Unfinished) > 0 {
		detail = fmt.Sprintf("；未完成项: %v", e.Last.Unfinished)
	}
	if e.Last.Err != nil {
		detail += fmt.Sprintf("；探针错误: %v", e.Last.Err)
	}
	return fmt.Sprintf("WaitIdle %s（耗时 %v，连续稳定 %d/%d 轮，末态 version=%d pending=%d）%s",
		e.Reason, e.Elapsed, e.StableHit, e.Config.QuietRounds,
		e.Last.Version, e.Last.Pending, detail)
}

// Probe 是后端提供的状态采样函数。必须线程安全，可被周期性调用。
type Probe func() IdleState

// WaitIdle 周期性采样 probe，直到连续 cfg.QuietRounds 轮 Version 不变且
// Pending==0，或超时。返回 nil 表示真正稳定；否则返回可诊断的 *WaitIdleError。
//
// 注意：本函数**不**直接驱动布局/绘制——那属于后端生产链路。它只观察。
// 后端应保证在 Apply/Resize 之后，生产链路的更新任务已投递到各自的 loop，
// 使 probe 能观察到真实的 pending/version 变化。
func WaitIdle(probe Probe, cfg WaitIdleConfig) error {
	cfg = cfg.normalize()
	if probe == nil {
		return &WaitIdleError{Config: cfg, Reason: "nil 探针"}
	}
	deadline := time.Now().Add(cfg.Timeout)
	var last IdleState
	stableHit := 0
	seen := false
	var lastVersion uint64
	for {
		last = probe()
		if last.Err != nil {
			return &WaitIdleError{Config: cfg, Last: last, StableHit: stableHit,
				Elapsed: cfg.Timeout - time.Until(deadline), Reason: "探针报错"}
		}
		if !seen || !last.Stable() {
			stableHit = 0
		} else {
			// 连续稳定且版本不变才累加；版本变化则重新计数。
			if stableHit == 0 || last.Version == lastVersion {
				stableHit++
			} else {
				stableHit = 1
			}
		}
		lastVersion = last.Version
		seen = true
		if stableHit >= cfg.QuietRounds {
			return nil
		}
		if !time.Now().Before(deadline) {
			return &WaitIdleError{Config: cfg, Last: last, StableHit: stableHit,
				Elapsed: cfg.Timeout, Reason: "超时未稳定"}
		}
		time.Sleep(cfg.Interval)
	}
}
