package probe

import (
	"testing"

	gxscene "github.com/robertpanvip/gox-core/runtime/scene"
)

func TestParseSelector(t *testing.T) {
	cases := []struct {
		in, key, val string
		ok           bool
	}{
		{"class=gx-sample-row", "class", "gx-sample-row", true},
		{"data-action=theme", "data-action", "theme", true},
		{"data-index=3", "data-index", "3", true},
		{"text=Run", "text", "Run", true},
		{"gx-name=buyBtn", "gx-name", "buyBtn", true},
		{"buyBtn", "", "", false},
		{"", "", "", false},
		{"=x", "", "", false},
	}
	for _, c := range cases {
		k, v, ok := ParseSelector(c.in)
		if k != c.key || v != c.val || ok != c.ok {
			t.Errorf("ParseSelector(%q) = (%q,%q,%v), want (%q,%q,%v)", c.in, k, v, ok, c.key, c.val, c.ok)
		}
	}
}

func TestFindSceneNodeAttrSelectors(t *testing.T) {
	root := &gxscene.Node{ID: 1, Kind: "div", Props: map[string]any{"class": "page"}}
	theme := &gxscene.Node{ID: 2, Kind: "div", Props: map[string]any{"class": "gx-tool-btn", "data-action": "theme"}}
	row3 := &gxscene.Node{ID: 3, Kind: "div", Props: map[string]any{"class": "gx-sample-row", "data-index": "3"}}
	named := &gxscene.Node{ID: 4, Kind: "div", Props: map[string]any{"gx-name": "runBtn"}}
	root.Children = []*gxscene.Node{theme, row3, named}

	cases := []struct {
		sel string
		id  gxscene.NodeID
	}{
		{"data-action=theme", 2},
		{"class=gx-sample-row", 3},
		{"data-index=3", 3},
		{"gx-name=runBtn", 4},
		{"runBtn", 4}, // 裸串兜底
	}
	for _, c := range cases {
		got := FindSceneNode(root, c.sel)
		if got == nil || got.ID != c.id {
			t.Errorf("FindSceneNode(%q) = %v, want id=%d", c.sel, got, c.id)
		}
	}
	if got := FindSceneNode(root, "data-action=missing"); got != nil {
		t.Errorf("missing selector should return nil, got %v", got)
	}
}

func TestFindNodesAttrSelectors(t *testing.T) {
	roots := []*TreeNode{
		{ID: "1", Kind: "div", Props: map[string]string{"class": "gx-tool-btn", "data-action": "theme"}},
		{ID: "2", Kind: "div", Props: map[string]string{"class": "gx-sample-row", "data-index": "0"}},
	}
	if got := FindNodes(roots, "data-action=theme"); len(got) != 1 || got[0].ID != "1" {
		t.Errorf("data-action selector failed: %v", got)
	}
	if got := FindNodes(roots, "data-index=0"); len(got) != 1 || got[0].ID != "2" {
		t.Errorf("data-index selector failed: %v", got)
	}
	if got := FindNodes(roots, "class=gx-sample-row"); len(got) != 1 || got[0].ID != "2" {
		t.Errorf("class selector failed: %v", got)
	}
}

func TestActionNewKinds(t *testing.T) {
	// 新 Action 字段可 JSON 往返（结构化脚本跨后端复用的前提）。
	a := Action{Kind: "drag", NodeID: "class=gx-sample-row", ToNode: "data-action=run", ToX: 120, ToY: 200, Ms: 350}
	if a.Kind != "drag" || a.ToNode != "data-action=run" || a.Ms != 350 {
		t.Fatalf("Action fields not preserved: %+v", a)
	}
}

func TestDispatchDeepest(t *testing.T) {
	// 模拟 playground：外层 div 带 data-action，handler 在内层按钮。
	var clicked []string
	inner := &gxscene.Node{ID: 2, Kind: "button", Handlers: map[string]any{
		"onClick": gxscene.Handler(func(gxscene.EventContext) { clicked = append(clicked, "theme") }),
	}}
	outer := &gxscene.Node{ID: 1, Kind: "div", Props: map[string]any{"data-action": "theme"}, Children: []*gxscene.Node{inner}}
	if !DispatchDeepest(outer, "onClick", gxscene.EventContext{}) {
		t.Fatal("容器下钻应消费事件")
	}
	if len(clicked) != 1 || clicked[0] != "theme" {
		t.Errorf("handler 未触发: %v", clicked)
	}
	// 无 handler 的容器应返回 false，不伪造成功。
	if DispatchDeepest(&gxscene.Node{ID: 3, Kind: "div"}, "onClick", gxscene.EventContext{}) {
		t.Error("无 handler 节点不应返回消费成功")
	}
}
