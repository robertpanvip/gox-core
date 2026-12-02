// Package probe —— 严格 GPU 测试模式（架构整改阶段 2，P0）。
//
// 背景：Go Test 即使全部 t.Skip() 也可能返回成功退出码，CI 因此把
// "GPU 完全没跑"误报成 PASS。严格模式 GOX_REQUIRE_GPU_OFFSCREEN=1 要求：
//   - 必须存在真实 GPU adapter（无 adapter 直接失败，不允许 Skip 蒙混）；
//   - 必须有真实像素回读（Readback）；
//   - 必须有真实应用断言（AppLoading）；
//   - 不允许只有 Mock/声明式测试而没有任何真实 GPU 用例。
//
// 非严格模式（默认）允许 Skip，但报告必须清楚区分 PASS/FAIL/SKIP/
// UNSUPPORTED/NOT_RUN 五态，不得把 SKIP 计入 PASS。
package probe

import (
	"fmt"
	"os"
	"strings"
)

const strictEnv = "GOX_REQUIRE_GPU_OFFSCREEN"

// StrictModeEnabled 报告是否开启严格 GPU 离屏模式。
// 接受 1 / true / yes（大小写不敏感）。
func StrictModeEnabled() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(strictEnv)))
	return v == "1" || v == "true" || v == "yes"
}

// GPURequirements 是严格模式下一次 GPU 离屏测试会话必须满足的条件。
// 由后端/测试在结束时调用 VerifyGPU 汇总判定。
type GPURequirements struct {
	AdapterAvailable bool   // 是否探测到真实 GPU adapter（含 llvmpipe 软件模拟）
	Readback         bool   // 是否完成真实像素回读
	RealAppLoaded    bool   // 是否加载了真实 GX 应用（AppDriver.LoadApp）
	RealAppAsserts   int    // 真实应用结构化断言执行数
	SkippedTests     int    // 被 Skip 的 GPU 用例数
	TotalTests       int    // GPU 用例总数
	Backend          string // 后端名，用于诊断
}

// VerifyGPU 在严格模式下校验 GPU 会话是否满足可信度要求。
// 返回 nil 表示通过（或严格模式未开启）；否则返回可诊断错误。
//
// 规则（严格模式开启时）：
//  1. 无 adapter → 失败（不得 Skip 后报成功）；
//  2. 无像素回读 → 失败；
//  3. 未加载真实 app → 失败；
//  4. 真实断言数=0 → 失败；
//  5. 总用例=0 → 失败；
//  6. 所有 GPU 用例都被 Skip → 失败。
func VerifyGPU(r GPURequirements) error {
	if !StrictModeEnabled() {
		return nil
	}
	var reasons []string
	if !r.AdapterAvailable {
		reasons = append(reasons, "无真实 GPU adapter（严格模式禁止 Skip 当成功）")
	}
	if !r.Readback {
		reasons = append(reasons, "无真实像素回读")
	}
	if !r.RealAppLoaded {
		reasons = append(reasons, "未加载真实 GX 应用")
	}
	if r.RealAppAsserts <= 0 {
		reasons = append(reasons, "真实应用结构化断言数为 0")
	}
	if r.TotalTests <= 0 {
		reasons = append(reasons, "GPU 用例总数为 0")
	} else if r.SkippedTests >= r.TotalTests {
		reasons = append(reasons, fmt.Sprintf("全部 %d 个 GPU 用例被 Skip", r.TotalTests))
	}
	if len(reasons) == 0 {
		return nil
	}
	return fmt.Errorf("严格 GPU 模式校验失败 [backend=%s]: %s", r.Backend, strings.Join(reasons, "；"))
}
