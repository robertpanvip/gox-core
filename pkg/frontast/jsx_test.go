package frontast

// JSX round-trip 测试：原生元素 + 属性 + 文本子节点 + 嵌套元素 + 自闭合 +
// 插值 {expr}。验证 Parse/Print 对这些 JSX 形态逐字节无损。
// 旧管线的静态档降级对拍（Lower→opcode 模板）已随 lower.go 删除。

import (
	"testing"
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

// TestJSXRoundTripWithInterp 插值形态的 round-trip 无损（降级前）。
func TestJSXRoundTripWithInterp(t *testing.T) {
	cases := []string{
		"package main\nfunc main() { n := 5; _ = <div>{n}</div>; _ = n }\n",
		"package main\nfunc main() { _ = <div>预{1}后</div> }\n",
		"package main\nfunc main() { sig count int = 1; _ = <div>{count}</div> }\n",
	}
	for _, src := range cases {
		if got := Print(Parse(src)); got != src {
			t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, src)
		}
	}
}
