package compiler

import (
	"strings"
	"testing"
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

// TestIfCondBraceIsBlock 回归：if 条件末尾的 '{' 必须是 then-block，不能被
// tryParseNamedCompositeLit 误判成具名复合字面量 `true{...}` 而吞掉整个 body。
// 该误判会让 body 内的 JSX 作为普通叶子原样残留（非法的 `return <div/>`），
// 且因 token 原样输出在纯 Go 语句里看不出差异，直到出现 JSX 才暴露。
// 真实触发于 gox-sample app.gx 的 `if i >= len(xs) { return <div/> }`。
func TestIfCondBraceIsBlock(t *testing.T) {
	cases := []struct {
		name, src string
	}{
		{"if-return-jsx", "package p\nfunc f() any { if true { return <div/> }; return nil }\n"},
		{"if-else-jsx", "package p\nfunc f(a bool) any { if a { return <span/> } else { return <b/> } }\n"},
		{"else-if-jsx", "package p\nfunc f(a bool) any { if a { return <span/> } else if !a { return <b/> }; return nil }\n"},
		{"nested-if-jsx", "package p\nfunc f(a,b bool) any { if a { if b { return <div/> } }; return nil }\n"},
		{"for-return-jsx", "package p\nfunc f() any { for i:=0;i<3;i++ { return <div/> }; return nil }\n"},
		{"switch-return-jsx", "package p\nfunc f(x int) any { switch x { case 1: return <div/> }; return nil }\n"},
		// if 条件里合法的复合字面量（括号包裹）不能被误伤。
		{"if-cond-composite", "package p\ntype T struct{ ok bool }\nfunc f() any { if (T{ok:true}).ok { return 1 }; return 0 }\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assertGoParity(t, c.src)
			// 产物必须是合法 Go（走语法闸门，防止 JSX 残留蒙混过关）。
			if _, err := Compile("check.go", GenerateGoFromTree(Parse(c.src))); err != nil {
				t.Errorf("产物非法: %v", err)
			}
		})
	}
}

// TestIfInitMultiVarBodyBoundary 回归：带多变量短声明的 if-init
// （`if s, e := g(); cond {`）此前只解析单左值，pos 停在首个名字后，
// 导致 cond 末尾标识符 `s {` 被误判成复合字面量 s{...} 吞掉 body，
// 进而把 body 内的 sig 写 `caretCol = s` 挤成读调用 `caretCol() = s`。
func TestIfInitMultiVarBodyBoundary(t *testing.T) {
	src := "package p\n" +
		"sig caretCol = 0\n" +
		"func g() (int, int) { return 0, 1 }\n" +
		"func f() {\n" +
		"    if s, e := g(); e > s {\n" +
		"        caretCol = s\n" +
		"    }\n" +
		"}\n"
	// round-trip 无损
	if got := Print(Parse(src)); got != src {
		t.Fatalf("round-trip 不一致\n--- got ---\n%q\n--- want ---\n%q", got, src)
	}
	got := GenerateGoFromTree(Parse(src))
	// 产物里 sig 写必须是 caretCol(s)，不能是 caretCol() = s。
	if strings.Contains(got, "caretCol() =") {
		t.Fatalf("sig 写被误判为读调用：\n%s", got)
	}
	if !strings.Contains(got, "caretCol(s)") {
		t.Fatalf("sig 写未正确编译为 caretCol(s)：\n%s", got)
	}
	// 产物必须是合法 Go。
	if _, err := Compile("check.go", got); err != nil {
		t.Fatalf("产物非法: %v\n%s", err, got)
	}
}
