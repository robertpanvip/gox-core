package scene

import (
	"math"
	"strconv"
	"testing"
)

// 评审 P2-#12：Spring/Fling 极端数值边界的遗留缺口（上一轮已修 k/m 的 Inf/NaN、
// 极端 zeta、橡皮筋极大输入）。本文件覆盖仍未处理的四类确定问题：
//   1) omega==0（k/m 下溢）未被 springSpecNumericallySafe 排除；
//   2) NewSpringMotion 的 from/target/v0/nowS 非有限输入未防护；
//   3) Fling v0*tau 溢出（v0、tau 各自有限但乘积 Inf）；
//   4) Sample(nowS) 的非有限时间输入未防护。
//
// 统一期望：任何输入下采样结果都不得出现 NaN/Inf（污染整条动画曲线）。

func finitePair(t *testing.T, label string, pos, vel float64) {
	t.Helper()
	if math.IsNaN(pos) || math.IsInf(pos, 0) || math.IsNaN(vel) || math.IsInf(vel, 0) {
		t.Fatalf("%s 非有限: pos=%v vel=%v", label, pos, vel)
	}
}

// 1) k 极小、m 极大导致 k/m 下溢为 0 → omega=0 → 欠阻尼 b 除零 → NaN。
func TestSpringOmegaUnderflow(t *testing.T) {
	spec := SpringSpec{Stiffness: math.SmallestNonzeroFloat64, Damping: 0, Mass: 1e308}
	if !springSpecNumericallySafe(spec) {
		t.Skip("测试构造失效：该 spec 已被现有校验拒绝（说明此前已修）")
	}
	m := NewSpringMotion(spec, 0, 1, 0, 0)
	for _, ts := range []float64{0, 0.01, 1} {
		pos, vel, _ := m.Sample(ts)
		finitePair(t, "omega=0 下溢", pos, vel)
	}
}

// 2) Spring 构造函数非有限输入：from/target/v0/nowS 任一非有限都不得污染采样。
func TestSpringNonFiniteConstructorArgs(t *testing.T) {
	spec, _ := SpringPreset("snappy")
	cases := []struct {
		name                  string
		from, target, v0, now float64
	}{
		{"from=+Inf", math.Inf(1), 1, 0, 0},
		{"target=NaN", 0, math.NaN(), 0, 0},
		{"v0=+Inf", 0, 1, math.Inf(1), 0},
		{"nowS=NaN", 0, 1, 0, math.NaN()},
	}
	for _, c := range cases {
		m := NewSpringMotion(spec, c.from, c.target, c.v0, c.now)
		for _, ts := range []float64{0, 0.1, 1} {
			pos, vel, _ := m.Sample(ts)
			finitePair(t, c.name, pos, vel)
		}
	}
}

// 3) Fling v0*tau 溢出：v0、tau 各自有限但乘积 Inf → 位移 Inf。
func TestFlingProductOverflow(t *testing.T) {
	m := NewFlingMotion(0, 1e300, 1e300, 0)
	for _, ts := range []float64{0, 0.1, 1} {
		pos, vel, _ := m.Sample(ts)
		finitePair(t, "v0*tau 溢出", pos, vel)
	}
}

// 4) Sample(nowS) 非有限时间输入。
func TestMotionSampleNonFiniteTime(t *testing.T) {
	spec, _ := SpringPreset("bouncy")
	sm := NewSpringMotion(spec, 0, 1, 0, 0)
	fm := NewFlingMotion(0, 1000, DefaultFlingTau, 0)
	for _, now := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		pos, vel, _ := sm.Sample(now)
		finitePair(t, "Spring Sample(非有限时间)", pos, vel)
		pos, vel, _ = fm.Sample(now)
		finitePair(t, "Fling Sample(非有限时间)", pos, vel)
	}
}

// 第二轮复核残留 #3：Fling 仅钳制 v0*tau，未考虑最终位置 from + v0*tau。
// from 与 v0*tau 同号且都很大时，最终位置仍会溢出成 +Inf。
func TestFlingFinalPositionOverflow(t *testing.T) {
	cases := []struct {
		name          string
		from, v0, tau float64
	}{
		{"big-positive-from", 1e308, 1e308, 2},
		{"big-negative-from", -1e308, -1e308, 2},
		{"big-from-small-tau", 1e308, 1e308, 0.33},
	}
	for _, c := range cases {
		m := NewFlingMotion(c.from, c.v0, c.tau, 0)
		for _, ts := range []float64{0, 0.1, 1, 100} {
			pos, vel, _ := m.Sample(ts)
			finitePair(t, c.name, pos, vel)
		}
	}
}

// 第二轮复核残留 #4：Spring 有限输入之间的派生量运算溢出。
// u0 = from - target 溢出、v0 + a*u0 溢出、omega*t 溢出、最终位置/速度溢出。
func TestSpringDerivedOverflow(t *testing.T) {
	spec, _ := SpringPreset("snappy")
	cases := []struct {
		name                  string
		from, target, v0, now float64
	}{
		{"u0-overflow", 1e308, -1e308, 0, 0},
		{"v0-plus-a-u0-overflow", 1e308, -1e308, 1e308, 0},
		{"final-pos-overflow", 1e308, 1e308, 1e308, 0},
		{"omega-t-overflow", 0, 1, 0, 1e308},
	}
	for _, c := range cases {
		m := NewSpringMotion(spec, c.from, c.target, c.v0, c.now)
		for _, ts := range []float64{0, 0.1, 1, 100} {
			pos, vel, _ := m.Sample(ts)
			finitePair(t, c.name+"@"+strconv.FormatFloat(ts, 'f', -1, 64), pos, vel)
		}
	}
}
