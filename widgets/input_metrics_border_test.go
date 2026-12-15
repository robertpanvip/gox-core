package widgets

import (
	"testing"

	"github.com/robertpanvip/gox-core/runtime/signal"
)

// TestInputNarrowWidthReflectsInjection 验证 InputNarrowWidth 暴露的是装配层注入的实测值。
// 回归：窗口容量计算原先硬编码 7.15px，而 Segoe UI 13px 实测窄字宽约 6.17px，
// 高估约 16% → rune 窗口偏窄、长 URL 右侧留白一大截。装配层必须能读到同源实测值。
func TestInputNarrowWidthReflectsInjection(t *testing.T) {
	orig := InputNarrowWidth()
	defer SetInputMetrics(orig, inputWideW())

	SetInputMetrics(6.17, 13.0)
	if got := InputNarrowWidth(); got != 6.17 {
		t.Errorf("注入后 InputNarrowWidth 应为 6.17, got %v", got)
	}
	// 非法值不应污染注入结果。
	SetInputMetrics(0, 0)
	if got := InputNarrowWidth(); got != 6.17 {
		t.Errorf("SetInputMetrics(0,0) 应忽略非法值, got %v", got)
	}
}

// TestInputBorderWholePixel 验证 Input 边框用整像素（1px），避免 1x DPI 下
// 0.5px hairline 顶边落在亚像素被抗锯齿成半透明，四边视觉不一致。
func TestInputBorderWholePixel(t *testing.T) {
	Blur()
	defer Blur()
	v := signal.New("x")
	inp := Input(InputProps{
		Id: signal.New("border-px"), Value: v, Placeholder: signal.New(""),
		OnInput: BindInput(func(s string) {}), Width: signal.New("200"),
		Icon: signal.New(""), Tone: signal.New(""),
	})
	box := findKind(inp.Root(), "input")
	if got, ok := box.Props["border-width"].(string); !ok || got != "1" {
		t.Errorf("Input 边框宽度应为整像素 1, got %v", box.Props["border-width"])
	}
}
