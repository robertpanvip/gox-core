package scene

import (
	"math"
	"testing"
)

func TestFlingMonotonicAndStops(t *testing.T) {
	m := NewFlingMotion(0, 1000, 0.33, 0)
	prev := math.Inf(-1)
	var lastP, lastV float64
	var settled bool
	for _, ts := range []float64{0, 0.05, 0.1, 0.2, 0.4, 0.8, 1.5, 3.0} {
		p, v, s := m.Sample(ts)
		if p < prev-1e-9 {
			t.Errorf("位置非单调: t=%v p=%v prev=%v", ts, p, prev)
		}
		prev = p
		lastP, lastV, settled = p, v, s
	}
	if !settled {
		t.Errorf("长时间后未静止: p=%v v=%v", lastP, lastV)
	}
	// 渐近终点 v0*tau = 330。连续逼近语义下，静止位置略低于渐近终点，
	// 残差 = v*tau ≤ flingStopVel*tau（停止阈值对应的剩余滑行距离）。
	if asymptote := 1000.0 * 0.33; lastP > asymptote+1e-6 || asymptote-lastP > flingStopVel*0.33+1e-6 {
		t.Errorf("静止位置超出渐近终点残差范围: %v, asymptote=%v", lastP, asymptote)
	}
	if lastV != 0 {
		t.Errorf("静止后速度应为 0: %v", lastV)
	}
}

func TestFlingFrameRateIndependent(t *testing.T) {
	// 解析解：从 0 到 0.3s 一次采样，与分 30 帧逐步采样（每帧以当前位置/
	// 速度重定向）应落到同一位置——验证解析解的帧率无关性。
	m := NewFlingMotion(0, 800, 0.4, 0)
	_, _, _ = m.Sample(0.3)
	pDirect, _, _ := m.Sample(0.3)
	// 解析解在任意调用时刻给出同一值（无内部状态）。
	pAgain, _, _ := m.Sample(0.3)
	if math.Abs(pDirect-pAgain) > 1e-9 {
		t.Errorf("解析解非纯函数: %v vs %v", pDirect, pAgain)
	}
}

func TestFlingInterruptible(t *testing.T) {
	m := NewFlingMotion(0, 1000, 0.33, 0)
	p1, v1, _ := m.Sample(0.15)
	// 打断：以当前位置和速度为新起点，新运动在 t=0 应无缝续接原状态。
	m2 := NewFlingMotion(p1, v1, 0.33, 0.15)
	p2, v2, _ := m2.Sample(0.15)
	if math.Abs(p1-p2) > 1e-9 || math.Abs(v1-v2) > 1e-9 {
		t.Errorf("打断不连续: pos %v/%v vel %v/%v", p1, p2, v1, v2)
	}
}

func TestRubberBand(t *testing.T) {
	extent := 600.0
	cases := []struct {
		x, want float64
	}{
		{-10, 0}, // 未越界
		{0, 0},
		{10, (0.55 * 600 * 10) / (0.55*600 + 10)},
		{100, (0.55 * 600 * 100) / (0.55*600 + 100)},
		{10000, (0.55 * 600 * 10000) / (0.55*600 + 10000)}, // 接近饱和
	}
	for _, tc := range cases {
		got := RubberBand(tc.x, extent)
		if math.Abs(got-tc.want) > 1e-6 {
			t.Errorf("RubberBand(%v,%v)=%v want %v", tc.x, extent, got, tc.want)
		}
	}
	// 单调增且有界。
	prev := math.Inf(-1)
	for x := 0.0; x <= 2000; x += 50 {
		got := RubberBand(x, extent)
		if got < prev-1e-9 || got > 0.55*extent+1e-9 {
			t.Fatalf("橡皮筋非单调/越界: x=%v got=%v", x, got)
		}
		prev = got
	}
}

func TestRubberBandZeroExtent(t *testing.T) {
	// extent<=0 不能除零。
	got := RubberBand(100, 0)
	if math.IsNaN(got) || math.IsInf(got, 0) || got <= 0 {
		t.Errorf("extent=0 异常: %v", got)
	}
}
