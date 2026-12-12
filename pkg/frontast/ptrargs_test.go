package frontast

import (
	"testing"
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
