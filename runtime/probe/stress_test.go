package probe

import "testing"

func TestAnalyzeStressNotRun(t *testing.T) {
	samples := []ResourceSample{{Iteration: 0, HeapAllocBytes: 1000}}
	v := AnalyzeStress(samples, StressConfig{MinSamples: 5})
	if v.Status != FuzzNOTRUN {
		t.Fatalf("样本不足应为 NOT_RUN, got %s", v.Status)
	}
}

func TestAnalyzeStressUnsupported(t *testing.T) {
	// 后端不上报任何资源数据：全零样本 → UNSUPPORTED，不能当无泄漏 PASS。
	samples := make([]ResourceSample, 12)
	for i := range samples {
		samples[i] = ResourceSample{Iteration: i, Stats: &ResourceStats{}}
	}
	v := AnalyzeStress(samples, StressConfig{MinSamples: 5})
	if v.Status != FuzzUNSUPPORTED {
		t.Fatalf("无资源数据应为 UNSUPPORTED, got %s (%s)", v.Status, v.Summary)
	}
}

func TestAnalyzeStressPass(t *testing.T) {
	// 堆内存稳定在 1MB 附近小幅波动，未超阈值。
	samples := make([]ResourceSample, 12)
	for i := range samples {
		samples[i] = ResourceSample{
			Iteration: i, HeapAllocBytes: uint64(1_000_000 + i*100),
			Stats: &ResourceStats{TextureCount: 5, FramesPresented: i + 1},
		}
	}
	v := AnalyzeStress(samples, StressConfig{MinSamples: 5, MaxHeapGrowth: 2.0})
	if v.Status != FuzzPASS {
		t.Fatalf("稳定资源应为 PASS, got %s (%s)", v.Status, v.Summary)
	}
	if len(v.Trends) != 3 {
		t.Fatalf("应有 3 条趋势, got %d", len(v.Trends))
	}
}

func TestAnalyzeStressFailHeapLeak(t *testing.T) {
	// 堆内存线性暴涨 10 倍，超过 2x 阈值 → FAIL。
	samples := make([]ResourceSample, 12)
	for i := range samples {
		samples[i] = ResourceSample{
			Iteration: i, HeapAllocBytes: uint64(1_000_000 * (i + 1)),
			Stats: &ResourceStats{TextureCount: 5},
		}
	}
	v := AnalyzeStress(samples, StressConfig{MinSamples: 5, MaxHeapGrowth: 2.0})
	if v.Status != FuzzFAIL {
		t.Fatalf("堆暴涨应为 FAIL, got %s (%s)", v.Status, v.Summary)
	}
	found := false
	for _, tr := range v.Trends {
		if tr.Name == "heap_alloc_bytes" && tr.Exceeded {
			found = true
		}
	}
	if !found {
		t.Fatal("未标记 heap 指标超限")
	}
}

func TestAnalyzeStressFailTextureLeak(t *testing.T) {
	samples := make([]ResourceSample, 12)
	for i := range samples {
		samples[i] = ResourceSample{
			Iteration: i, HeapAllocBytes: 1000,
			Stats: &ResourceStats{TextureCount: i + 1},
		}
	}
	v := AnalyzeStress(samples, StressConfig{MinSamples: 5, MaxTextureGrowth: 2.0})
	if v.Status != FuzzFAIL {
		t.Fatalf("纹理暴涨应为 FAIL, got %s (%s)", v.Status, v.Summary)
	}
}

func TestLeastSquaresSlope(t *testing.T) {
	got := leastSquaresSlope([]float64{1, 2, 3, 4, 5})
	if got < 0.99 || got > 1.01 {
		t.Fatalf("斜率应≈1, got %.3f", got)
	}
}
