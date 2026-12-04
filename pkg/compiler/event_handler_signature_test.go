package compiler

import (
	"strings"
	"testing"
)

// BUG-3 编译期守护：内联事件 handler 的参数类型写错（如 func(ev scene.SyntheticEvent)）
// 时产出带坐标、带修法的 event-handler-signature 诊断，而不是静默编译通过。
// 具名函数无法静态判断签名，刻意不报，由运行时反射兜底覆盖。

func eventDiagSource(handler string) string {
	return "package main\n" +
		"import scene \"github.com/robertpanvip/gox-core/runtime/scene\"\n" +
		"func main() { _ = <button onKeyDown={" + handler + "}>a</button> }\n"
}

func TestEventHandlerSignatureDiagnostic(t *testing.T) {
	cases := []struct {
		name, handler, want string
	}{
		{"func字面量-SyntheticEvent", "func(ev scene.SyntheticEvent) { _ = ev.Key }", "scene.SyntheticEvent"},
		{"箭头-显式错类型", "(ev scene.SyntheticEvent) => { _ = ev.Key }", "scene.SyntheticEvent"},
		{"func字面量-int", "func(n int) { _ = n }", "int"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, err := CompileScene("evsig.gx", eventDiagSource(c.handler))
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, d := range res.Analysis.Diagnostics() {
				if d.Code == "event-handler-signature" && strings.Contains(d.Message, c.want) {
					found = true
					if d.Pos.Line < 1 || d.Pos.Col < 1 {
						t.Errorf("诊断应带 1 基坐标, got %+v", d.Pos)
					}
				}
			}
			if !found {
				t.Errorf("应产出 event-handler-signature 诊断含 %q, got %v", c.want, res.Analysis.Diagnostics())
			}
		})
	}
}

func TestEventHandlerSignatureNoFalsePositive(t *testing.T) {
	// 这些都是合法/无法静态判断的写法，不应报 event-handler-signature。
	cases := []struct {
		name, src string
	}{
		{"无参func", eventDiagSource("func() {}")},
		{"ctx func字面量", eventDiagSource("func(ctx scene.EventContext) { _ = ctx }")},
		{"ctx箭头", eventDiagSource("(ctx) => { _ = ctx }")},
		{"无参箭头", eventDiagSource("() => {}")},
		{"显式Handler", eventDiagSource("scene.Handler(func(ctx scene.EventContext) { _ = ctx })")},
		{"具名函数", "package main\nimport scene \"github.com/robertpanvip/gox-core/runtime/scene\"\nfunc handle(ev scene.SyntheticEvent) {}\nfunc main() { _ = <button onKeyDown={handle}>a</button> }\n"},
		{"普通属性非事件", "package main\nfunc main() { _ = <div title={func(n int) string { return \"x\" }}>a</div> }\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, err := CompileScene("evok.gx", c.src)
			if err != nil {
				t.Fatal(err)
			}
			for _, d := range res.Analysis.Diagnostics() {
				if d.Code == "event-handler-signature" {
					t.Errorf("合法/无法判断的写法不应报签名诊断: %s", d.Message)
				}
			}
		})
	}
}
