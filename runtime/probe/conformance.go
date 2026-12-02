// Package probe —— 跨 Backend 一致性对比（架构整改阶段 4，P0-3/P1-5/P1-8）。
//
// 设计原则（诚实，不伪造一致性）：
//   - 只在两端都声明支持的能力上做对比；任一端不支持即标 UNSUPPORTED，
//     绝不把"没比"当成"比过了且通过"（不把 Skip/Unsupported 计入 Pass）。
//   - 四级独立：L1 行为 / L2 布局 / L3 视觉 / L4 性能分别出结论，
//     L4 只分别统计、不做一致性判定（不同后端的资源计数口径本就不同）。
//   - 五态：PASS / FAIL / UNSUPPORTED / SKIP / NOT_RUN，逐级别给出。
//   - backend-agnostic：本文件只依赖 probe 契约类型，不 import 任何后端。
package probe

import (
	"fmt"
	"strings"
)

// ConformanceStatus 是五级一致性结果的统一状态。
// 与五态测试报告对齐；Unsupported 与 Skip 永不参与 Pass 聚合。
type ConformanceStatus string

const (
	ConfPASS        ConformanceStatus = "PASS"
	ConfFAIL        ConformanceStatus = "FAIL"
	ConfUNSUPPORTED ConformanceStatus = "UNSUPPORTED"
	ConfSKIP        ConformanceStatus = "SKIP"
	ConfNOTRUN      ConformanceStatus = "NOT_RUN"
)

// ConformanceLevel 标识一致性对比的四个级别。
type ConformanceLevel string

const (
	LevelBehavior    ConformanceLevel = "L1_behavior"    // 行为：同一断言在两端结果一致
	LevelLayout      ConformanceLevel = "L2_layout"      // 布局：节点树 + 矩形（容差）
	LevelVisual      ConformanceLevel = "L3_visual"      // 视觉：像素 Golden Diff（需两端回读）
	LevelPerformance ConformanceLevel = "L4_performance" // 性能：资源分别统计，不做一致性判定
)

// ConformanceLevelResult 是单个级别的对比结果。
type ConformanceLevelResult struct {
	Level  ConformanceLevel  `json:"level"`
	Status ConformanceStatus `json:"status"`
	Detail string            `json:"detail,omitempty"`
	Diff   *DiffResult       `json:"diff,omitempty"`   // L2/L3 有量化差异时填充
	Left   any               `json:"left,omitempty"`   // 明细：A 端观测（如断言结果/资源）
	Right  any               `json:"right,omitempty"`  // 明细：B 端观测
	Reason string            `json:"reason,omitempty"` // Unsupported/Skip 原因
}

// ConformanceReport 是一次（同一场景 × 同一脚本 × 两端）的完整对比结果。
type ConformanceReport struct {
	Scenario    string                   `json:"scenario"`
	Left        string                   `json:"left"`  // A 端后端名
	Right       string                   `json:"right"` // B 端后端名
	Status      ConformanceStatus        `json:"status"`
	Levels      []ConformanceLevelResult `json:"levels"`
	Unsupported []string                 `json:"unsupported,omitempty"` // 无法对比的能力清单
	Summary     string                   `json:"summary,omitempty"`
}

// ConformanceConfig 控制对比行为。
type ConformanceConfig struct {
	RectTol    float64 `json:"rect_tol,omitempty"`    // L2 布局容差（CSS 像素），0→1
	PixelTol   float64 `json:"pixel_tol,omitempty"`   // L3 像素容差（0→精确），0→0
	ByOrder    bool    `json:"by_order,omitempty"`    // L2 是否按 DFS 顺序比对（真实 app 无稳定身份时）
	NoBehavior bool    `json:"no_behavior,omitempty"` // 跳过 L1（无断言时）
}

// AggregateStatus 按"最坏状态"聚合多级结果，且绝不把 Unsupported/Skip 算成 Pass。
// 优先级：FAIL > UNSUPPORTED > SKIP > NOT_RUN > PASS。
// 说明：只要有一级 Unsupported，总体就不是 PASS（避免"部分没比却整体通过"的误导）；
// L4 性能是"分别统计、不判定"，其 PASS 表示"统计完成"，不参与一致性通过判定。
func AggregateStatus(results []ConformanceLevelResult) ConformanceStatus {
	order := map[ConformanceStatus]int{
		ConfFAIL: 5, ConfUNSUPPORTED: 4, ConfSKIP: 3, ConfNOTRUN: 2, ConfPASS: 1,
	}
	worst := ConfPASS
	for _, r := range results {
		if order[r.Status] > order[worst] {
			worst = r.Status
		}
	}
	return worst
}

// CompareConformance 对同一场景的两端快照执行四级对比。
//
// 参数：
//   - left/right：两端在**同一动作序列后**产出的快照（含 tree）；
//   - capsLeft/capsRight：两端的真实能力声明（决定哪些级别可比）；
//   - assertions：同一组断言，分别在两端快照上求值，比较行为是否一致；
//   - cfg：容差与模式。
//
// 返回的每级状态诚实反映能力边界：GPUI 无截图 → L3 UNSUPPORTED，
// 不会被记成 Pass；两端资源计数口径不同 → L4 只列数值、不做一致性判定。
func CompareConformance(scenario string, left, right *Snapshot, capsLeft, capsRight Capabilities, assertions []Assertion, cfg ConformanceConfig) *ConformanceReport {
	rep := &ConformanceReport{Scenario: scenario, Left: capsLeft.Backend, Right: capsRight.Backend}
	if left == nil || right == nil {
		rep.Status = ConfFAIL
		rep.Summary = "一端或两端快照为空，无法对比"
		rep.Levels = []ConformanceLevelResult{
			{Level: LevelBehavior, Status: ConfFAIL, Reason: rep.Summary},
			{Level: LevelLayout, Status: ConfFAIL, Reason: rep.Summary},
			{Level: LevelVisual, Status: ConfFAIL, Reason: rep.Summary},
			{Level: LevelPerformance, Status: ConfFAIL, Reason: rep.Summary},
		}
		return rep
	}

	// ---- L1 行为一致 ----
	l1 := compareBehavior(assertions, left, right, cfg)
	// ---- L2 布局一致 ----
	l2 := compareLayout(left, right, capsLeft, capsRight, cfg)
	// ---- L3 视觉一致 ----
	l3 := compareVisual(left, right, capsLeft, capsRight, cfg)
	// ---- L4 性能（分别统计，不判定） ----
	l4 := comparePerformance(left, right, capsLeft, capsRight)

	rep.Levels = []ConformanceLevelResult{l1, l2, l3, l4}
	for _, l := range rep.Levels {
		if l.Status == ConfUNSUPPORTED && l.Reason != "" {
			rep.Unsupported = append(rep.Unsupported, fmt.Sprintf("%s: %s", l.Level, l.Reason))
		}
	}
	rep.Status = AggregateStatus(rep.Levels)
	rep.Summary = summarize(rep)
	return rep
}

// compareBehavior 在两端快照上分别跑同一组断言，比较结果序列是否一致。
func compareBehavior(assertions []Assertion, left, right *Snapshot, cfg ConformanceConfig) ConformanceLevelResult {
	r := ConformanceLevelResult{Level: LevelBehavior}
	if cfg.NoBehavior || len(assertions) == 0 {
		r.Status = ConfSKIP
		r.Reason = "未提供断言，L1 行为对比跳过（不计 Pass）"
		return r
	}
	// 行为对比依赖两端都能观测树。
	if !capsHave(left, right, "tree") {
		r.Status = ConfUNSUPPORTED
		r.Reason = "一端无树观测能力，无法做行为断言对比"
		return r
	}
	la := AssertAll(left, assertions)
	ra := AssertAll(right, assertions)
	lb, _ := AssertAllPass(la)
	rb, _ := AssertAllPass(ra)
	r.Left, r.Right = la, ra
	if lb != rb {
		r.Status = ConfFAIL
		r.Detail = fmt.Sprintf("两端断言总体结果不同：left=%v right=%v", lb, rb)
		return r
	}
	// 逐条比对。
	for i := range la {
		if i >= len(ra) || la[i].OK != ra[i].OK {
			r.Status = ConfFAIL
			r.Detail = fmt.Sprintf("断言[%d] 结果不同：left=%v right=%v", i, la[i], ra[i])
			return r
		}
	}
	r.Status = ConfPASS
	r.Detail = fmt.Sprintf("%d 条断言在两端结果一致（%v）", len(la), lb)
	return r
}

// compareLayout 比较两端节点树 + 矩形（容差内）。
func compareLayout(left, right *Snapshot, capsLeft, capsRight Capabilities, cfg ConformanceConfig) ConformanceLevelResult {
	r := ConformanceLevelResult{Level: LevelLayout}
	if !capsLeft.Layout || !capsRight.Layout || !capsLeft.Tree || !capsRight.Tree {
		r.Status = ConfUNSUPPORTED
		r.Reason = fmt.Sprintf("布局对比需两端 Layout+Tree；left(layout=%v,tree=%v) right(layout=%v,tree=%v)",
			capsLeft.Layout, capsLeft.Tree, capsRight.Layout, capsRight.Tree)
		return r
	}
	// 诚实性门禁：若两端所有节点 Rect 都为 nil，说明两端都没做布局回流
	// （如 rust/gpui 声明式 Load 只序列化、不 Draw），此时 DiffTree 会把
	// nil==nil 误判为"布局一致"——这是假 PASS，必须标 UNSUPPORTED。
	if !hasAnyRect(left) && !hasAnyRect(right) {
		r.Status = ConfUNSUPPORTED
		r.Reason = "两端均无布局回流数据（Rect 全为空），L2 不可比；请用会 Draw 的后端（skia/gpu）或真实 App 场景"
		return r
	}
	var d DiffResult
	if cfg.ByOrder {
		d = DiffTreeByOrder(left, right, cfg.RectTol)
	} else {
		d = DiffTree(left, right, cfg.RectTol)
	}
	r.Diff = &d
	if d.Error != "" {
		r.Status, r.Reason = ConfFAIL, d.Error
	} else if d.Equal {
		r.Status = ConfPASS
		r.Detail = fmt.Sprintf("布局一致：%d 节点在容差 %.1fpx 内匹配", d.Total, effTol(cfg.RectTol))
	} else {
		r.Status = ConfFAIL
		r.Detail = fmt.Sprintf("布局不一致：%d/%d 节点差异（容差 %.1fpx）", d.Mismatch, d.Total, effTol(cfg.RectTol))
	}
	return r
}

// compareVisual 比较两端截图像素。任一端无 Screenshot/Readback 即 UNSUPPORTED。
func compareVisual(left, right *Snapshot, capsLeft, capsRight Capabilities, cfg ConformanceConfig) ConformanceLevelResult {
	r := ConformanceLevelResult{Level: LevelVisual}
	// 与 Capabilities.Supports("pixel_readback") 语义一致：PixelReadback || Readback。
	// skia 声明 Readback=true（CPU 光栅可回读 PNG），gpu 声明 PixelReadback=true，
	// 二者都应可参与 L3；GPUI 两者皆无 → UNSUPPORTED。
	canRead := func(c Capabilities) bool { return c.PixelReadback || c.Readback }
	if !capsLeft.Screenshot || !capsRight.Screenshot || !canRead(capsLeft) || !canRead(capsRight) {
		var why []string
		if !capsLeft.Screenshot {
			why = append(why, capsLeft.Backend+" 无 Screenshot")
		}
		if !capsRight.Screenshot {
			why = append(why, capsRight.Backend+" 无 Screenshot")
		}
		if !canRead(capsLeft) {
			why = append(why, capsLeft.Backend+" 无像素回读")
		}
		if !canRead(capsRight) {
			why = append(why, capsRight.Backend+" 无像素回读")
		}
		r.Status = ConfUNSUPPORTED
		r.Reason = "L3 视觉对比需两端均支持截图+回读：" + strings.Join(why, "；")
		return r
	}
	if left.PNGSha256 == "" || right.PNGSha256 == "" {
		r.Status = ConfUNSUPPORTED
		r.Reason = "两端未产出 PNG sha256，无法做像素对比"
		return r
	}
	// 跨渲染技术（CPU 光栅 vs GPU wgpu）逐像素本就不同，不构成语义漂移。
	// 这类组合的 L3 不可比——标 UNSUPPORTED（不记 Pass/FAIL），语义看 L1/L2。
	crossTech := !renderTechOverlap(capsLeft, capsRight)
	if crossTech {
		r.Status = ConfUNSUPPORTED
		r.Reason = fmt.Sprintf("两端渲染技术不同（%s=%v vs %s=%v），逐像素不可直接比；语义漂移以 L1/L2 为准",
			capsLeft.Backend, capsLeft.RenderModes, capsRight.Backend, capsRight.RenderModes)
	}

	// 像素级 Golden Diff（按文件路径）；无文件路径时退化为 sha256 精确比对。
	// 即使跨技术标 UNSUPPORTED，仍计算 diff 作为参考数据填充（不影响 Status）。
	if left.PNGPath != "" && right.PNGPath != "" {
		d := DiffPixels(left.PNGPath, right.PNGPath, cfg.PixelTol, 20)
		r.Diff = &d
		if d.Error != "" {
			if !crossTech {
				r.Status, r.Reason = ConfFAIL, d.Error
			}
		} else if d.Equal {
			if !crossTech {
				r.Status, r.Detail = ConfPASS, fmt.Sprintf("像素一致（容差 %.2f）", cfg.PixelTol)
			} else {
				r.Detail = "像素恰好一致（但跨渲染技术仍不作一致性判据）"
			}
		} else {
			r.Detail = fmt.Sprintf("像素差异 %d 项，最大通道差 %.2f", d.Mismatch, d.MaxDelta)
			if !crossTech {
				r.Status = ConfFAIL
			}
		}
		return r
	}
	if crossTech {
		return r
	}
	if left.PNGSha256 == right.PNGSha256 {
		r.Status, r.Detail = ConfPASS, "PNG sha256 完全一致"
	} else {
		r.Status = ConfFAIL
		r.Detail = fmt.Sprintf("PNG sha256 不同：%s vs %s", left.PNGSha256, right.PNGSha256)
	}
	return r
}

// comparePerformance 分别统计两端资源，不做一致性判定。
// 两端渲染管线不同（如 wgpu vs GPUI 结构观测），计数口径本来就不同，
// 强行判等会产生伪 FAIL。这里只报告数值，Status=PASS 表示"统计完成"。
func comparePerformance(left, right *Snapshot, capsLeft, capsRight Capabilities) ConformanceLevelResult {
	r := ConformanceLevelResult{Level: LevelPerformance, Status: ConfPASS}
	type perf struct {
		FramesPresented int    `json:"frames_presented"`
		PipelineOps     int    `json:"pipeline_ops"`
		TraceComplete   bool   `json:"trace_complete"`
		Note            string `json:"note,omitempty"`
	}
	toPerf := func(s *Snapshot, c Capabilities) perf {
		p := perf{Note: "分别统计，不做一致性判定（后端口径不同）"}
		if s.Resources != nil {
			s.Resources.Normalize()
			p.FramesPresented = s.Resources.FramesPresented
			p.PipelineOps = s.Resources.PipelineOps
			p.TraceComplete = s.Resources.TraceComplete
		} else {
			p.Note += "；该端未实现 Resources"
		}
		return p
	}
	r.Left = toPerf(left, capsLeft)
	r.Right = toPerf(right, capsRight)
	r.Detail = "L4 为分别统计项，不参与一致性通过判定"
	return r
}

// capsHave 检查两端快照对应的能力（用快照自身信息近似：tree 非空即具备树观测）。
func capsHave(left, right *Snapshot, name string) bool {
	if name != "tree" {
		return false
	}
	return len(left.Tree) > 0 && len(right.Tree) > 0
}

func effTol(tol float64) float64 {
	if tol <= 0 {
		return 1
	}
	return tol
}

// renderTechOverlap 判断两端是否有共同的渲染技术（cpu-raster / gpu-offscreen）。
// RenderModes 为空视为未知技术（不据此判定跨技术，避免误标）。
func renderTechOverlap(a, b Capabilities) bool {
	if len(a.RenderModes) == 0 || len(b.RenderModes) == 0 {
		return true // 未知时不猜，按可比处理（后续条件仍会约束）
	}
	set := map[RenderMode]bool{}
	for _, m := range a.RenderModes {
		set[m] = true
	}
	for _, m := range b.RenderModes {
		if set[m] {
			return true
		}
	}
	return false
}

// hasAnyRect 报告快照树中是否存在任一非空布局矩形。
func hasAnyRect(s *Snapshot) bool {
	if s == nil {
		return false
	}
	for _, n := range FlattenTree(s.Tree) {
		if n.Rect != nil && (n.Rect.W > 0 || n.Rect.H > 0) {
			return true
		}
	}
	return false
}

func summarize(rep *ConformanceReport) string {
	var pass, fail, unsupported, skip int
	for _, l := range rep.Levels {
		switch l.Status {
		case ConfPASS:
			pass++
		case ConfFAIL:
			fail++
		case ConfUNSUPPORTED:
			unsupported++
		case ConfSKIP:
			skip++
		}
	}
	return fmt.Sprintf("%s vs %s：总体 %s（L1-PASS=%d FAIL=%d UNSUPPORTED=%d SKIP=%d）",
		rep.Left, rep.Right, rep.Status, pass, fail, unsupported, skip)
}

// ---- L4 输入链路对比（架构整改阶段 8 / P0-5）----
//
// 独立于四级 ConformanceReport：输入路径是"测试能证明什么"的元数据，
// 不是行为/布局/视觉/性能的一致性维度。单独出结论，避免污染四级聚合。
//
// 诚实原则：只有 native-translation 才能宣称"验证了完整 Backend 输入链路"
// （物理坐标→命中→事件→Host 分发）。synthetic-tree 即使行为断言全过，
// 也不能冒充验证了输入转换链路——这正是 P0-5 的核心风险。

// InputPathVerdict 是一次输入链路对比的结果。
type InputPathVerdict struct {
	Status            ConformanceStatus `json:"status"`
	LeftPath          string            `json:"left_path"`
	RightPath         string            `json:"right_path"`
	Reason            string            `json:"reason,omitempty"`
	CanClaimFullChain bool              `json:"can_claim_full_chain"` // 仅两端均 native 才为 true
}

// CompareInputPath 比较两端输入路径声明，判定能否宣称"验证了完整输入链路"。
// 规则（严格）：
//   - 两端都是 "native-translation" → PASS，CanClaimFullChain=true；
//   - 任一端不是 native → UNSUPPORTED，CanClaimFullChain=false，
//     并说明哪端为 synthetic-tree（不得记成 Pass）。
func CompareInputPath(left, right Capabilities) InputPathVerdict {
	v := InputPathVerdict{LeftPath: left.InputPath, RightPath: right.InputPath}
	native := func(s string) bool { return strings.EqualFold(strings.TrimSpace(s), "native-translation") }
	switch {
	case native(left.InputPath) && native(right.InputPath):
		v.Status, v.CanClaimFullChain = ConfPASS, true
		v.Reason = "两端均经原生输入转换链路（坐标→命中→事件→Host分发）"
	case !native(left.InputPath) && !native(right.InputPath):
		v.Status = ConfUNSUPPORTED
		v.Reason = fmt.Sprintf("两端均为 synthetic-tree（%s / %s），未验证原生输入转换链路", left.Backend, right.Backend)
	default:
		weak := left.Backend
		if native(left.InputPath) {
			weak = right.Backend
		}
		v.Status = ConfUNSUPPORTED
		v.Reason = fmt.Sprintf("后端 %q 声明 InputPath=%q，未经过原生输入转换，不能宣称验证完整链路", weak, weakPath(left, right))
	}
	return v
}

// weakPath 返回较弱一端的 InputPath（用于诊断信息）。
func weakPath(left, right Capabilities) string {
	native := func(s string) bool { return strings.EqualFold(strings.TrimSpace(s), "native-translation") }
	if native(left.InputPath) {
		return right.InputPath
	}
	return left.InputPath
}
