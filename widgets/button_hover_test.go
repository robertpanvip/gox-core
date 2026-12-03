package widgets

import (
	"encoding/json"
	"testing"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
	"github.com/robertpanvip/gox-core/runtime/signal"
)

// assertPseudoSubtable 校验节点上给定的伪状态属性是合法 JSON 子表，返回解析后的 KV。
func assertPseudoSubtable(t *testing.T, n *scene.Node, key string) map[string]any {
	t.Helper()
	raw, ok := n.Props[key]
	if !ok {
		t.Fatalf("button 根节点缺少伪状态属性 %q", key)
	}
	s, ok := raw.(string)
	if !ok || s == "" {
		t.Fatalf("伪状态属性 %q 不是非空字符串: %v", key, raw)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("伪状态属性 %q 不是合法 JSON: %v (%q)", key, err, s)
	}
	return m
}

func TestButtonHoverActivePseudoStyles(t *testing.T) {
	btn := Button(ButtonProps{
		Label: signal.New("GO"), Variant: signal.New("primary"),
		OnClick: scene.Handler(func(scene.EventContext) {}),
		Width: signal.New(""), Height: signal.New(""), Icon: signal.New(""),
	})
	n := findKind(btn.Root(), "button")
	if n == nil {
		t.Fatal("未生成 button 节点")
	}

	// 基础底色（primary → 强调色）
	base, _ := n.Props["bg"].(string)
	hoverBg := stateColor(base, false)
	activeBg := stateColor(base, true)

	hover := assertPseudoSubtable(t, n, "&:hover")
	active := assertPseudoSubtable(t, n, "&:active")
	if hover["bg"] != hoverBg {
		t.Errorf("hover bg = %v, want %v", hover["bg"], hoverBg)
	}
	if hover["border"] != hoverBg {
		t.Errorf("hover border = %v, want %v", hover["border"], hoverBg)
	}
	if active["bg"] != activeBg {
		t.Errorf("active bg = %v, want %v", active["bg"], activeBg)
	}
	// hover 与 active 必须不同，否则按下无反馈
	if hover["bg"] == active["bg"] {
		t.Errorf("hover 与 active 颜色相同，按下将无视觉反馈: %v", hover["bg"])
	}
	// hover 必须不同于基础色，否则移入无反馈
	if hover["bg"] == base {
		t.Errorf("hover 与基础底色相同，移入将无视觉反馈: %v", base)
	}
}

func TestButtonPseudoStylesAllVariants(t *testing.T) {
	for _, variant := range []string{"primary", "danger", "ghost", "secondary", ""} {
		btn := Button(ButtonProps{
			Label: signal.New("X"), Variant: signal.New(variant),
			OnClick: scene.Handler(func(scene.EventContext) {}),
			Width: signal.New(""), Height: signal.New(""), Icon: signal.New(""),
		})
		n := findKind(btn.Root(), "button")
		if n == nil {
			t.Fatalf("variant=%q 未生成 button 节点", variant)
		}
		base, _ := n.Props["bg"].(string)
		if base == "" {
			t.Errorf("variant=%q 基础底色为空", variant)
		}
		hover := assertPseudoSubtable(t, n, "&:hover")
		if hover["bg"] == "" || hover["bg"] == base {
			t.Errorf("variant=%q hover 未产生可见变化: base=%v hover=%v", variant, base, hover["bg"])
		}
	}
}

func TestButtonPseudoStylesFollowTheme(t *testing.T) {
	btn := Button(ButtonProps{
		Label: signal.New("X"), Variant: signal.New("primary"),
		OnClick: scene.Handler(func(scene.EventContext) {}),
		Width: signal.New(""), Height: signal.New(""), Icon: signal.New(""),
	})
	n := findKind(btn.Root(), "button")

	SetTheme(DarkTheme)
	btn.Update()
	hoverDark := assertPseudoSubtable(t, n, "&:hover")["bg"]
	SetTheme(LightTheme)
	defer SetTheme(DarkTheme) // 恢复，避免污染其它测试
	btn.Update()
	hoverLight := assertPseudoSubtable(t, n, "&:hover")["bg"]

	if hoverDark == hoverLight {
		t.Errorf("切换主题后 hover 颜色未变化: %v", hoverDark)
	}
}
