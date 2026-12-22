package scene

// nonfinite_audit_test.go — 非有限数值输入与极小幅度的数值边界回归。

import (
	"math"
	"testing"
)

// ① SpringSpec.Valid 必须排除 Inf / NaN。
func TestAudit_SpringValidRejectsNonFinite(t *testing.T) {
	inf := math.Inf(1)
	nan := math.NaN()
	cases := []struct {
		name string
		spec SpringSpec
	}{
		{"inf stiffness", SpringSpec{Stiffness: inf, Damping: 0, Mass: 1}},
		{"inf damping", SpringSpec{Stiffness: 100, Damping: inf, Mass: 1}},
		{"inf mass", SpringSpec{Stiffness: 100, Damping: 0, Mass: inf}},
		{"nan stiffness", SpringSpec{Stiffness: nan, Damping: 0, Mass: 1}},
		{"nan damping", SpringSpec{Stiffness: 100, Damping: nan, Mass: 1}},
		{"nan mass", SpringSpec{Stiffness: 100, Damping: 0, Mass: nan}},
	}
	for _, tc := range cases {
		if tc.spec.Valid() {
			t.Errorf("%s: Valid() 应为 false", tc.name)
		}
	}
	// ParseSpring 对 Inf 字符串应返回 ok=false。
	if _, ok := ParseSpring("spring(Inf, 0, 1)"); ok {
		t.Error("ParseSpring(\"spring(Inf, 0, 1)\") 应返回 ok=false")
	}
}

// ①b 极端有限数值：各字段有限但乘积溢出/下溢时，解析解仍不得产生 NaN/Inf。
func TestAudit_SpringFiniteExtremeNoNaN(t *testing.T) {
	cases := []struct {
		name string
		spec SpringSpec
	}{
		{"huge stiffness*mass", SpringSpec{Stiffness: 1e308, Damping: 1, Mass: 1e308}},
		{"tiny stiffness*mass", SpringSpec{Stiffness: 1e-300, Damping: 1, Mass: 1e-300}},
		{"huge damping", SpringSpec{Stiffness: 1, Damping: 1e308, Mass: 1}},
	}
	for _, tc := range cases {
		m := NewSpringMotion(tc.spec, 0, 1, 0, 0)
		for _, ts := range []float64{0, 0.01, 1, 100} {
			pos, vel, _ := m.Sample(ts)
			if math.IsNaN(pos) || math.IsInf(pos, 0) || math.IsNaN(vel) || math.IsInf(vel, 0) {
				t.Errorf("%s @t=%v: 产生非有限输出 pos=%v vel=%v", tc.name, ts, pos, vel)
			}
		}
	}
}

// ② 极小幅度动画不得在 t=0 被判静止（必须真正运行到目标）。
func TestAudit_SpringTinyAmplitudeNotSkipped(t *testing.T) {
	spec := SpringPresetMust("smooth")
	m := NewSpringMotion(spec, 0, 0.00001, 0, 0)
	pos, _, settled := m.Sample(0)
	if settled {
		t.Errorf("极小幅度动画在 t=0 被判静止，pos=%v", pos)
	}
	if math.Abs(pos) > 1e-9 {
		t.Errorf("t=0 时应仍在起点附近，pos=%v", pos)
	}
	// 长时间后应收敛到目标且静止。
	posEnd, _, settledEnd := m.Sample(3)
	if !settledEnd {
		t.Errorf("长时间后应静止，pos=%v", posEnd)
	}
	if math.Abs(posEnd-0.00001) > 1e-8 {
		t.Errorf("收敛目标错误：got %v want 0.00001", posEnd)
	}
}

// ③ FlingMotion 对非有限 tau/from/v0/startS 应有安全回退，不得产生 NaN/Inf。
func TestAudit_FlingNonFiniteInputs(t *testing.T) {
	nan := math.NaN()
	inf := math.Inf(1)
	cases := []struct {
		name             string
		from, v0, tau, s float64
	}{
		{"nan tau", 0, 1000, nan, 0},
		{"inf tau", 0, 1000, inf, 0},
		{"nan from", nan, 1000, 0.33, 0},
		{"inf from", inf, 1000, 0.33, 0},
		{"nan v0", 0, nan, 0.33, 0},
		{"inf v0", 0, inf, 0.33, 0},
		{"nan startS", 0, 1000, 0.33, nan},
	}
	for _, tc := range cases {
		m := NewFlingMotion(tc.from, tc.v0, tc.tau, tc.s)
		pos, vel, settled := m.Sample(0.1)
		if math.IsNaN(pos) || math.IsInf(pos, 0) || math.IsNaN(vel) || math.IsInf(vel, 0) {
			t.Errorf("%s: 产生非有限输出 pos=%v vel=%v settled=%v", tc.name, pos, vel, settled)
		}
	}
}

// ④ RubberBand 对非有限 extent 应安全回退，不得产生 NaN。
func TestAudit_RubberBandNonFiniteExtent(t *testing.T) {
	inf := math.Inf(1)
	nan := math.NaN()
	for _, extent := range []float64{inf, nan} {
		got := RubberBand(100, extent)
		if math.IsNaN(got) || math.IsInf(got, 0) {
			t.Errorf("extent=%v: RubberBand 产生 %v", extent, got)
		}
	}
}

func SpringPresetMust(name string) SpringSpec {
	s, ok := SpringPreset(name)
	if !ok {
		panic("preset not found: " + name)
	}
	return s
}
