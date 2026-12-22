package scene

import (
	"math"
	"strconv"
	"testing"
)

// 第三轮复核 #2-#5：数值安全保护不应破坏物理语义。
// 本文件先复现 4 项语义退化，再作为回归测试；末尾附统一数学性质测试套件。

// #2 欠阻尼分支 b=(v0+a*u0)/wd 在 wd 极小时溢出，Inf*sin(0)=NaN，
// 兜底把 t=0 的初始速度丢掉并误判 settled。
func TestSpringUnderdampedInitialVelAtZero(t *testing.T) {
	spec := SpringSpec{Stiffness: 1e-300, Damping: 0, Mass: 1}
	m := NewSpringMotion(spec, 0, 0, 1e200, 0)
	pos, vel, settled := m.Sample(0)
	finitePair(t, "underdamped t=0", pos, vel)
	if settled {
		t.Error("t=0 带初速 1e200 不应判定已静止")
	}
	if math.Abs(pos) > 1e-12 {
		t.Errorf("t=0 位置应为 from=0，实际 %v", pos)
	}
	if math.Abs(vel-1e200)/1e200 > 1e-6 {
		t.Errorf("t=0 应保留初速 1e200，实际 %v", vel)
	}
	// 极小正时间同样不应因系数溢出丢失初速（此时 sin(wd*t)≈wd*t）。
	pos2, vel2, settled2 := m.Sample(1e-180)
	finitePair(t, "underdamped tiny t", pos2, vel2)
	if settled2 {
		t.Error("极小时间带初速不应判定已静止")
	}
	if math.Abs(vel2-1e200)/1e200 > 1e-6 {
		t.Errorf("极小时间应保留初速 1e200，实际 %v", vel2)
	}
}

// #3 派生量溢出时把 target 也清零，改变了用户指定的目标位置。
// 正确兜底：from=target, v0=0，保留 target 并从目标位置静止。
func TestSpringFallbackPreservesTarget(t *testing.T) {
	spec, _ := SpringPreset("snappy")
	cases := []struct {
		name             string
		from, target, v0 float64
	}{
		{"u0-overflow", 1e308, -1e308, 0},
		{"v0-plus-a-u0-overflow", 1e308, -1e308, 1e308},
	}
	for _, c := range cases {
		m := NewSpringMotion(spec, c.from, c.target, c.v0, 0)
		pos, vel, settled := m.Sample(0)
		finitePair(t, c.name, pos, vel)
		if pos != c.target {
			t.Errorf("%s 回退后应保持 target=%v，实际 pos=%v", c.name, c.target, pos)
		}
		if vel != 0 || !settled {
			t.Errorf("%s 回退后应静止（vel=0, settled=true），实际 vel=%v settled=%v",
				c.name, vel, settled)
		}
	}
}

// #4 无阻尼弹簧不会衰减，omega*t 溢出不能当成收敛。
func TestUndampedSpringNeverSettledOnHugeTime(t *testing.T) {
	spec := SpringSpec{Stiffness: 1e308, Damping: 0, Mass: 1}
	m := NewSpringMotion(spec, 0, 1, 0, 0)
	pos, vel, settled := m.Sample(1e200)
	finitePair(t, "undamped huge time", pos, vel)
	if settled {
		t.Error("无阻尼弹簧不会衰减，超大时间不得判定已收敛")
	}
	// 对照：有阻尼弹簧在超大时间应正常收敛到 target。
	damped := SpringSpec{Stiffness: 225, Damping: 21, Mass: 1}
	dm := NewSpringMotion(damped, 0, 1, 0, 0)
	dpos, dvel, dsettled := dm.Sample(1e200)
	finitePair(t, "damped huge time", dpos, dvel)
	if !dsettled || math.Abs(dpos-1) > 1e-9 {
		t.Errorf("有阻尼弹簧超大时间应收敛到 target=1，实际 pos=%v settled=%v", dpos, dsettled)
	}
}

// #5 反向运动时最终位置本可表示（1e308 - 2e308 = -1e308），
// 却被按最坏同向溢出大幅钳制，改变了物理运动轨迹。
func TestFlingReverseMotionNotClamped(t *testing.T) {
	m := NewFlingMotion(1e308, -1e308, 2, 0)
	pos, vel, _ := m.Sample(100) // t/tau=50，factor≈1，渐近 -1e308
	finitePair(t, "fling reverse", pos, vel)
	want := -1e308
	if math.Abs(pos-want)/math.Abs(want) > 1e-6 {
		t.Errorf("反向运动渐近位置应约 %v（未被过度钳制），实际 %v", want, pos)
	}
	// 对称：负起点 + 正大速度，理论渐近 +1e308。
	m2 := NewFlingMotion(-1e308, 1e308, 2, 0)
	pos2, _, _ := m2.Sample(100)
	finitePair(t, "fling reverse positive", pos2, 0)
	if math.Abs(pos2-1e308)/1e308 > 1e-6 {
		t.Errorf("对称反向运动渐近位置应约 1e308，实际 %v", pos2)
	}
}

// ---------------------------------------------------------------------------
// 统一数学性质测试：初始条件 / 目标保持 / 连续性 / 速度方向 / 有限性 / 极端输入
// ---------------------------------------------------------------------------

func assertFinitePair(t *testing.T, name string, pos, vel float64) {
	t.Helper()
	finitePair(t, name, pos, vel)
}

// 初始条件：t=startS 时位置=from、速度=v0（含负时间钳位）。
func TestMotionPropertiesInitialCondition(t *testing.T) {
	spec, _ := SpringPreset("snappy")
	spring := NewSpringMotion(spec, 2, 5, 1.5, 10)
	for _, ts := range []float64{9, 10} {
		pos, vel, _ := spring.Sample(ts)
		assertFinitePair(t, "spring initial@"+strconv.FormatFloat(ts, 'f', -1, 64), pos, vel)
		if math.Abs(pos-2) > 1e-9 || math.Abs(vel-1.5) > 1e-9 {
			t.Errorf("spring 初始态错误 @%v: pos=%v vel=%v", ts, pos, vel)
		}
	}
	fling := NewFlingMotion(2, 300, DefaultFlingTau, 10)
	for _, ts := range []float64{9, 10} {
		pos, vel, _ := fling.Sample(ts)
		assertFinitePair(t, "fling initial@"+strconv.FormatFloat(ts, 'f', -1, 64), pos, vel)
		if math.Abs(pos-2) > 1e-9 || math.Abs(vel-300) > 1e-9 {
			t.Errorf("fling 初始态错误 @%v: pos=%v vel=%v", ts, pos, vel)
		}
	}
}

// 目标保持：有阻尼弹簧从静止出发最终收敛到 target；数值回退也不改变 target。
func TestMotionPropertiesTargetPreserved(t *testing.T) {
	for _, name := range []string{"smooth", "snappy", "bouncy"} {
		spec, _ := SpringPreset(name)
		m := NewSpringMotion(spec, 0, 1, 0, 0)
		pos, vel, settled := m.Sample(30)
		assertFinitePair(t, "spring "+name+" converge", pos, vel)
		if !settled || math.Abs(pos-1) > 1e-3 {
			t.Errorf("spring %s 应收敛到 1，实际 pos=%v settled=%v", name, pos, settled)
		}
	}
}

// 连续性：相邻采样帧的位置跳变受速度约束，无 NaN/Inf 尖峰。
func TestMotionPropertiesContinuity(t *testing.T) {
	specs := []struct {
		name string
		spec SpringSpec
	}{
		{"smooth", SpringSpec{100, 20, 1}},
		{"snappy", SpringSpec{225, 21, 1}},
		{"bouncy", SpringSpec{169, 11.7, 1}},
	}
	for _, s := range specs {
		m := NewSpringMotion(s.spec, 0, 1, 0, 0)
		dt := 1.0 / 120
		prevPos, prevVel, _ := m.Sample(0)
		for i := 1; i <= 1200; i++ {
			now := float64(i) * dt
			pos, vel, _ := m.Sample(now)
			assertFinitePair(t, s.name+" continuity", pos, vel)
			jump := math.Abs(pos - prevPos)
			maxStep := math.Abs(prevVel)*dt*1.5 + 0.02
			if jump > maxStep {
				t.Fatalf("%s 位置跳变过大 @%v: jump=%v maxStep=%v", s.name, now, jump, maxStep)
			}
			prevPos, prevVel = pos, vel
		}
	}
}

// 速度方向：Fling 单调逼近渐近终点，位置不越过 from+v0*tau。
func TestMotionPropertiesFlingDirection(t *testing.T) {
	for _, c := range []struct {
		name          string
		from, v0, tau float64
	}{
		{"positive", 0, 500, 0.33},
		{"negative", 0, -500, 0.33},
		{"reverse-large", 1e308, -1e308, 2},
	} {
		m := NewFlingMotion(c.from, c.v0, c.tau, 0)
		prev, _, _ := m.Sample(0)
		for _, ts := range []float64{0.01, 0.1, 1, 10, 100} {
			pos, vel, _ := m.Sample(ts)
			assertFinitePair(t, c.name+" direction", pos, vel)
			if c.v0 > 0 && pos < prev-1e-9 {
				t.Errorf("%s 正向滑行位置不应回退: %v -> %v", c.name, prev, pos)
			}
			if c.v0 < 0 && pos > prev+1e-9 {
				t.Errorf("%s 负向滑行位置不应回退: %v -> %v", c.name, prev, pos)
			}
			prev = pos
		}
	}
}

// 有限性：所有极端输入组合下采样结果有限。
func TestMotionPropertiesFiniteUnderExtremes(t *testing.T) {
	spec, _ := SpringPreset("bouncy")
	springCases := []struct{ from, target, v0, now float64 }{
		{1e308, -1e308, 0, 0},
		{1e308, 1e308, 1e308, 0},
		{0, 1, 0, 1e308},
		{math.NaN(), 1, 0, 0},
		{0, math.Inf(1), 0, 0},
		{0, 1, math.Inf(-1), 0},
	}
	for _, c := range springCases {
		m := NewSpringMotion(spec, c.from, c.target, c.v0, c.now)
		for _, ts := range []float64{0, 0.1, 1, 100, 1e308} {
			pos, vel, _ := m.Sample(ts)
			assertFinitePair(t, "spring extreme", pos, vel)
		}
	}
	flingCases := []struct{ from, v0, tau, start float64 }{
		{1e308, 1e308, 2, 0},
		{-1e308, -1e308, 2, 0},
		{1e300, 1e300, 1e300, 0},
		{math.NaN(), 1, 0.33, 0},
		{0, 1, 0, 0},
		{0, 1, -1, 0},
	}
	for _, c := range flingCases {
		m := NewFlingMotion(c.from, c.v0, c.tau, c.start)
		for _, ts := range []float64{0, 0.1, 1, 100, 1e308} {
			pos, vel, _ := m.Sample(ts)
			assertFinitePair(t, "fling extreme", pos, vel)
		}
	}
}
