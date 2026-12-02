// Package probe —— 长稳/压力测试的采样分析（架构整改阶段 5，P1-7）。
//
// 设计原则（诚实，不伪造健康）：
//   - 本文件只做「给定采样序列 → 增长判定」的纯分析，不采样、不执行；
//     采样由 CLI 在真实长稳循环里逐轮调用 Resources() 获得。
//   - 只有可判定字段（HeapBytes / TextureCount / FramesPresented）才参与判定；
//     若后端未上报这些字段（全为 0 且无内存样本），返回 UNSUPPORTED，
//     绝不把「拿不到数据」当「没有泄漏」。
//   - 阈值可配置：任一被监控指标超过阈值即 FAIL，否则 PASS；
//     样本数不足配置的下限返回 NOT_RUN（不能凭两三点数据下长稳结论）。
package probe

import (
	"fmt"
	"math"
)

// ResourceSample 是长稳循环中的一次资源采样点。
type ResourceSample struct {
	Iteration int            `json:"iteration"`
	Stats     *ResourceStats `json:"stats,omitempty"`
	// HeapAllocBytes 由运行时/宿主采样（Go 侧 runtime.MemStats.Alloc），
	// 属于真实观测值；0 且 Stats 全零时视为无可用样本。
	HeapAllocBytes uint64 `json:"heap_alloc_bytes,omitempty"`
}

// StressConfig 控制增长判定。
type StressConfig struct {
	MinSamples      int     `json:"min_samples,omitempty"`       // 最少采样点，0→10
	MaxHeapGrowth   float64 `json:"max_heap_growth,omitempty"`   // 堆增长倍数阈值，0→2.0（末值≤首值×2）
	MaxTextureGrowth float64 `json:"max_texture_growth,omitempty"` // 纹理数增长倍数阈值，0→2.0
	AbsHeapBytes    uint64  `json:"abs_heap_bytes,omitempty"`    // 堆绝对值上限（字节），0→不检查
	RequireFrames   bool    `json:"require_frames,omitempty"`    // 是否要求帧数持续增长（证明绘制在发生）
}

// MetricTrend 是单个指标的增长曲线摘要。
type MetricTrend struct {
	Name       string  `json:"name"`
	First      float64 `json:"first"`
	Last       float64 `json:"last"`
	Growth     float64 `json:"growth"`      // last/first（first=0 时 last>0 记为 +Inf）
	Delta      float64 `json:"delta"`       // last-first
	Slope      float64 `json:"slope"`       // 最小二乘斜率（每轮增量）
	Monotonic  bool    `json:"monotonic"`   // 是否单调递增（潜在泄漏信号）
	Available  bool    `json:"available"`   // 该指标是否有有效数据
	Exceeded   bool    `json:"exceeded"`    // 是否超过阈值
	Reason     string  `json:"reason,omitempty"`
}

// StressVerdict 是长稳/压力测试的结论。
type StressVerdict struct {
	Status     FuzzStatus   `json:"status"` // PASS | FAIL | UNSUPPORTED | NOT_RUN
	Summary    string       `json:"summary"`
	Samples    int          `json:"samples"`
	Trends     []MetricTrend `json:"trends"`
	Unsupported []string    `json:"unsupported,omitempty"` // 无法判定的指标及原因
}

// AnalyzeStress 对采样序列做增长分析。
//
// 判定流程：
//  1. 样本数 < MinSamples → NOT_RUN（样本不足，不下结论）；
//  2. 无任何可用指标 → UNSUPPORTED（后端不上报，不能当无泄漏）；
//  3. 逐指标算趋势、比对阈值；任一 Exceeded → FAIL；
//  4. 否则 PASS（且明确列出哪些指标因无数据未纳入）。
func AnalyzeStress(samples []ResourceSample, cfg StressConfig) *StressVerdict {
	if cfg.MinSamples <= 0 {
		cfg.MinSamples = 10
	}
	if cfg.MaxHeapGrowth <= 0 {
		cfg.MaxHeapGrowth = 2.0
	}
	if cfg.MaxTextureGrowth <= 0 {
		cfg.MaxTextureGrowth = 2.0
	}
	v := &StressVerdict{Samples: len(samples)}
	if len(samples) < cfg.MinSamples {
		v.Status = FuzzNOTRUN
		v.Summary = fmt.Sprintf("采样点 %d < 下限 %d，不下长稳结论", len(samples), cfg.MinSamples)
		return v
	}

	heap := make([]float64, 0, len(samples))
	texture := make([]float64, 0, len(samples))
	frames := make([]float64, 0, len(samples))
	haveHeap, haveTexture := false, false
	for _, s := range samples {
		if s.HeapAllocBytes > 0 {
			haveHeap = true
			heap = append(heap, float64(s.HeapAllocBytes))
		} else {
			heap = append(heap, math.NaN())
		}
		if s.Stats != nil {
			if s.Stats.TextureCount > 0 {
				haveTexture = true
				texture = append(texture, float64(s.Stats.TextureCount))
			} else {
				texture = append(texture, math.NaN())
			}
			frames = append(frames, float64(s.Stats.FramesPresented))
		} else {
			texture = append(texture, math.NaN())
			frames = append(frames, math.NaN())
		}
	}

	if !haveHeap && !haveTexture {
		v.Status = FuzzUNSUPPORTED
		v.Summary = "后端未上报堆内存与纹理计数，无法判定资源增长（不把无数据当无泄漏）"
		v.Unsupported = []string{"heap_alloc_bytes", "texture_count"}
		return v
	}

	heapTrend := trend("heap_alloc_bytes", heap, cfg.MaxHeapGrowth, float64(cfg.AbsHeapBytes), haveHeap, "堆内存样本缺失")
	textureTrend := trend("texture_count", texture, cfg.MaxTextureGrowth, 0, haveTexture, "纹理计数样本缺失")
	frameTrend := trend("frames_presented", frames, 0, 0, hasPositive(frames), "帧数样本缺失")
	v.Trends = []MetricTrend{heapTrend, textureTrend, frameTrend}

	if cfg.RequireFrames && !frameTrend.Available {
		v.Unsupported = append(v.Unsupported, "frames_presented: 后端未上报帧数，无法验证绘制持续发生")
	}

	fail := false
	for _, t := range v.Trends {
		if t.Exceeded {
			fail = true
		}
		if !t.Available && t.Name != "frames_presented" {
			v.Unsupported = append(v.Unsupported, t.Name+": "+t.Reason)
		}
	}
	if fail {
		v.Status = FuzzFAIL
		v.Summary = "至少一个资源指标超过增长阈值，疑似泄漏"
	} else {
		v.Status = FuzzPASS
		v.Summary = "资源指标在阈值内，未见异常增长"
		if len(v.Unsupported) > 0 {
			v.Summary += "（部分指标无数据，未纳入判定）"
		}
	}
	return v
}

func hasPositive(xs []float64) bool {
	for _, x := range xs {
		if !math.IsNaN(x) && x > 0 {
			return true
		}
	}
	return false
}

func trend(name string, xs []float64, maxGrowth, absLimit float64, available bool, reason string) MetricTrend {
	t := MetricTrend{Name: name, Available: available}
	if !available {
		t.Reason = reason
		return t
	}
	valid := make([]float64, 0, len(xs))
	for _, x := range xs {
		if !math.IsNaN(x) {
			valid = append(valid, x)
		}
	}
	if len(valid) == 0 {
		t.Available = false
		t.Reason = reason
		return t
	}
	t.First, t.Last = valid[0], valid[len(valid)-1]
	t.Delta = t.Last - t.First
	if t.First == 0 {
		if t.Last > 0 {
			t.Growth = math.Inf(1)
		} else {
			t.Growth = 1
		}
	} else {
		t.Growth = t.Last / t.First
	}
	t.Slope = leastSquaresSlope(valid)
	t.Monotonic = true
	for i := 1; i < len(valid); i++ {
		if valid[i] < valid[i-1] {
			t.Monotonic = false
			break
		}
	}
	if maxGrowth > 0 && t.Growth > maxGrowth {
		t.Exceeded = true
		t.Reason = fmt.Sprintf("增长 %.2fx 超过阈值 %.2fx", t.Growth, maxGrowth)
	}
	if absLimit > 0 && t.Last > absLimit {
		t.Exceeded = true
		t.Reason = fmt.Sprintf("末值 %.0f 超过绝对值上限 %.0f", t.Last, absLimit)
	}
	return t
}

// leastSquaresSlope 返回 y 对序号 x=0..n-1 的最小二乘斜率。
func leastSquaresSlope(y []float64) float64 {
	n := len(y)
	if n < 2 {
		return 0
	}
	var sumX, sumY, sumXY, sumXX float64
	for i, v := range y {
		x := float64(i)
		sumX += x
		sumY += v
		sumXY += x * v
		sumXX += x * x
	}
	den := float64(n)*sumXX - sumX*sumX
	if den == 0 {
		return 0
	}
	return (float64(n)*sumXY - sumX*sumY) / den
}
