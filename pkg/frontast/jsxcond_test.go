package frontast

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// JSX 条件折叠档字节对拍（对齐 compiler.lexExprScene 末尾对插值表达式里 JSX
// token 的递归 transformJSXScene 降级）：`{if cond { <JSX> } else { <JSX> }}`
// 整体作为插值表达式保留骨架（if/else/条件文本），其中的 JSX 子节点递归降级为
// scene opcode。lowerJSXInExpr 按 token 的 Pos.Offset 切原文片段拼接，无 JSX 零开销。
var jsxCondCases = []struct{ name, src string }{
	{"cond-basic", "package main\nfunc main() { ok := true; _ = <div>{if ok { <span>yes</span> } else { <span>no</span> }}</div>; _ = ok }\n"},
	{"cond-noelse", "package main\nfunc main() { ok := true; _ = <div>{if ok { <span>yes</span> }}</div>; _ = ok }\n"},
	{"cond-elseif", "package main\nfunc main() { a := 1; _ = <div>{if a == 1 { <b>one</b> } else if a == 2 { <b>two</b> } else { <b>other</b> }}</div>; _ = a }\n"},
	{"cond-text", "package main\nfunc main() { ok := true; _ = <div>{if ok { hello } else { world }}</div>; _ = ok }\n"},
	{"cond-attr", "package main\nfunc main() { ok := true; _ = <div>{if ok { <span class=\"a\">yes</span> } else { <span class=\"b\">no</span> }}</div>; _ = ok }\n"},
	{"cond-style", "package main\nfunc main() { ok := true; _ = <div>{if ok { <span style={{ color: \"red\" }}>yes</span> }}</div>; _ = ok }\n"},
	{"cond-interp", "package main\nfunc main() { ok := true; n := 5; _ = <div>{if ok { <span>{n}</span> }}</div>; _, _ = ok, n }\n"},
	{"cond-nested", "package main\nfunc main() { a := true; b := false; _ = <div>{if a { <span>{if b { <b>x</b> } else { <i>y</i> }}</span> }}</div>; _, _ = a, b }\n"},
	{"cond-multi-elem", "package main\nfunc main() { ok := true; _ = <div>{if ok { <a>x</a><b>y</b> }}</div>; _ = ok }\n"},
	{"cond-in-attr", "package main\nfunc main() { ok := true; _ = <div title={if ok { \"a\" } else { \"b\" }}>x</div>; _ = ok }\n"},
	{"cond-top-level", "package main\nfunc main() { ok := true; _ = if ok { <div>a</div> } else { <div>b</div> }; _ = ok }\n"},
}

func TestJSXCondRoundTrip(t *testing.T) {
	for _, c := range jsxCondCases {
		t.Run(c.name, func(t *testing.T) {
			if got := Print(Parse(c.src)); got != c.src {
				t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
		})
	}
}

func TestJSXCondLowerParity(t *testing.T) {
	for _, c := range jsxCondCases {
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
