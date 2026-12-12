package frontast

import (
	"strings"
	"testing"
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
