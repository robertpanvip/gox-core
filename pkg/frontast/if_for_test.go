package frontast

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// TestIfForRoundTrip 验证 if/for 升级为语义节点后仍无损：所有 token（含 trivia）
// 按源码顺序挂在 NIf/NFor/NForHeader/NBlock 上，printer 逐叶输出应与源码逐字节相等。
func TestIfForRoundTrip(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"if-simple", "package main\n\nfunc F(x int) int {\n    if x > 0 {\n        return 1\n    }\n    return 0\n}\n"},
		{"if-else", "package main\n\nfunc F(x int) int {\n    if x > 0 {\n        return 1\n    } else {\n        return 0\n    }\n}\n"},
		{"if-else-if-chain", "package main\n\nfunc F(x int) int {\n    if x > 5 {\n        return 1\n    } else if x > 0 {\n        return 2\n    } else {\n        return 0\n    }\n}\n"},
		{"if-nested", "package main\n\nfunc F(a int, b int) int {\n    if a > 0 {\n        if b > 0 {\n            return 1\n        }\n    }\n    return 0\n}\n"},
		{"if-comment", "package main\n\nfunc F(x int) int {\n    // check\n    if x > 0 { // positive\n        return 1\n    }\n    return 0\n}\n"},
		{"for-three-clause", "package main\n\nfunc G() {\n    for i := 0; i < 3; i++ {\n        println(i)\n    }\n}\n"},
		{"for-cond-only", "package main\n\nfunc G(n int) {\n    for n > 0 {\n        n = n - 1\n    }\n}\n"},
		{"for-infinite", "package main\n\nfunc G() {\n    for {\n        break\n    }\n}\n"},
		{"for-range", "package main\n\nfunc G(xs []int) {\n    for _, v := range xs {\n        println(v)\n    }\n}\n"},
		{"for-nested-if", "package main\n\nfunc G(xs []int) {\n    for _, v := range xs {\n        if v > 0 {\n            println(v)\n        }\n    }\n}\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Print(Parse(c.src))
			if got != c.src {
				t.Errorf("round-trip 不一致\n--- got ---\n%q\n--- want ---\n%q", got, c.src)
			}
		})
	}
}

// countKind 统计树中某类节点数量（测试辅助）。
func countKind(root *Node, kind NodeKind) int {
	n := 0
	walk(root, func(x *Node) bool {
		if x.Kind == kind {
			n++
		}
		return true
	})
	return n
}

// firstKind 返回首个某类节点（测试辅助）。
func firstKind(root *Node, kind NodeKind) *Node {
	var found *Node
	walk(root, func(x *Node) bool {
		if found != nil {
			return false
		}
		if x.Kind == kind {
			found = x
			return false
		}
		return true
	})
	return found
}

// countChildKind 统计某节点直接子节点中某类的数量（测试辅助）。
func countChildKind(n *Node, kind NodeKind) int {
	if n == nil {
		return 0
	}
	c := 0
	for _, ch := range n.Children {
		if ch.Kind == kind {
			c++
		}
	}
	return c
}

// TestIfForNodeStructure 验证 if/for 不是 token 透传，而是建立了语义节点：
// if 条件为表达式节点、then/else 为块、else-if 为嵌套 NIf；for 含 NForHeader + NBlock。
func TestIfForNodeStructure(t *testing.T) {
	t.Run("if-condition-and-blocks", func(t *testing.T) {
		root := Parse("package main\n\nfunc F(x int) int {\n    if x > 0 {\n        return 1\n    } else {\n        return 0\n    }\n}\n")
		ifs := countKind(root, NIf)
		if ifs != 1 {
			t.Fatalf("期望 1 个 NIf，实际 %d", ifs)
		}
		if countKind(root, NBinary) < 1 {
			t.Error("if 条件未解析为表达式节点（NBinary）")
		}
		iff := firstKind(root, NIf)
		if blocks := countChildKind(iff, NBlock); blocks != 2 {
			t.Errorf("NIf 直接子节点中期望 then/else 2 个 NBlock，实际 %d", blocks)
		}
	})

	t.Run("else-if-nested", func(t *testing.T) {
		root := Parse("package main\n\nfunc F(x int) int {\n    if x > 5 {\n        return 1\n    } else if x > 0 {\n        return 2\n    }\n}\n")
		if ifs := countKind(root, NIf); ifs != 2 {
			t.Errorf("else-if 应为嵌套 NIf，期望 2 个，实际 %d", ifs)
		}
	})

	t.Run("for-header-and-body", func(t *testing.T) {
		root := Parse("package main\n\nfunc G() {\n    for i := 0; i < 3; i++ {\n        println(i)\n    }\n}\n")
		fr := firstKind(root, NFor)
		if fr == nil {
			t.Fatal("未建立 NFor 节点")
		}
		if countChildKind(fr, NForHeader) != 1 {
			t.Error("NFor 下未建立 NForHeader 节点")
		}
		if countChildKind(fr, NBlock) != 1 {
			t.Error("NFor 下未建立 body NBlock 节点")
		}
	})

	t.Run("nested-if-in-for", func(t *testing.T) {
		root := Parse("package main\n\nfunc G(xs []int) {\n    for _, v := range xs {\n        if v > 0 {\n            println(v)\n        }\n    }\n}\n")
		if countKind(root, NFor) != 1 || countKind(root, NIf) != 1 {
			t.Errorf("for 内嵌 if 结构缺失：NFor=%d NIf=%d",
				countKind(root, NFor), countKind(root, NIf))
		}
	})
}

// TestIfForLowerParity 对拍：含 if/for 的函数经 Lower 后必须与 compiler.Compile
// 逐字节一致。case 中刻意放入大写函数名调用，验证块内符号引用在语句节点下仍被
// pubonly 正确改写（证明语义化后的节点对降级 pass 透明）。
func TestIfForLowerParity(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"if-return", "package main\n\nfunc F(x int) int {\n    if x > 0 {\n        return 1\n    }\n    return 0\n}\n"},
		{"if-else", "package main\n\nfunc F(x int) int {\n    if x > 0 {\n        return 1\n    } else {\n        return 0\n    }\n}\n"},
		{"if-else-if", "package main\n\nfunc F(x int) int {\n    if x > 5 {\n        return 1\n    } else if x > 0 {\n        return 2\n    } else {\n        return 0\n    }\n}\n"},
		{"for-three-clause", "package main\n\nfunc G() {\n    for i := 0; i < 3; i++ {\n        println(i)\n    }\n}\n"},
		{"for-range", "package main\n\nfunc G(xs []int) {\n    for _, v := range xs {\n        println(v)\n    }\n}\n"},
		{"if-call-private-func", "package main\n\nfunc Get() int {\n    return 3\n}\n\nfunc Use(x int) int {\n    if x > 0 {\n        return Get()\n    }\n    return 0\n}\n"},
		{"for-call-private-func", "package main\n\nfunc Tick() {\n    println(1)\n}\n\nfunc G() {\n    for i := 0; i < 3; i++ {\n        Tick()\n    }\n}\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, err := compiler.Compile(c.name+".gx", c.src)
			if err != nil {
				t.Fatalf("compiler.Compile 失败: %v", err)
			}
			got := Print(Lower(Parse(c.src)))
			if got != res.GoSource {
				t.Errorf("对拍不一致\n--- frontast got ---\n%q\n--- compiler want ---\n%q", got, res.GoSource)
			}
		})
	}
}
