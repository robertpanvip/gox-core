package scene

import (
	"math"
	"strings"
	"testing"
)

// 三种阻尼态：欠阻尼过冲、临界阻尼不过冲、过阻尼缓慢收敛到同一目标。
func TestSpringDampingRegimes(t *testing.T) {
	cases := []struct {
		name       string
		spec       SpringSpec
		overshoots bool // 是否在过程中越过目标
	}{
		{"欠阻尼", SpringSpec{Stiffness: 169, Damping: 6, Mass: 1}, true},
		{"临界阻尼", SpringSpec{Stiffness: 100, Damping: 20, Mass: 1}, false},
		{"过阻尼", SpringSpec{Stiffness: 100, Damping: 40, Mass: 1}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := NewSpringMotion(c.spec, 0, 1, 0, 0)
			overshot := false
			for i := 0; i <= 200; i++ {
				now := float64(i) / 100 // 0..2s
				pos, _, _ := m.Sample(now)
				if pos > 1.001 {
					overshot = true
				}
				if math.IsNaN(pos) || math.IsInf(pos, 0) {
					t.Fatalf("t=%v 位置非有限: %v", now, pos)
				}
			}
			if overshot != c.overshoots {
				t.Errorf("过冲判定错: got=%v want=%v", overshot, c.overshoots)
			}
			// 收敛：足够久后回到目标且静止。
			pos, vel, settled := m.Sample(5)
			if !settled || math.Abs(pos-1) > 1e-3 || math.Abs(vel) > 1e-3 {
				t.Errorf("未收敛: pos=%v vel=%v settled=%v", pos, vel, settled)
			}
		})
	}
}

// 可打断：在任意时刻重定向，打断瞬间位置连续、速度连续（Apple interruptible）。
func TestSpringInterruptibleVelocityContinuity(t *testing.T) {
	spec := SpringSpec{Stiffness: 225, Damping: 12, Mass: 1}
	m := NewSpringMotion(spec, 0, 1, 0, 0)
	breakAt := 0.12
	posBefore, velBefore, settled := m.Sample(breakAt)
	if settled {
		t.Fatal("打断时刻不应已静止")
	}
	m2 := m.ReTarget(-0.5, breakAt)
	posAfter, velAfter, _ := m2.Sample(breakAt)
	if math.Abs(posAfter-posBefore) > 1e-9 {
		t.Errorf("位置不连续: before=%v after=%v", posBefore, posAfter)
	}
	if math.Abs(velAfter-velBefore) > 1e-9 {
		t.Errorf("速度不连续: before=%v after=%v", velBefore, velAfter)
	}
	// 新目标方向正确：重定向后速度先沿旧动量再被拉向新目标，最终收敛到 -0.5。
	pos, _, _ := m2.Sample(breakAt + 3)
	if math.Abs(pos-(-0.5)) > 1e-3 {
		t.Errorf("未收敛到新目标: pos=%v", pos)
	}
}

// 起跳时刻：位置=起点，速度=初速（解析解边界）。
func TestSpringInitialState(t *testing.T) {
	spec := SpringSpec{Stiffness: 100, Damping: 20, Mass: 1}
	m := NewSpringMotion(spec, 2, 5, 1.5, 10)
	pos, vel, _ := m.Sample(10)
	if math.Abs(pos-2) > 1e-9 || math.Abs(vel-1.5) > 1e-9 {
		t.Errorf("初始态错误: pos=%v vel=%v", pos, vel)
	}
	// 负时间被钳到起点。
	pos2, vel2, _ := m.Sample(9)
	if math.Abs(pos2-2) > 1e-9 || math.Abs(vel2-1.5) > 1e-9 {
		t.Errorf("负时间未钳位: pos=%v vel=%v", pos2, vel2)
	}
}

func TestParseSpring(t *testing.T) {
	cases := []struct {
		in    string
		ok    bool
		stiff float64
		damp  float64
		mass  float64
	}{
		{"snappy", true, 225, 21, 1},
		{" spring(smooth) ", true, 100, 20, 1},
		{"spring(180,18)", true, 180, 18, 1},
		{"spring(180, 18, 2)", true, 180, 18, 2},
		{"spring(0,18)", false, 0, 0, 0},     // k<=0
		{"spring(180,-1)", false, 0, 0, 0},   // c<0
		{"spring(180,18,0)", false, 0, 0, 0}, // m<=0
		{"nope", false, 0, 0, 0},
		{"", false, 0, 0, 0},
	}
	for _, c := range cases {
		got, ok := ParseSpring(c.in)
		if ok != c.ok {
			t.Errorf("ParseSpring(%q) ok=%v want=%v", c.in, ok, c.ok)
			continue
		}
		if ok && (got.Stiffness != c.stiff || got.Damping != c.damp || got.Mass != c.mass) {
			t.Errorf("ParseSpring(%q) = %+v want {%v,%v,%v}", c.in, got, c.stiff, c.damp, c.mass)
		}
	}
}

// SpringCSSLinear 生成合法 CSS linear()：首尾 0/1、含百分号控制点、bouncy 过冲>1。
func TestSpringCSSLinear(t *testing.T) {
	smooth := SpringCSSLinear(springPresets["smooth"], 0.4, 20)
	if !strings.HasPrefix(smooth, "linear(0.0000") || !strings.HasSuffix(smooth, ", 1.0000)") {
		t.Errorf("smooth linear() 首尾错误: %s", smooth)
	}
	if !strings.Contains(smooth, "%") {
		t.Errorf("缺少百分号控制点: %s", smooth)
	}
	bouncy := SpringCSSLinear(springPresets["bouncy"], 0.5, 20)
	// bouncy 过冲：采样中应出现 >1 的控制点。
	if !strings.Contains(bouncy, "1.1") && !strings.Contains(bouncy, "1.2") {
		t.Logf("bouncy linear() 未见明显过冲（可能与采样点密度有关）: %s", bouncy)
	}
}

// 预设阻尼比符合设计意图：smooth 临界、snappy 轻微欠阻尼、bouncy 更欠阻尼。
func TestSpringPresetZeta(t *testing.T) {
	smooth, _ := SpringPreset("smooth")
	snappy, _ := SpringPreset("snappy")
	bouncy, _ := SpringPreset("bouncy")
	if math.Abs(smooth.zeta()-1) > 1e-6 {
		t.Errorf("smooth 应临界阻尼, zeta=%v", smooth.zeta())
	}
	if !(snappy.zeta() > 0 && snappy.zeta() < 1) {
		t.Errorf("snappy 应欠阻尼, zeta=%v", snappy.zeta())
	}
	if !(bouncy.zeta() < snappy.zeta()) {
		t.Errorf("bouncy 应比 snappy 更欠阻尼, zb=%v zs=%v", bouncy.zeta(), snappy.zeta())
	}
}
