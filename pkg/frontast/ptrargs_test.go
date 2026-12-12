package frontast

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// 字节对拍用例：指针形参的具名字面量实参补 '&'（对应 compiler.adaptPtrCompositeArgs）。
// 函数形参声明为 `*T`，调用点对应实参是具名字面量 `T{...}` 时补成 `&T{...}`。
var ptrArgCases = []struct {
	name string
	src  string
}{
	{"ptr-basic", "package main\n\ntype Props struct { X int }\nfunc Card(p *Props) int { return p.X }\nfunc main() { _ = Card(Props{X: 1}) }\n"},
	{"ptr-value-param", "package main\n\ntype Props struct { X int }\nfunc Card(p Props) int { return p.X }\nfunc main() { _ = Card(Props{X: 1}) }\n"},
	{"ptr-nonzero", "package main\n\ntype Props struct { X int }\nfunc Card(p *Props, n int) int { return p.X + n }\nfunc main() { _ = Card(Props{X: 1}, 2) }\n"},
	{"ptr-nonfirst", "package main\n\ntype Props struct { X int }\nfunc Card(n int, p *Props) int { return p.X + n }\nfunc main() { _ = Card(1, Props{X: 2}) }\n"},
	{"ptr-multi-call", "package main\n\ntype Props struct { X int }\nfunc Card(p *Props) int { return p.X }\nfunc main() { _ = Card(Props{X: 1}); _ = Card(Props{X: 2}) }\n"},
	{"ptr-pub", "package main\n\npub type Props struct { X int }\npub func Card(p *Props) int { return p.X }\nfunc main() { _ = Card(Props{X: 1}) }\n"},
}

func TestPtrArgsRoundTrip(t *testing.T) {
	for _, c := range ptrArgCases {
		t.Run(c.name, func(t *testing.T) {
			if got := Print(Parse(c.src)); got != c.src {
				t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
		})
	}
}

func TestPtrArgsLowerParity(t *testing.T) {
	for _, c := range ptrArgCases {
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

// TestPtrArgsAddsAmp 断言指针形参实参确实补 '&'，值形参不补。
func TestPtrArgsAddsAmp(t *testing.T) {
	ptr := "package main\n\ntype Props struct { X int }\nfunc Card(p *Props) int { return p.X }\nfunc main() { _ = Card(Props{X: 1}) }\n"
	if out := Print(Lower(Parse(ptr))); !strings.Contains(out, "Card(&p_Props{p_X: 1})") {
		t.Errorf("指针形参实参未补 &: %q", out)
	}
	val := "package main\n\ntype Props struct { X int }\nfunc Card(p Props) int { return p.X }\nfunc main() { _ = Card(Props{X: 1}) }\n"
	if out := Print(Lower(Parse(val))); strings.Contains(out, "&p_Props") {
		t.Errorf("值形参实参不应补 &: %q", out)
	}
}
