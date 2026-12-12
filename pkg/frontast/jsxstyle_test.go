package frontast

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// JSX style/ref 档字节对拍（对齐 compiler.styleObjToTokens + walkScene 的 ref 分支）：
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

func TestJSXStyleRefLowerParity(t *testing.T) {
	for _, c := range jsxStyleRefCases {
		t.Run(c.name, func(t *testing.T) {
			res, err := compiler.Compile(c.name+".gx", c.src)
			if err != nil {
				t.Fatalf("compiler.Compile 失败: %v", err)
			}
			got := Print(Lower(Parse(c.src)))
			if got != res.GoSource {
				t.Errorf("字节对拍不一致\n got=%q\nwant=%q", got, res.GoSource)
			}
		})
	}
}
