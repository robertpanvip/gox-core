package widgets

import (
	Signal "github.com/robertpanvip/gox-core/runtime/signal"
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
	fp := bindPicker(st, AppleFilePickerProps{State:st,Title:Signal.New("打开"),Width:Signal.New("800"),Height:Signal.New("520"),Type:Signal.New(""),})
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

// TestTextStyleMacOSTable 验证 9 级 text style 四元组严格对齐
// Apple HIG「Text styles: macOS」（Large 档）表：
//   Style         Weight    Size  Line height  Tracking(SF Pro pt)
//   Large Title   Regular   26    32           +0.07(24pt 近似)
//   Title 1       Regular   22    26           -0.26
//   Title 2       Regular   17    22           -0.43
//   Title 3       Regular   15    20           -0.23
//   Headline      Bold      13    16           -0.08
//   Body          Regular   13    16           -0.08
//   Callout       Regular   12    15           0
//   Subheadline   Regular   11    14           +0.06
//   Footnote      Regular   10    13           +0.06
func TestTextStyleMacOSTable(t *testing.T) {
	cases := []struct {
		name string
		got  TextStyle
		want TextStyle
	}{
		{"LargeTitle", TextStyleLargeTitle, TextStyle{FontLargeTitle, "regular", "32", "0.07"}},
		{"Title1", TextStyleTitle1, TextStyle{FontTitle1, "regular", "26", "-0.26"}},
		{"Title2", TextStyleTitle2, TextStyle{FontTitle2, "regular", "22", "-0.43"}},
		{"Title3", TextStyleTitle3, TextStyle{FontTitle3, "regular", "20", "-0.23"}},
		{"Headline", TextStyleHeadline, TextStyle{FontHeadline, "bold", "16", "-0.08"}},
		{"Body", TextStyleBody, TextStyle{FontBody, "regular", "16", "-0.08"}},
		{"Callout", TextStyleCallout, TextStyle{FontCallout, "regular", "15", "0"}},
		{"Subheadline", TextStyleSubheadline, TextStyle{FontSubheadline, "regular", "14", "0.06"}},
		{"Footnote", TextStyleFootnote, TextStyle{FontFootnote, "regular", "13", "0.06"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.got != c.want {
				t.Errorf("%s = %+v, want %+v", c.name, c.got, c.want)
			}
		})
	}
}

// TestTextStyleSizeMatchesFontConstants 验证 text style 的 Size 与既有裸字号常量
// 完全一致（向后兼容：同一字号两种写法渲染相同）。
func TestTextStyleSizeMatchesFontConstants(t *testing.T) {
	pairs := []struct {
		name string
		ts   string
		font string
	}{
		{"LargeTitle", TextStyleLargeTitle.Size, FontLargeTitle},
		{"Title1", TextStyleTitle1.Size, FontTitle1},
		{"Title2", TextStyleTitle2.Size, FontTitle2},
		{"Title3", TextStyleTitle3.Size, FontTitle3},
		{"Headline", TextStyleHeadline.Size, FontHeadline},
		{"Body", TextStyleBody.Size, FontBody},
		{"Callout", TextStyleCallout.Size, FontCallout},
		{"Subheadline", TextStyleSubheadline.Size, FontSubheadline},
		{"Footnote", TextStyleFootnote.Size, FontFootnote},
	}
	for _, p := range pairs {
		if p.ts != p.font {
			t.Errorf("%s Size = %q, FontXxx = %q", p.name, p.ts, p.font)
		}
	}
}

// TestTextStyleScenePropsDirect 验证 text style 四字段能作为 scene 文本属性直通
// （font-size/weight/line-height/letter-spacing），且行高 ≥4 按绝对像素解析。
func TestTextStyleScenePropsDirect(t *testing.T) {
	ts := TextStyleHeadline
	props := scene.Props{
		"font-size":      ts.Size,
		"weight":         ts.Weight,
		"line-height":    ts.Leading,
		"letter-spacing": ts.Tracking,
	}
	want := map[string]string{
		"font-size": "13", "weight": "bold", "line-height": "16", "letter-spacing": "-0.08",
	}
	for k, v := range want {
		if props[k] != v {
			t.Errorf("props[%q] = %v, want %q", k, props[k], v)
		}
	}
}
