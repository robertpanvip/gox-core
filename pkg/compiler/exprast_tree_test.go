package compiler

import (
	"strings"
	"testing"
)

// E3 区间树对拍：独立核验 AST 节点的 [From,To) 覆盖原始 token 文本，
// 且父子嵌套关系正确。本测试不改任何既有测试，纯新增验证。

// nodeAt 找到覆盖 offset 且 Pos.Offset==off 的节点。
func nodeAt(a *SignalAST, off int) *GXExpr {
	return a.ExprAt(off)
}

// tokenTextSpan 取原始流 [from,to) 的文本拼接（跳过空白，便于断言）。
func tokenTextSpan(toks []Token, from, to int) string {
	var b strings.Builder
	for i := from; i < to && i < len(toks); i++ {
		if toks[i].Kind == Space || toks[i].Kind == Newline {
			continue
		}
		b.WriteString(toks[i].Text)
	}
	return b.String()
}

func TestExprTreeIntervalsCoverSource(t *testing.T) {
	src := `package main
sig count = 0
sig total = 0
func main() {
    count = 5
    count += 2
    count++
    println(count, total)
}
`
	toks, _, a := signalASTOf(src)

	if len(a.Nodes()) == 0 {
		t.Fatal("AST 无节点")
	}
	for _, n := range a.Nodes() {
		if n.From < 0 || n.To > len(toks) || n.From >= n.To {
			t.Errorf("节点 %v 区间非法 [From=%d,To=%d)，token 数=%d", n, n.From, n.To, len(toks))
			continue
		}
		// 每个节点的锚点下标 Idx 必须落在其区间内
		if n.Kind != ExSignalDecl && (n.Idx < n.From || n.Idx >= n.To) {
			t.Errorf("非声明节点 %v 的 Idx=%d 不在区间 [%d,%d)", n, n.Idx, n.From, n.To)
		}
		span := tokenTextSpan(toks, n.From, n.To)
		if span == "" {
			t.Errorf("节点 %v 区间覆盖文本为空", n)
		}
	}
}

func TestExprTreeNesting(t *testing.T) {
	src := `package main
sig count = 0
sig total = 0
func main() {
    count = total + 1
}
`
	_, _, a := signalASTOf(src)

	// 声明节点：count、total 各一（顶层，Parent==nil）
	// 引用节点：count(write)、total(read)
	var writeNode, readNode *GXExpr
	for _, n := range a.Nodes() {
		switch {
		case n.Kind == ExSignalWrite && n.Name == "count":
			writeNode = n
		case n.Kind == ExSignalRead && n.Name == "total":
			readNode = n
		}
	}
	if writeNode == nil {
		t.Fatal("未找到 count 写节点")
	}
	if readNode == nil {
		t.Fatal("未找到 total 读节点")
	}
	// 写节点是顶层；右值里的读节点应挂到写节点下
	if writeNode.Parent != nil {
		t.Errorf("写节点应为顶层，实际 parent=%v", writeNode.Parent)
	}
	if readNode.Parent != writeNode {
		t.Errorf("右值读节点 parent 应为写节点 %v，实际 %v", writeNode, readNode.Parent)
	}
	found := false
	for _, c := range writeNode.Children {
		if c == readNode {
			found = true
		}
	}
	if !found {
		t.Errorf("写节点 Children 未包含读节点：%v", writeNode.Children)
	}
	// Descendants 应能遍历到读节点
	desc := writeNode.Descendants()
	if len(desc) == 0 || desc[0] != readNode {
		t.Errorf("Descendants 应返回读节点，实际 %v", desc)
	}
	// Contains 语义
	if !writeNode.Contains(readNode.From, readNode.To) {
		t.Errorf("写节点区间应覆盖读节点：[%d,%d) vs [%d,%d)",
			writeNode.From, writeNode.To, readNode.From, readNode.To)
	}
}

func TestExprTreeRootsCoverAllNodes(t *testing.T) {
	src := `package main
sig a = 0
sig b = 0
func main() {
    a = b
    b++
    println(a)
}
`
	_, _, a := signalASTOf(src)
	// 所有节点要么在 RootNodes，要么可从某个 root 的 Descendants 到达；
	// 且每个非根节点的 parent 链最终到达某个 root。
	reachable := map[*GXExpr]bool{}
	for _, r := range a.RootNodes() {
		reachable[r] = true
		for _, d := range r.Descendants() {
			reachable[d] = true
		}
	}
	for _, n := range a.Nodes() {
		if !reachable[n] {
			t.Errorf("节点 %v 不可从任何 root 到达（parent=%v）", n, n.Parent)
		}
	}
}

// TestExprTreeNoBehaviorChange：E3 纯增量，转译产物必须与改造前一致。
// 用一组覆盖 sig 读/写/复合/自增/声明的源码，断言关键改写形态仍在。
func TestExprTreeNoBehaviorChange(t *testing.T) {
	src := `package main
sig count = 0
func main() {
    println(count)
    count = 5
    count += 2
    count++
}
`
	res, err := Compile("input.gx", src)
	if err != nil {
		t.Fatal(err)
	}
	if res.InvalidGo {
		t.Fatalf("产物非法：%s", res.GoSource)
	}
	out := res.GoSource
	for _, want := range []string{
		"Signal.New(0)",
		"println(count())",
		"count(5)",
		"count(count() + 2)",
		"count(count() + 1)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("产物缺少 %q\n---\n%s", want, out)
		}
	}
}
