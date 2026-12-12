package frontast

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// TestLowerSigParity 对拍 sig 降级（代码生成型 tree-to-tree 变换）产物：
// Print(Lower(Parse(src))) 必须与 compiler.Compile(src).GoSource 逐字节一致。
func TestLowerSigParity(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"decl", "package main\n\nsig count = 0\n"},
		{"read", "package main\n\nsig n = 1\n\nfunc Show() {\n    println(n)\n}\n"},
		{"assign", "package main\n\nsig count = 0\n\nfunc Inc() {\n    count = count + 1\n}\n"},
		{"assignliteral", "package main\n\nsig count = 0\n\nfunc Set() {\n    count = 5\n}\n"},
		{"compound", "package main\n\nsig count = 0\n\nfunc Inc() {\n    count += 2\n}\n"},
		{"multi", "package main\n\nsig a = 1\nsig b = 2\n\nfunc Show() {\n    println(a, b)\n}\n"},
		{"exprinit", "package main\n\nsig x = 1 + 2\n"},
		{"nofunc", "package main\n\nsig count = 0\n\nfunc Inc() {\n    count = count + 1\n}\n\nfunc Get() int {\n    return count\n}\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			wantRes, err := compiler.Compile(c.name+".gx", c.src)
			if err != nil {
				t.Fatalf("compiler.Compile 失败: %v", err)
			}
			got := Print(Lower(Parse(c.src)))
			if got != wantRes.GoSource {
				t.Errorf("sig 对拍不一致\n--- frontast got ---\n%q\n--- compiler want ---\n%q", got, wantRes.GoSource)
			}
		})
	}
}
