package widgets

import (
	"fmt"
	"testing"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
	"github.com/robertpanvip/gox-core/runtime/signal"
)

func TestThemeDefaults(t *testing.T) {
	if DarkTheme.Name != "dark" || LightTheme.Name != "light" {
		t.Error("主题名错误")
	}
	if DarkTheme.Bg == LightTheme.Bg {
		t.Error("明暗主题底色应不同")
	}
	// HIG 2025+ 系统蓝：亮 #0088FF / 暗 #0091FF（旧 #007AFF 已 stale）。
	if DarkTheme.Accent != AppleBlue || LightTheme.Accent != LightBlue {
		t.Error("强调色错误")
	}
}

func TestThemeToken(t *testing.T) {
	tests := []struct{ name, want string }{
		{"accent", AppleBlue},
		{"bg", AppleWindowBg},
		{"radius-card", RadiusCard},
		{"RadiusCard", RadiusCard},
		{"radius_card", RadiusCard},
		{"error", AppleRed},
		{"space-2", Space2},
		{"nonexistent", ""},
	}
	for _, tt := range tests {
		if got := themeToken(DarkTheme, tt.name); got != tt.want {
			t.Errorf("themeToken(%q) = %q, want %q", tt.name, got, tt.want)
		}
	}
}

// TestEditorSelectFgToken 验证选中文字前景 token：深色主题浅字、浅色主题深字，
// 与选区背景（selectSolid）形成足够对比，解决"选中高亮看不清文字"。
func TestEditorSelectFgToken(t *testing.T) {
	dfg := themeToken(DarkTheme, "editorselectfg")
	dbg := themeToken(DarkTheme, "editorselectsolid")
	lfg := themeToken(LightTheme, "editorselectfg")
	lbg := themeToken(LightTheme, "editorselectsolid")
	if dfg != "#ffffff" || lfg != "#1d1d1f" {
		t.Errorf("选中前景色错误: dark=%q light=%q", dfg, lfg)
	}
	if dfg == dbg || lfg == lbg {
		t.Errorf("选中前景与背景不得相同: dark %q/%q light %q/%q", dfg, dbg, lfg, lbg)
	}
	if DarkTheme.EditorSelectFg != dfg || LightTheme.EditorSelectFg != lfg {
		t.Error("Theme 字段与 token 映射不一致")
	}
}

func TestUseTokenReactive(t *testing.T) {
	// 先切到确保的初始态，避免测试间 themeCtx 全局状态串扰。
	SetTheme(DarkTheme)
	accent := UseToken("accent")
	if accent() != AppleBlue {
		t.Fatalf("初始强调色应为 %q, got %q", AppleBlue, accent())
	}
	SetTheme(LightTheme)
	if accent() != LightBlue {
		t.Errorf("切浅色后 accent getter 应为 %s, got %q", LightBlue, accent())
	}
	SetTheme(DarkTheme) // 复位，避免影响其它测试
}

func TestLegacyThemeTokensFollowSetTheme(t *testing.T) {
	SetTheme(DarkTheme)
	if ThemeBg != DarkTheme.Bg || ThemeText != DarkTheme.Text || ThemeAccent != DarkTheme.Accent {
		t.Fatalf("深色旧令牌未同步: bg=%q text=%q accent=%q", ThemeBg, ThemeText, ThemeAccent)
	}
	if tones["primary"] != DarkTheme.Accent || ShadowCard != DarkTheme.ShadowCard {
		t.Fatalf("深色 tone/阴影未同步: tone=%q shadow=%q", tones["primary"], ShadowCard)
	}

	SetTheme(LightTheme)
	defer SetTheme(DarkTheme)
	checks := []struct{ name, got, want string }{
		{"ThemeBg", ThemeBg, LightTheme.Bg},
		{"ThemePanel", ThemePanel, LightTheme.Panel},
		{"ThemeText", ThemeText, LightTheme.Text},
		{"ThemeMuted", ThemeMuted, LightTheme.Muted},
		{"ThemeAccent", ThemeAccent, LightTheme.Accent},
		{"tones[primary]", tones["primary"], LightTheme.Accent},
		{"ShadowCard", ShadowCard, LightTheme.ShadowCard},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.name, c.got, c.want)
		}
	}
}

func TestTextUsesCurrentThemeToken(t *testing.T) {
	SetTheme(LightTheme)
	defer SetTheme(DarkTheme)
	inst := Text(TextProps{Value: signal.New("浅色文字"), Tone: signal.New("muted"), Size: signal.New("14"), Weight: signal.New("normal"), Align: signal.New("")})
	if got := findAttrDeep(inst.Root(), "color"); got != LightTheme.Muted {
		t.Errorf("浅色主题 muted 文本颜色 = %q, want %q", got, LightTheme.Muted)
	}
}

func TestUseThemeDrivesComponentSlot(t *testing.T) {
	SetTheme(DarkTheme)
	use := UseTheme()
	inst := scene.Render(scene.Template{Ops: []scene.Op{
		el("span"), dynChild(0), closeEl(),
	}, N: 1}, func() any { return use().Name })
	inst.BindReactive(signal.Effect)
	paint := func() string { return scene.TextBackend{}.Paint(inst.Root()) }
	if got := paint(); !containsStr(got, "dark") {
		t.Fatalf("初始应为 dark: %q", got)
	}
	SetTheme(LightTheme)
	if got := paint(); !containsStr(got, "light") {
		t.Errorf("切换后应重绘为 light: %q", got)
	}
	SetTheme(DarkTheme)
}

func TestThemeProvider(t *testing.T) {
	SetTheme(DarkTheme)
	var inside *scene.Instance
	prov := ThemeProvider(ThemeProviderProps{
		Value: LightTheme,
		Children: func() any {
			use := UseTheme()
			inside = scene.Render(scene.Template{Ops: []scene.Op{
				el("span"), dynChild(0), closeEl(),
			}, N: 1}, func() any { return use().Name })
			return inside
		},
	})
	if got := (scene.TextBackend{}).Paint(inside.Root()); !containsStr(got, "light") {
		t.Errorf("子树内应读 light 主题, got %q", got)
	}
	if CurrentTheme().Name != "dark" {
		t.Errorf("ThemeProvider 不应改全局主题（子树隔离）, got %q", CurrentTheme().Name)
	}
	if findByGxRole(prov.Root(), "context-provider") == nil {
		t.Error("缺少 context-provider 容器")
	}
	SetTheme(DarkTheme)
}

// TestSpaceTokenScale 验证间距标度全量入 Theme（space1–space8），两套主题同值。
func TestSpaceTokenScale(t *testing.T) {
	for _, th := range []Theme{DarkTheme, LightTheme} {
		for _, tt := range []struct{ key, want string }{
			{"space-1", Space1}, {"space-2", Space2}, {"space-3", Space3}, {"space-4", Space4},
			{"space-5", Space5}, {"space-6", Space6}, {"space-8", Space8},
		} {
			if got := themeToken(th, tt.key); got != tt.want {
				t.Errorf("%s themeToken(%q) = %q want %q", th.Name, tt.key, got, tt.want)
			}
		}
	}
}

// TestShadowTokensPerTheme 验证阴影令牌按主题取值：浅色比深色更淡（HIG），
// 且 radius/font/height 令牌在两套主题都可读——非颜色令牌不再是静态常量专属。
func TestShadowTokensPerTheme(t *testing.T) {
	// 阴影 token 按 Apple HIG 重定（低 alpha / 大 blur / 近零 offset），具体值会
	// 随设计评审调整；断言跟随主题字段而非硬编码，避免 token 调参误报。
	if themeToken(LightTheme, "shadow-card") != LightTheme.ShadowCard {
		t.Errorf("浅色 shadow-card 未走 Theme 字段: %q", themeToken(LightTheme, "shadow-card"))
	}
	if themeToken(DarkTheme, "shadow-card") != DarkTheme.ShadowCard {
		t.Error("深色 shadow-card 未走 Theme 字段")
	}
	if themeToken(LightTheme, "shadow-card") == themeToken(DarkTheme, "shadow-card") {
		t.Error("明暗 shadow-card 不应同值")
	}
	for _, k := range []string{"radius-panel", "font-headline", "control-height", "row-height"} {
		if themeToken(DarkTheme, k) == "" || themeToken(LightTheme, k) == "" {
			t.Errorf("令牌 %q 未在主题中生效", k)
		}
	}
}

// TestUseTokenInsideProviderSubtree 验证非颜色令牌同样吃子树主题：
// Provider(浅色) 子树内 UseToken 读到浅色阴影；子树外全局仍为深色（隔离）。
func TestUseTokenInsideProviderSubtree(t *testing.T) {
	SetTheme(DarkTheme)
	var got string
	prov := ThemeProvider(ThemeProviderProps{
		Value: LightTheme,
		Children: func() any {
			got = UseToken("shadow-card")()
			return Text(TextProps{Value: signal.New("x"), Tone: signal.New(""), Size: signal.New(FontBody), Weight: signal.New("normal"), Align: signal.New("")})
		},
	})
	if prov == nil {
		t.Fatal("provider 为空")
	}
	if got != LightTheme.ShadowCard {
		t.Fatalf("子树内 shadow-card=%q want 浅色 %q", got, LightTheme.ShadowCard)
	}
	if UseToken("shadow-card")() != DarkTheme.ShadowCard {
		t.Error("子树外不应受 Provider 影响（子树隔离）")
	}
	SetTheme(DarkTheme)
}

// TestHIG2025SystemColors 固化 Apple HIG 2025-06 更新后的系统色，
// 防止回退到 stale 值（#007AFF / #FF3B30 / #FF9500 / #AF52DE …）。
func TestHIG2025SystemColors(t *testing.T) {
	stale := map[string]string{
		"LightBlue": "#007aff", "DarkBlue": "#0a84ff", "LightRed": "#ff3b30",
		"DarkRed": "#FF453A", "LightOrange": "#ff9500", "DarkOrange": "#FF9F0A",
		"LightPurple": "#af52de", "DarkPurple": "#BF5AF2", "LightIndigo": "#5856d6",
		"DarkIndigo": "#5E5CE6", "LightTeal": "#30b0c7", "DarkTeal": "#40CBE0",
		"LightCyan": "#32ade6", "DarkCyan": "#64D2FF", "LightMint": "#00c7be",
		"DarkMint": "#63E6E2",
	}
	current := map[string]string{
		"LightBlue": LightBlue, "DarkBlue": DarkBlue, "LightRed": LightRed, "DarkRed": DarkRed,
		"LightOrange": LightOrange, "DarkOrange": DarkOrange, "LightPurple": LightPurple,
		"DarkPurple": DarkPurple, "LightIndigo": LightIndigo, "DarkIndigo": DarkIndigo,
		"LightTeal": LightTeal, "DarkTeal": DarkTeal, "LightCyan": LightCyan, "DarkCyan": DarkCyan,
		"LightMint": LightMint, "DarkMint": DarkMint,
	}
	for name, want := range current {
		if stale[name] == want {
			t.Errorf("%s 仍是 2025 前的 stale 值 %q", name, want)
		}
	}
	// 关键锚点：默认蓝必须是 #0088FF/#0091FF。
	if LightBlue != "#0088FF" || DarkBlue != "#0091FF" {
		t.Errorf("系统蓝错误: light=%s dark=%s", LightBlue, DarkBlue)
	}
}

// TestTealCyanDistinct 验证 teal/cyan 是两个独立颜色，不再错误地共用同一值。
func TestTealCyanDistinct(t *testing.T) {
	if LightTeal == LightCyan || DarkTeal == DarkCyan {
		t.Error("teal 与 cyan 不得相同")
	}
	if appleTones["teal"] != AppleTeal || appleTones["cyan"] != AppleCyan {
		t.Error("appleTones 的 teal/cyan 映射错误")
	}
	if themeToken(DarkTheme, "teal") != DarkTeal || themeToken(DarkTheme, "cyan") != DarkCyan {
		t.Error("themeToken 的 teal/cyan 映射错误")
	}
	if toneToken(DarkTheme, "teal") != DarkTeal || toneToken(DarkTheme, "cyan") != DarkCyan {
		t.Error("toneToken 的 teal/cyan 映射错误")
	}
}

// TestIncreasedContrastTokens 验证 IC 令牌可被 UseToken 读取，且明暗各有一套。
func TestIncreasedContrastTokens(t *testing.T) {
	for _, name := range []string{"accent-ic", "success-ic", "warning-ic", "danger-ic", "teal-ic", "cyan-ic"} {
		gotDark := themeToken(DarkTheme, name)
		gotLight := themeToken(LightTheme, name)
		if gotDark == "" || gotLight == "" {
			t.Errorf("%s 缺失 IC 值: dark=%q light=%q", name, gotDark, gotLight)
		}
		if gotDark == gotLight {
			t.Errorf("%s 明暗 IC 值不应相同: %q", name, gotDark)
		}
	}
	// 自定义主题未配置 IC 时应回退常规色，不 panic。
	custom := Theme{Accent: "#123456", Success: "#654321"}
	if got := themeToken(custom, "accent-ic"); got != "#123456" {
		t.Errorf("无 IC 主题的 accent-ic 应回退常规色，got %q", got)
	}
}

// TestMotionTokens 验证动效令牌可通过 UseToken/themeToken 读取，
// 并覆盖 spring 预设与 Reduce Motion 静态替代。
func TestMotionTokens(t *testing.T) {
	cases := map[string]string{
		"duration-quick":         DurationQuick,
		"duration-base":          DurationBase,
		"spring-smooth-duration": SpringSmoothDuration,
		"ease-spring-smooth":     EaseSpringSmooth,
		"ease-reduce-motion":     EaseReduceMotion,
	}
	for name, want := range cases {
		if got := themeToken(DarkTheme, name); got != want {
			t.Errorf("themeToken(%q) = %q, want %q", name, got, want)
		}
		if got := themeToken(LightTheme, name); got != want {
			t.Errorf("light themeToken(%q) = %q, want %q", name, got, want)
		}
	}
	if EaseReduceMotion != "instant" {
		t.Errorf("Reduce Motion 应为 instant 静态替代，got %q", EaseReduceMotion)
	}
}

// TestGlassLitEdgeTokens 验证 Liquid Glass 受光边缘令牌齐全，且内容层
// surface-lit 使用不透明 tint（不依赖 backdrop-filter）。
func TestGlassLitEdgeTokens(t *testing.T) {
	for _, name := range []string{
		"glass-edge-top", "glass-edge-bottom", "glass-edge-side",
		"glass-sheen", "glass-dark-line", "surface-lit-tint",
	} {
		if got := themeToken(DarkTheme, name); got == "" {
			t.Errorf("%s 缺失", name)
		}
	}
	// 受光边缘：上下亮缘应明显强于两侧（alpha 更高）。
	parseAlpha := func(s string) int {
		if len(s) != 9 || s[0] != '#' {
			return -1
		}
		var v int
		if _, err := fmt.Sscanf(s[7:9], "%02x", &v); err != nil {
			return -1
		}
		return v
	}
	if parseAlpha(GlassEdgeTop) <= parseAlpha(GlassEdgeSide) {
		t.Error("受光边缘上缘 alpha 应高于两侧")
	}
}
