package frontast

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// TestTypeGuardRoundTrip 验证 is 守卫语法在 parser/printer 下无损（守卫节点吞掉条件
// 区间全部 token 与 trivia，包括括号/取反/复合条件形态）。
func TestTypeGuardRoundTrip(t *testing.T) {
	cases := []string{
		"package main\n\nfunc f(x int|string) {\n    if x is int {\n        println(x)\n    }\n}\n",
		"package main\n\nfunc f(x int|string) {\n    if (x is int) {\n        println(x)\n    }\n}\n",
		"package main\n\nfunc f(x int|string) {\n    if !(x is int) {\n        println(x)\n    }\n}\n",
		"package main\n\nfunc f(x int|string) {\n    if x is int && len(x) > 0 {\n        println(x)\n    }\n}\n",
		"package main\n\nfunc f(x int|string) {\n    if x != nil && x is int {\n        println(x)\n    }\n}\n",
		"package main\n\nfunc f(x int|string) {\n    if x is int {\n        println(x)\n    } else {\n        println(x)\n    }\n}\n",
	}
	for i, src := range cases {
		got := Print(Parse(src))
		if got != src {
			t.Errorf("case %d round-trip mismatch\n got=%q\nwant=%q", i, got, src)
		}
	}
}

// TestTypeGuardNodeStructure 确认 is 条件被建成 NTypeGuard 语义节点（而非散 token），
// 且 recv / type / negated / tail 语义字段被正确填充。
func TestTypeGuardNodeStructure(t *testing.T) {
	src := "package main\n\nfunc f(x int|string) {\n    if x is int && len(x) > 0 {\n        println(x)\n    }\n}\n"
	root := Parse(src)
	var g *Node
	walk(root, func(n *Node) bool {
		if n.Kind == NTypeGuard {
			g = n
			return false
		}
		return true
	})
	if g == nil {
		t.Fatal("未建立 NTypeGuard 节点")
	}
	if g.Name != "x" {
		t.Errorf("recv=%q want x", g.Name)
	}
	if strings.TrimSpace(g.GuardType) != "int" {
		t.Errorf("guardType=%q want int", g.GuardType)
	}
	if g.GuardNegated {
		t.Error("不应为 negated")
	}
	if g.GuardTail == "" {
		t.Error("tail 语义未填充")
	}

	// 取反形态语义。
	negSrc := "package main\n\nfunc f(x int|string) {\n    if !(x is int) {\n        println(x)\n    }\n}\n"
	negRoot := Parse(negSrc)
	found := false
	walk(negRoot, func(n *Node) bool {
		if n.Kind == NTypeGuard {
			found = true
			if !n.GuardNegated {
				t.Error("取反守卫未标记 GuardNegated")
			}
		}
		return true
	})
	if !found {
		t.Fatal("取反形态未建立 NTypeGuard")
	}
}

// TestTypeGuardLowerParity 对拍：Lower(Parse(src)) 与 compiler.Compile 产物逐字节一致。
// 覆盖简单/括号/取反/未使用/else-shadow/尾部/前置/三成员/嵌套/pub/question/selector。
func TestTypeGuardLowerParity(t *testing.T) {
	cases := []struct{ name, src string }{
		{"simple", "package main\n\nfunc f(x int|string) {\n    if x is int {\n        println(x)\n    }\n}\n"},
		{"paren", "package main\n\nfunc f(x int|string) {\n    if (x is int) {\n        println(x)\n    }\n}\n"},
		{"negated", "package main\n\nfunc f(x int|string) {\n    if !(x is int) {\n        println(x)\n    }\n}\n"},
		{"no-use", "package main\n\nfunc f(x int|string) {\n    if x is int {\n        println(1)\n    }\n}\n"},
		{"else-shadow", "package main\n\nfunc f(x int|string) {\n    if x is int {\n        println(x)\n    } else {\n        println(x)\n    }\n}\n"},
		{"tail", "package main\n\nfunc f(x int|string) {\n    if x is int && len(x) > 0 {\n        println(x)\n    }\n}\n"},
		{"lead", "package main\n\nfunc f(x int|string) {\n    if x != nil && x is int {\n        println(x)\n    }\n}\n"},
		{"three-members", "package main\n\nfunc f(x int|string|bool) {\n    if x is int {\n        println(x)\n    } else {\n        println(x)\n    }\n}\n"},
		{"else-no-use", "package main\n\nfunc f(x int|string) {\n    if x is int {\n        println(x)\n    } else {\n        println(1)\n    }\n}\n"},
		{"nested", "package main\n\nfunc f(x int|string) {\n    if x is int {\n        if x is int {\n            println(x)\n        }\n    }\n}\n"},
		{"pub", "package main\n\nfunc F(x int|string) {\n    if x is int {\n        println(x)\n    }\n}\npub func G(x int|string) {\n    if x is int {\n        println(x)\n    }\n}\n"},
		{"question-mix", "package main\n\nfunc g() (int, error) { return 1, nil }\nfunc f(x int|string) (int, error) {\n    if x is int {\n        n := g()?\n        return n, nil\n    }\n    return 0, nil\n}\n"},
		{"selector-read", "package main\n\ntype B struct { val int|string }\nfunc f(b B) {\n    if b.val is int {\n        println(b.val)\n    }\n}\n"},
		{"selector-write", "package main\n\ntype B struct { val int|string }\nfunc f(b B) {\n    if b.val is int {\n        b.val = 1\n    }\n}\n"},
		{"if-elseif", "package main\n\nfunc f(x int|string|bool) {\n    if x is int {\n        println(x)\n    } else if x is string {\n        println(x)\n    }\n}\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, err := compiler.Compile(c.name+".gx", c.src)
			if err != nil {
				t.Fatalf("compiler.Compile: %v", err)
			}
			got := Print(Lower(Parse(c.src)))
			if got != res.GoSource {
				t.Errorf("parity mismatch\n got=%q\nwant=%q", got, res.GoSource)
			}
		})
	}
}
