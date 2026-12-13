package frontast

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/gxsyntax"
)

// JSX style/ref 档字节对拍（对齐 gxsyntax.styleObjToTokens + walkScene 的 ref 分支）：
//   - style={{...}} 对象字面量 → OpDynAttr{Key:"style",Slot:N} + scene.Style{...} getter
//     （普通 key camel→Pascal 字段、数字转字符串、伪状态 &scene.Style{} 取址）；
//   - 未知属性（字段表无此项）→ 匿名 struct 兜底（transformObjectLitExpr 复刻）；
//   - ref={fn} → OpRef{Slot:N} + getter。
var jsxStyleRefCases = []struct{ name, src string }{
	{"style-simple", "package main\nfunc main() { _ = <div style={{ color: \"red\", fontSize: 12 }}>x</div> }\n"},
	{"style-expr", "package main\nfunc main() { c := \"red\"; _ = <div style={{ color: c }}>x</div>; _ = c }\n"},
	{"style-pseudo", "package main\nfunc main() { _ = <div style={{ color: \"red\", hover: { bg: \"#eee\" } }}>x</div> }\n"},
	{"style-multi-pseudo", "package main\nfunc main() { _ = <div style={{ hover: { bg: \"#eee\", color: \"red\" }, active: { opacity: 0.5 } }}>x</div> }\n"},
	{"style-float-neg", "package main\nfunc main() { _ = <div style={{ opacity: 0.5, top: -10 }}>x</div> }\n"},
	{"style-unknown-anon", "package main\nfunc main() { _ = <div style={{ backgroundColor: \"#fff\", borderRadius: 4, width: 100 }}>x</div> }\n"},
	{"style-and-attr", "package main\nfunc main() { _ = <div class=\"a\" style={{ color: \"red\" }}>x</div> }\n"},
	{"style-nested", "package main\nfunc main() { _ = <div><span style={{ color: \"red\" }}>x</span></div> }\n"},
	{"style-two-elems", "package main\nfunc main() { a := <div style={{ color: \"red\" }}>x</div>; b := <span style={{ width: 10 }}>y</span>; _, _ = a, b }\n"},
	{"ref-ident", "package main\nfunc main() { f := func(e any){}; _ = <div ref={f}>x</div>; _ = f }\n"},
	{"ref-funclit", "package main\nfunc main() { _ = <div ref={func(e any){}}>x</div> }\n"},
	{"ref-and-attr", "package main\nfunc main() { f := func(e any){}; _ = <div class=\"a\" ref={f}>x</div>; _ = f }\n"},
	{"style-and-event", "package main\nfunc main() { _ = <div style={{ color: \"red\" }} onClick={()=>1}>x</div> }\n"},
	{"style-and-interp", "package main\nfunc main() { n := \"x\"; _ = <div style={{ color: \"red\" }}>{n}</div>; _ = n }\n"},
}

func TestJSXStyleRefRoundTrip(t *testing.T) {
	for _, c := range jsxStyleRefCases {
		t.Run(c.name, func(t *testing.T) {
			if got := Print(Parse(c.src)); got != c.src {
				t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
		})
	}
}

// TestJSXStyleTrailingComma 回归：style={{ a: 1, }} 的尾逗号空段曾导致
// parseJsxStyleObj 整体返回 nil（对齐 gxsyntax.styleObjToTokens 的空段跳过），
// StyleObj 旁挂失败后 emitter 退回原文吐出 `return { a: 1, }`（非法 Go）。
// 真实触发于 gox-sample app.gx 的 sampleRow/projectRow 等 style 对象。
func TestJSXStyleTrailingComma(t *testing.T) {
	cases := []string{
		"package main\nfunc main() { _ = <div style={{ color: \"red\", }}>x</div> }\n",
		"package main\nfunc main() { c := \"red\"; _ = <div style={{ color: c, padding: 0, }}>x</div>; _ = c }\n",
		"package main\nfunc main() { _ = <div style={{\n color: \"red\",\n padding: 0,\n}}>x</div> }\n",
	}
	for i, src := range cases {
		// 建树期：style 必须被结构化为 StyleObj（旁挂成功）。
		root := Parse(src)
		var obj *JsxStyleObj
		walk(root, func(n *Node) bool {
			if obj != nil || n.Kind != NJsx || n.JsxInfo == nil {
				return true
			}
			for _, a := range n.JsxInfo.ElemAttrs() {
				if a.Name == "style" && a.StyleObj != nil {
					obj = a.StyleObj
				}
			}
			return true
		})
		if obj == nil {
			t.Errorf("case %d 尾逗号 style 未结构化（StyleObj 旁挂失败）", i)
			continue
		}
		// 产物必须含降级后的 scene.Style，且语法合法（不残留裸 `return {`）。
		got := GenerateGoFromTree(root)
		// 降级成功：含 Style 复合字面量；且不再有裸 `return {`（原文残留）。
		if !strings.Contains(got, "Style") || strings.Contains(got, "return {") {
			t.Errorf("case %d 尾逗号 style 降级异常:\n%s", i, got)
		}
		if _, err := gxsyntax.Compile("check.go", got); err != nil {
			t.Errorf("case %d 产物非法: %v\n%s", i, err, got)
		}
	}
}
