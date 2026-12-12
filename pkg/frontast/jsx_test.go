package frontast

// JSX 静态子集降级测试：原生元素 + 静态字符串/bool 属性 + 文本子节点 +
// 嵌套元素 + 自闭合 → scene.Render(scene.Template{...}) opcode 模板。
// 与 compiler.transformJSXScene 字节对拍。
//
// 覆盖边界：插值 {expr}（需 getter + sig 表）、事件 on*、style 对象、组件
// <Card>、<For>/条件、ref、可选属性 ?= 等依赖 ctx 的形态保留原文，不计入对拍。

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

func TestJSXRoundTrip(t *testing.T) {
	cases := []string{
		"package main\nfunc main() { _ = <div>hello</div> }\n",
		"package main\nfunc main() { _ = <div class=\"a\"><span>hi</span></div> }\n",
		"package main\nfunc main() { n := \"x\"; _ = <div>{n}</div>; _ = n }\n",
		"package main\nfunc main() { _ = <div><br/><span>x</span></div> }\n",
	}
	for _, src := range cases {
		if got := Print(Parse(src)); got != src {
			t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, src)
		}
	}
}

// TestJSXStaticStructure 验证 JSX token 建成 NPunct 叶子（Tok.Kind==JSX），
// 且 Parse→Lower 后原文被 opcode 模板替换、scene import 被注入。
func TestJSXStaticStructure(t *testing.T) {
	src := "package main\nfunc main() { _ = <div>hello</div> }\n"
	root := Parse(src)
	jsxCount := 0
	walk(root, func(n *Node) bool {
		if n.Kind == NPunct && n.Tok.Kind == compiler.JSX {
			jsxCount++
		}
		return true
	})
	if jsxCount != 1 {
		t.Fatalf("期望 1 个 JSX 叶子，实际 %d", jsxCount)
	}
	lower := Print(Lower(Parse(src)))
	if !containsStr(lower, "scene.Render(scene.Template{Ops:[]scene.Op{") {
		t.Errorf("未生成 scene opcode 模板：%q", lower)
	}
	if !containsStr(lower, `import "github.com/robertpanvip/gox-core/runtime/scene"`) {
		t.Errorf("未注入 scene import：%q", lower)
	}
	if containsStr(lower, "<div>") {
		t.Errorf("JSX 原文残留：%q", lower)
	}
}

func containsStr(s, sub string) bool {
	if len(sub) == 0 {
		return true
	}
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// TestJSXStaticLowerParity 静态 JSX 与 compiler.Compile 字节对拍。
func TestJSXStaticLowerParity(t *testing.T) {
	cases := []struct{ name, src string }{
		{"text", "package main\nfunc main() { _ = <div>hello</div> }\n"},
		{"attr-string", "package main\nfunc main() { _ = <div class=\"a\"><span>hi</span></div> }\n"},
		{"attr-multi", "package main\nfunc main() { _ = <div fontSize=\"12\" disabled>hi</div> }\n"},
		{"self-close", "package main\nfunc main() { _ = <div><br/><span>x</span></div> }\n"},
		{"two-attrs", "package main\nfunc main() { _ = <div class=\"a\" id=\"b\">hello world</div> }\n"},
		{"existing-import", "package main\nimport scene \"github.com/robertpanvip/gox-core/runtime/scene\"\nfunc main() { _ = <div>x</div>; _ = scene.Props{} }\n"},
		{"escaped-attr", "package main\nfunc main() { s := \"a<b\"; _ = <div title=\"say \\\"hi\\\"\">t</div>; _ = s }\n"},
		{"kebab-attr", "package main\nfunc main() { _ = <div data-role=\"x\" background-color=\"y\">t</div> }\n"},
		{"empty-elem", "package main\nfunc main() { _ = <div></div> }\n"},
		{"unicode", "package main\nfunc main() { _ = <div title=\"中文\">你好</div> }\n"},
		{"single-quote", "package main\nfunc main() { _ = <div title='single'>t</div> }\n"},
		{"multiline-text", "package main\nfunc main() { _ = <div>line1\nline2</div> }\n"},
		{"deep-nest", "package main\nfunc main() { _ = <div><a><b><i>x</i></b></a></div> }\n"},
		{"two-elems", "package main\nfunc main() { a := <div>x</div>; b := <span>y</span>; _, _ = a, b }\n"},
		{"return", "package main\nfunc f() any { return <div>ret</div> }\nfunc main() { _ = f() }\n"},
		{"spaced-text", "package main\nfunc main() { _ = <div>  spaced  </div> }\n"},
	}
	for _, c := range cases {
		res, err := compiler.Compile(c.name+".gx", c.src)
		if err != nil {
			t.Errorf("[%s] compiler 报错：%v", c.name, err)
			continue
		}
		got := Print(Lower(Parse(c.src)))
		if got != res.GoSource {
			t.Errorf("[%s] 字节不对拍\n got =%q\nwant=%q", c.name, got, res.GoSource)
		}
	}
}
