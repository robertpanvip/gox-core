package frontast

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// 字节对拍用例：sig 字段降级为 Signal.Signal[T] 与 compiler.Compile 一致。
// 已知边界：方法 receiver 语法 `func (p *P) Get()` 的解析与私有方法降级、
// sig 字段默认值（field defaults）、多级链 deep write、复合赋值 setter、sigWithType 跨 struct 归属。
var signalFieldsParityCases = []struct {
	name string
	src  string
}{
	{"decl", "package main\ntype P struct { sig count int }\nfunc f(p *P) {}\n"},
	{"read", "package main\ntype P struct { sig count int }\nfunc f(p *P) int { return p.count }\n"},
	{"write", "package main\ntype P struct { sig count int }\nfunc f(p *P) { p.count = 1 }\n"},
	{"read-write", "package main\ntype P struct { sig count int }\nfunc f(p *P) { p.count = p.count + 1 }\n"},
	{"two-fields", "package main\ntype P struct { sig count int; sig name string }\nfunc f(p *P) int { return p.count }\n"},
	{"mixed", "package main\ntype P struct { sig count int; label string }\nfunc f(p *P) int { return p.count }\n"},
	{"string-field", "package main\ntype P struct { sig name string }\nfunc f(p *P) string { return p.name }\n"},
	{"write-string", "package main\ntype P struct { sig name string }\nfunc f(p *P) { p.name = \"x\" }\n"},
	{"two-structs", "package main\ntype A struct { sig x int }\ntype B struct { sig y int }\nfunc f(a *A, b *B) int { return a.x + b.y }\n"},
	{"pub-struct", "package main\npub type P struct { sig count int }\npub func F(p *P) int { return p.count }\n"},
	{"non-sig-field", "package main\ntype P struct { sig count int; label string }\nfunc f(p *P) string { return p.label }\n"},
	{"read-twice", "package main\ntype P struct { sig count int }\nfunc f(p *P) int { return p.count + p.count }\n"},
	{"nested-struct", "package main\ntype Inner struct { sig n int }\ntype Outer struct { inner Inner }\nfunc f(o *Outer) int { return o.inner.n }\n"},
}

func TestSignalFieldsRoundTrip(t *testing.T) {
	for _, c := range signalFieldsParityCases {
		t.Run(c.name, func(t *testing.T) {
			if got := Print(Parse(c.src)); got != c.src {
				t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
		})
	}
}

// TestSignalFieldsNodeStructure 确认 parser 把 sig 字段建成 NField{IsSig}（字段名正确）。
func TestSignalFieldsNodeStructure(t *testing.T) {
	src := "package main\ntype P struct { sig count int; name string }\n"
	root := Parse(src)
	sigFound, plainFound := false, false
	walk(root, func(n *Node) bool {
		if n.Kind != NField {
			return true
		}
		if n.IsSig && n.Name == "count" {
			sigFound = true
		}
		if !n.IsSig && n.Name == "name" {
			plainFound = true
		}
		return true
	})
	if !sigFound {
		t.Error("未把 sig count 建成 NField{IsSig,Name=count}")
	}
	if !plainFound {
		t.Error("普通字段 name 未正确解析")
	}
}

func TestSignalFieldsLowerParity(t *testing.T) {
	for _, c := range signalFieldsParityCases {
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

// TestSignalFieldsDowngrades 断言 sig 字段确实降级（声明改类型、读调用化、import 注入）。
func TestSignalFieldsDowngrades(t *testing.T) {
	src := "package main\ntype P struct { sig count int }\nfunc f(p *P) int { return p.count }\n"
	out := Print(Lower(Parse(src)))
	for _, want := range []string{"import Signal \"github.com/robertpanvip/gox-core/runtime/signal\"", "count Signal.Signal[int]", "return p.count()"} {
		if !strings.Contains(out, want) {
			t.Errorf("期望含 %q，实际: %q", want, out)
		}
	}
	if strings.Contains(out, "sig count") {
		t.Errorf("sig 关键字残留: %q", out)
	}
}
