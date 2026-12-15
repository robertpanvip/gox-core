package widgets

import (
	"testing"

	"github.com/robertpanvip/gox-core/runtime/signal"
)

// 验证光标 span 以绝对定位渲染（脱离文本流→无假空格），并携带 left 定位。
func TestCaretAbsolutePositioned(t *testing.T) {
	Blur()
	defer Blur()
	SetInputMetrics(7.15, 13.0)
	v := signal.New("abcdef")
	inp := Input(InputProps{
		Id: signal.New("abs-caret"), Value: v, Placeholder: signal.New(""),
		Width: signal.New("200"), Icon: signal.New(""), Tone: signal.New(""),
		OnInput: BindInput(func(s string) { v(s) }),
	})
	box := findKind(inp.Root(), "input")
	Focus(box)
	SetCaretColumn(v(), 3) // 光标放在 c|d 之间
	inp.Update()

	for _, c := range box.Children {
		if c.Props["gx-role"] == "caret-mid" {
			if c.Props["position"] != "absolute" {
				t.Errorf("caret-mid 应绝对定位, got %v", c.Props["position"])
			}
			if left, ok := c.Props["left"].(string); !ok || left == "" {
				t.Errorf("caret-mid 应有 left 定位, got %v", c.Props["left"])
			}
			if c.Props["pointer-events"] != "none" {
				t.Errorf("caret 不应拦截指针, got %v", c.Props["pointer-events"])
			}
			return
		}
	}
	t.Fatal("未找到 caret-mid 节点")
}

// 验证 input 根节点声明 position=relative + scroll-left（绝对定位基准 + 超长滚动）。
func TestInputRootRelativeAndScroll(t *testing.T) {
	Blur()
	defer Blur()
	v := signal.New("x")
	inp := Input(InputProps{
		Id: signal.New("rel-root"), Value: v, Placeholder: signal.New(""),
		OnInput: BindInput(func(s string) {}), Width: signal.New("200"), Icon: signal.New(""), Tone: signal.New(""),
	})
	box := findKind(inp.Root(), "input")
	if box.Props["position"] != "relative" {
		t.Errorf("input 根应 position=relative, got %v", box.Props["position"])
	}
	if _, ok := box.Props["scroll-left"]; !ok {
		t.Error("input 根应有 scroll-left 属性")
	}
}
