package scene

import "testing"

// TestElemPropsContracts 守护基础元素契约：组件库高频原生 tag 都有声明，
// 且 style/事件类型能被建树期正确反射读取（改声明即改产物）。
func TestElemPropsContracts(t *testing.T) {
	// 组件库统计出的基础元素都应有契约。
	for _, tag := range []string{
		"div", "span", "button", "input", "video", "audio",
		"svg", "path", "circle", "rect", "line",
	} {
		if !IsElemTag(tag) {
			t.Errorf("%s 应有属性契约", tag)
		}
		if got := ElemContractName(tag); got == "" {
			t.Errorf("%s 契约类型名为空", tag)
		}
		if got := ElemStyleType(tag); got != "scene.Style" {
			t.Errorf("%s style 类型：got=%q want=scene.Style", tag, got)
		}
	}
	if IsElemTag("MyComponent") {
		t.Error("自定义组件不应有原生元素契约")
	}
}

func TestElemAttrTypes(t *testing.T) {
	cases := []struct{ elem, attr, want string }{
		{"div", "style", "scene.Style"},
		{"div", "onClick", "func(scene.EventContext)"},
		{"div", "onMouseEnter", "func(scene.EventContext)"},
		{"div", "fill", ""}, // fill 是 SVG 属性，div 契约未声明
		{"path", "d", "string"},
		{"path", "fill", "string"},
		{"svg", "viewBox", "string"},
		{"circle", "r", "string"},
		{"button", "onClick", "func(scene.EventContext)"},
	}
	for _, c := range cases {
		if got := ElemAttrType(c.elem, c.attr); got != c.want {
			t.Errorf("ElemAttrType(%q,%q)：got=%q want=%q", c.elem, c.attr, got, c.want)
		}
	}
}
