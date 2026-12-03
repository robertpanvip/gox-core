package widgets

import (
	"testing"
)

func TestParseHexColor(t *testing.T) {
	cases := []struct {
		in          string
		r, g, b, a  int
		ok          bool
	}{
		{"#000000", 0, 0, 0, 255, true},
		{"#ffffff", 255, 255, 255, 255, true},
		{"#0a84ff", 10, 132, 255, 255, true},
		{"#fff", 255, 255, 255, 255, true},
		{"#00ff0088", 0, 255, 0, 136, true}, // #rrggbbaa
		{"", 0, 0, 0, 0, false},
		{"0a84ff", 0, 0, 0, 0, false}, // 缺 #
		{"#ggg", 0, 0, 0, 0, false},
		{"#12345", 0, 0, 0, 0, false},
	}
	for _, c := range cases {
		r, g, b, a, ok := parseHexColor(c.in)
		if ok != c.ok || (ok && (r != c.r || g != c.g || b != c.b || a != c.a)) {
			t.Errorf("parseHexColor(%q) = (%d,%d,%d,%d,%v), want (%d,%d,%d,%d,%v)",
				c.in, r, g, b, a, ok, c.r, c.g, c.b, c.a, c.ok)
		}
	}
}

func TestShiftHexClampAndAlpha(t *testing.T) {
	if got := shiftHex("#0a84ff", 26); got != "#249eff" {
		t.Errorf("提亮 = %s, want #249eff", got)
	}
	if got := shiftHex("#000000", -50); got != "#000000" {
		t.Errorf("压暗钳制下界 = %s, want #000000", got)
	}
	if got := shiftHex("#ffffff", 50); got != "#ffffff" {
		t.Errorf("提亮钳制上界 = %s, want #ffffff", got)
	}
	// alpha 通道原样保留（#2c2c2ecc → alpha=cc）
	if got := shiftHex("#2c2c2ecc", 10); got != "#363638cc" {
		t.Errorf("alpha 保留 = %s, want #363638cc", got)
	}
	// 非法输入原样返回
	if got := shiftHex("transparent", 10); got != "transparent" {
		t.Errorf("非法色原样返回 = %s", got)
	}
}

func TestStateColorDirection(t *testing.T) {
	// 深色底（蓝 #0a84ff）：hover 提亮、active 比 hover 更亮（深色档位 +10 < +26）
	hoverDark := stateColor("#0a84ff", false)
	activeDark := stateColor("#0a84ff", true)
	if hoverDark == "#0a84ff" {
		t.Error("深色底 hover 应有变化")
	}
	if hoverDark != "#249eff" {
		t.Errorf("深色底 hover = %s, want #249eff", hoverDark)
	}
	if activeDark != "#148eff" {
		t.Errorf("深色底 active = %s, want #148eff", activeDark)
	}

	// 浅色底（#ffffff）：hover 压暗、active 更暗
	hoverLight := stateColor("#ffffff", false)
	activeLight := stateColor("#ffffff", true)
	if hoverLight != "#ebebeb" {
		t.Errorf("浅色底 hover = %s, want #ebebeb", hoverLight)
	}
	if activeLight != "#dddddd" {
		t.Errorf("浅色底 active = %s, want #dddddd", activeLight)
	}

	// 非法色原样返回
	if got := stateColor("none", false); got != "none" {
		t.Errorf("非法色原样返回 = %s", got)
	}
}

func TestPseudoBgStyle(t *testing.T) {
	got := pseudoBgStyle("#0a84ff", false)
	want := `{"bg":"#249eff","border":"#249eff"}`
	if got != want {
		t.Errorf("pseudoBgStyle hover = %s, want %s", got, want)
	}
	gotA := pseudoBgStyle("#0a84ff", true)
	wantA := `{"bg":"#148eff","border":"#148eff"}`
	if gotA != wantA {
		t.Errorf("pseudoBgStyle active = %s, want %s", gotA, wantA)
	}
	// getter 返回任意类型也能兜底
	if got := pseudoBgStyle(123, false); got == "" || got == `{}` {
		t.Errorf("非颜色输入不应产生空子表: %s", got)
	}
}
