package scene

// physics_boundary_test.go — SpringMotion / FlingMotion 数学边界专项。
// 覆盖用户点名的：极小/极大速度、连续中断、速度方向反转、停止瞬间位置连续性，
// 以及解析解的数值稳定性边界（过阻尼极端 zeta、橡皮筋极大输入）。

import (
	"math"
	"testing"
)

// ---------- SpringMotion ----------

// 过阻尼解析解在极端 zeta 下不能因 zeta-root 的灾难性抵消而「卡死在起点」。
// zeta=1e8 时 sqrt(zeta^2-1) 在 float64 下舍入到 zeta，直接相减得 0，
// 使慢特征根 r1 错误地变成 0，位置恒等于起点、永不趋近目标。
func TestSpringOverdampedExtremeZeta(t *testing.T) {
	spec := SpringSpec{Stiffness: 1, Damping: 2e8, Mass: 1} // zeta = 1e8
	if math.Abs(spec.zeta()-1e8) > 1 {
		t.Fatalf("测试构造错误: zeta=%v", spec.zeta())
	}
	m := NewSpringMotion(spec, 0, 1, 0, 0)
	for _, ts := range []float64{1e6, 1e8, 1e9} {
		pos, vel, _ := m.Sample(ts)
		if math.IsNaN(pos) || math.IsInf(pos, 0) || math.IsNaN(vel) || math.IsInf(vel, 0) {
			t.Fatalf("t=%v 非有限: pos=%v vel=%v", ts, pos, vel)
		}
		if pos <= 0 {
			t.Errorf("极端过阻尼卡死在起点: t=%v pos=%v（应缓慢趋近 1）", ts, pos)
		}
	}
	if pos, _, _ := m.Sample(1e9); pos < 0.9 {
		t.Errorf("极端过阻尼未趋近目标: pos=%v", pos)
	}
}

// 中等过阻尼：验证解析解精度与单调趋近（不越过目标）。
func TestSpringOverdampedMonotonic(t *testing.T) {
	spec := SpringSpec{Stiffness: 100, Damping: 40, Mass: 1} // zeta=2
	m := NewSpringMotion(spec, 0, 1, 0, 0)
	prev := -1.0
	for i := 0; i <= 300; i++ {
		pos, _, _ := m.Sample(float64(i) / 100)
		if pos < prev-1e-9 {
			t.Fatalf("过阻尼出现回退: t=%.2f pos=%.6f prev=%.6f", float64(i)/100, pos, prev)
		}
		if pos > 1+1e-9 {
			t.Fatalf("过阻尼越过目标: t=%.2f pos=%.6f", float64(i)/100, pos)
		}
		prev = pos
	}
	if pos, _, _ := m.Sample(3); math.Abs(pos-1) > 1e-3 {
		t.Errorf("过阻尼未收敛: pos=%v", pos)
	}
}

// 连续多次打断：每次重定向瞬间位置与速度都必须连续（interruptible 语义）。
func TestSpringRepeatedInterruptions(t *testing.T) {
	spec, _ := SpringPreset("bouncy")
	m := NewSpringMotion(spec, 0, 1, 0, 0)
	now := 0.0
	targets := []float64{-1, 1, -0.5, 2, 0, 1.5, -2, 0.5, 1, -1}
	for i, target := range targets {
		now += 0.05
		before, velBefore, _ := m.Sample(now)
		m = m.ReTarget(target, now)
		after, velAfter, _ := m.Sample(now)
		if math.Abs(after-before) > 1e-9 || math.Abs(velAfter-velBefore) > 1e-9 {
			t.Fatalf("第 %d 次打断不连续: pos %v/%v vel %v/%v", i, before, after, velBefore, velAfter)
		}
	}
	// 最终收敛到最后一个目标 -1。
	if pos, _, _ := m.Sample(now + 5); math.Abs(pos-(-1)) > 1e-3 {
		t.Errorf("连续打断后未收敛到最终目标: pos=%v", pos)
	}
}

// 速度方向反转：朝目标运动中被重定向到反方向，打断瞬间速度保留（不归零、不跳变）。
func TestSpringVelocityReversal(t *testing.T) {
	spec, _ := SpringPreset("snappy")
	m := NewSpringMotion(spec, 0, 1, 0, 0)
	at := 0.1
	pos, vel, settled := m.Sample(at)
	if settled || vel <= 0 {
		t.Fatalf("打断时刻应仍在朝目标运动: vel=%v settled=%v", vel, settled)
	}
	m2 := m.ReTarget(-1, at)
	pos2, vel2, _ := m2.Sample(at)
	if math.Abs(pos2-pos) > 1e-9 || math.Abs(vel2-vel) > 1e-9 {
		t.Errorf("反向重定向破坏了速度连续性: pos %v/%v vel %v/%v", pos, pos2, vel, vel2)
	}
	// 新目标在反方向但最终收敛（动量先带着走一段再被拉回）。
	if posEnd, _, _ := m2.Sample(at + 5); math.Abs(posEnd-(-1)) > 1e-3 {
		t.Errorf("反向重定向后未收敛: pos=%v", posEnd)
	}
}

// 零阻尼：纯振荡，有界、无 NaN/Inf，且永不判定静止。
func TestSpringZeroDampingBounded(t *testing.T) {
	spec := SpringSpec{Stiffness: 100, Damping: 0, Mass: 1}
	m := NewSpringMotion(spec, -1, 1, 0, 0) // 振幅 2，pos ∈ [-1, 3]
	for i := 0; i <= 1000; i++ {
		pos, vel, settled := m.Sample(float64(i) / 100)
		if math.IsNaN(pos) || math.IsInf(pos, 0) || math.IsNaN(vel) || math.IsInf(vel, 0) {
			t.Fatalf("t=%.2f 非有限: pos=%v vel=%v", float64(i)/100, pos, vel)
		}
		if pos < -1.001 || pos > 3.001 {
			t.Fatalf("零阻尼振幅越界: t=%.2f pos=%v", float64(i)/100, pos)
		}
		if settled {
			t.Fatalf("零阻尼不应判定静止: t=%.2f", float64(i)/100)
		}
	}
}

// 极小/极大初速：解析解不溢出，足够久后收敛到目标。
func TestSpringExtremeInitialVelocity(t *testing.T) {
	for _, v0 := range []float64{1e-9, -1e-9, 1e6, -1e6} {
		spec, _ := SpringPreset("snappy")
		m := NewSpringMotion(spec, 0, 1, v0, 0)
		pos, vel, _ := m.Sample(0)
		if pos != 0 || vel != v0 {
			t.Errorf("v0=%v 初始态错误: pos=%v vel=%v", v0, pos, vel)
		}
		for _, ts := range []float64{0.01, 1, 10} {
			p, v, _ := m.Sample(ts)
			if math.IsNaN(p) || math.IsInf(p, 0) || math.IsNaN(v) || math.IsInf(v, 0) {
				t.Fatalf("v0=%v t=%v 非有限: pos=%v vel=%v", v0, ts, p, v)
			}
		}
		if p, _, _ := m.Sample(20); math.Abs(p-1) > 1e-3 {
			t.Errorf("v0=%v 未收敛: pos=%v", v0, p)
		}
	}
}

// ---------- FlingMotion ----------

// 停止瞬间位置连续性：速度降到静止阈值后，位置不能跳到渐近终点。
// 当前实现直接返回 from+v0*tau，与停止前最后一帧相差约 v_stop*tau（~2.6px），
// 造成可见的位置跳变。
func TestFlingStopPositionContinuity(t *testing.T) {
	m := NewFlingMotion(0, 1000, DefaultFlingTau, 0)
	dt := 1.0 / 60.0
	prevPos, prevVel := 0.0, 1000.0
	for i := 1; i <= 600; i++ {
		now := float64(i) * dt
		pos, vel, settled := m.Sample(now)
		jump := math.Abs(pos - prevPos)
		maxStep := math.Abs(prevVel)*dt*1.2 + 0.01
		if jump > maxStep {
			t.Fatalf("停止瞬间位置跳变: frame=%d t=%.4f prevPos=%.6f pos=%.6f jump=%.6f maxStep=%.6f vel=%.3f settled=%v",
				i, now, prevPos, pos, jump, maxStep, vel, settled)
		}
		prevPos, prevVel = pos, vel
		if settled {
			break
		}
	}
}

// 极小初速（低于静止阈值）：起点不能瞬间跳到渐近终点。
func TestFlingTinyInitialVelocityNoJump(t *testing.T) {
	m := NewFlingMotion(10, 5, DefaultFlingTau, 0) // |v0|=5 < 8
	pos, vel, settled := m.Sample(0)
	if math.Abs(pos-10) > 1e-9 {
		t.Errorf("极小初速在起点跳变: pos=%v want 10", pos)
	}
	if !settled || vel != 0 {
		t.Errorf("极小初速应立即静止: vel=%v settled=%v", vel, settled)
	}
}

// 极大速度：解析解有限、单调、不溢出。
func TestFlingExtremeVelocity(t *testing.T) {
	m := NewFlingMotion(0, 1e9, DefaultFlingTau, 0)
	prev := math.Inf(-1)
	for _, ts := range []float64{0, 0.1, 1, 10, 100} {
		pos, vel, _ := m.Sample(ts)
		if math.IsNaN(pos) || math.IsInf(pos, 0) || math.IsNaN(vel) || math.IsInf(vel, 0) {
			t.Fatalf("t=%v 非有限: pos=%v vel=%v", ts, pos, vel)
		}
		if pos < prev-1e-9 {
			t.Fatalf("极大速度下位置回退: t=%v pos=%v", ts, pos)
		}
		prev = pos
	}
}

// 反向速度：单调递减、停止连续、收敛到 from+v0*tau。
func TestFlingNegativeVelocityContinuity(t *testing.T) {
	m := NewFlingMotion(0, -1000, DefaultFlingTau, 0)
	dt := 1.0 / 60.0
	prevPos, prevVel := 0.0, -1000.0
	for i := 1; i <= 600; i++ {
		now := float64(i) * dt
		pos, vel, settled := m.Sample(now)
		if pos > prevPos+1e-9 {
			t.Fatalf("反向滑行位置回涨: t=%.4f pos=%.6f prev=%.6f", now, pos, prevPos)
		}
		jump := prevPos - pos
		maxStep := math.Abs(prevVel)*dt*1.2 + 0.01
		if jump > maxStep {
			t.Fatalf("反向停止瞬间跳变: frame=%d jump=%.6f maxStep=%.6f vel=%.3f settled=%v", i, jump, maxStep, vel, settled)
		}
		prevPos, prevVel = pos, vel
		if settled {
			break
		}
	}
	// 连续逼近：终点略低于渐近终点，残差 ≤ flingStopVel*tau。
	asymptote := -1000.0 * DefaultFlingTau
	if prevPos < asymptote-1e-6 || prevPos > asymptote+flingStopVel*DefaultFlingTau+1e-6 {
		t.Errorf("反向滑行终点超出残差范围: pos=%v asymptote=%v", prevPos, asymptote)
	}
}

// 橡皮筋极大输入：c*x 溢出会导致 NaN/Inf，应饱和到 c。
func TestRubberBandExtremeInput(t *testing.T) {
	extent := 600.0
	cap := RubberConstant * extent
	for _, x := range []float64{1e100, 1e200, 1e308} {
		got := RubberBand(x, extent)
		if math.IsNaN(got) || math.IsInf(got, 0) {
			t.Fatalf("x=%v 非有限: %v", x, got)
		}
		if got > cap+1e-9 {
			t.Errorf("x=%v 超过饱和上限: %v > %v", x, got, cap)
		}
	}
}
