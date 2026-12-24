package widgets

import (
	Signal "github.com/robertpanvip/gox-core/runtime/signal"
	"testing"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
	"github.com/robertpanvip/gox-core/runtime/signal"
)

// TestCheckboxMarkCentered 锁定 Checkbox 勾号在方框内水平垂直居中。
// 回归：旧实现勾号用 position:absolute + top:-2 + left:1 定位，导致勾号明显
// 偏上偏左、贴着方框上沿，视觉丑陋。改为方框 flex 双向居中 + 勾号普通流。
func TestCheckboxMarkCentered(t *testing.T) {
	checked := signal.New(true)
	inst := Checkbox(CheckboxProps{Checked:Signal.Computed(func() bool { return checked() }),Label:Signal.New("条款"),Tone:Signal.New(""),})
	root := inst.Root()
	box := findByRole(root, "checkbox")
	if box == nil {
		t.Fatal("未生成 checkbox 节点")
	}
	if len(box.Children) == 0 {
		t.Fatal("checkbox 应有方框子节点")
	}

	// 方框容器：flex row + 双向居中。
	square := box.Children[0]
	for k, want := range map[string]string{
		"flex-direction":  "row",
		"align-items":     "center",
		"justify-content": "center",
	} {
		if got, _ := square.Props[k].(string); got != want {
			t.Errorf("方框 %s = %q, want %q", k, got, want)
		}
	}

	// 勾号 span：不得再用绝对定位 / top / left 偏移（这些会造成偏上偏左）。
	if len(square.Children) == 0 {
		t.Fatal("方框应有勾号子节点")
	}
	mark := square.Children[0]
	for _, k := range []string{"position", "top", "left"} {
		if v, ok := mark.Props[k]; ok {
			t.Errorf("勾号不应声明 %s=%v（绝对定位会破坏居中）", k, v)
		}
	}
	if got, _ := mark.Props["font-size"].(string); got != "14" {
		t.Errorf("勾号 font-size = %q, want 14", got)
	}
	if txt := (scene.TextBackend{}).Paint(root); !containsStr(txt, "✓") {
		t.Errorf("应渲染勾号 ✓, got %q", txt)
	}
}
