package widgets

import (
	"testing"

	"github.com/robertpanvip/gox-core/runtime/scene"
)

// TestConcentricRadius 验证 Apple concentric 规则：r_inner = r_outer − inset，
// 带 floor（防 pinched corner）与解析失败安全降级。
func TestConcentricRadius(t *testing.T) {
	cases := []struct {
		name   string
		parent string
		inset  string
		want   string
	}{
		{"面板 r16 内嵌 inset 4 → 12", "16", "4", "12"},
		{"面板 r16 内嵌 inset 8 → 8", "16", "8", "8"},
		{"卡片 r12 内嵌 inset 4 → 8", "12", "4", "8"},
		{"控件 r6 内嵌 inset 2 → 4", "6", "2", "4"},
		{"inset 等于 parent → floor 到 4", "6", "6", "4"},
		{"inset 大于 parent → floor 到 4", "12", "20", "4"},
		{"零 inset → 等于 parent", "16", "0", "16"},
		{"非法 parent → 原样返回", "abc", "4", "abc"},
		{"非法 inset → 原样返回", "16", "x", "16"},
		{"空串 → 原样返回", "", "4", ""},
		{"浮点 parent → 原样返回", "16.5", "4", "16.5"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ConcentricRadius(c.parent, c.inset); got != c.want {
				t.Errorf("ConcentricRadius(%q, %q) = %q, want %q", c.parent, c.inset, got, c.want)
			}
		})
	}
}

// TestConcentricRadiusTokens 验证用真实令牌计算：面板内 inset 4/8 的派生半径，
// 且与预计算的 RadiusNested* 常量一致。
func TestConcentricRadiusTokens(t *testing.T) {
	if got := ConcentricRadius(RadiusModal, "4"); got != "12" {
		t.Errorf("modal 内 inset4 = %q, want 12", got)
	}
	if got := ConcentricRadius(RadiusCard, "4"); got != RadiusNestedInCardS {
		t.Errorf("card 内 inset4 = %q, want %q", got, RadiusNestedInCardS)
	}
	if got := ConcentricRadius(RadiusModal, ConcentricInsetM); got != RadiusNestedInModalM {
		t.Errorf("modal 内 insetM = %q, want %q", got, RadiusNestedInModalM)
	}
	if got := ConcentricRadius(RadiusPanel, ConcentricInsetS); got != RadiusNestedInPanelS {
		t.Errorf("panel 内 insetS = %q, want %q", got, RadiusNestedInPanelS)
	}
}

// TestFilePickerFavoriteConcentricRadius 验证面板内嵌套表面（fp-fav）实际渲染
// concentric 派生半径（r_parent − inset），而不是写死的控件半径。
func TestFilePickerFavoriteConcentricRadius(t *testing.T) {
	st := NewAppleFilePickerState(t.TempDir(), FileOptions{})
	st.Show()
	fp := bindPicker(st, scene.Props{
		"state": st, "title": "打开", "width": "800", "height": "520",
	})
	fav := findByGxRole(fp.Root(), "fp-fav")
	if fav == nil {
		t.Fatal("缺少 fp-fav 收藏项")
	}
	want := ConcentricRadius(RadiusModal, ConcentricInsetM)
	if got := fav.Props["border-radius"]; got != want {
		t.Errorf("fp-fav 圆角 = %v, want concentric %q", got, want)
	}
	if fav.Props["corner-style"] != CornerStyleContinuous {
		t.Errorf("fp-fav corner-style = %v, want %q", fav.Props["corner-style"], CornerStyleContinuous)
	}
}
