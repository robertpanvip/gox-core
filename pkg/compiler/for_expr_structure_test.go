package compiler

import (
	"testing"
)

// TestForInitPostStructured 是 P1-2 的先红测试：
// ForHeader 的 Init/Post 不能只是散叶，赋值/调用/二元/自增表达式必须建成子树。
// 目标（评审）：
//
//	for i := calculate(1 + 2); i < 10; i++ {}   → Init 含 NCall+NBinary，Post 含结构化自增
//	for i = i + 1; ...                           → Init/Post 含 NBinary
//	for i, j = i+1, j-1; ...                     → 多 LHS/RHS 结构化
func TestForInitPostStructured(t *testing.T) {
	cases := []struct {
		name      string
		src       string
		initKinds []NodeKind // Init 子树（不含 NAssign 壳）中必须出现的节点类型
		postKinds []NodeKind // Post 子树中必须出现的节点类型
	}{
		{
			name:      "call-and-binary-init",
			src:       "package p\nfunc f(){ for i := calculate(1 + 2); i < 10; i++ {} }\n",
			initKinds: []NodeKind{NCall, NBinary},
			postKinds: []NodeKind{NIncDec}, // i++ 必须结构化为 NIncDec，不能只靠 round-trip 漏检
		},
		{
			name:      "binary-post-assign",
			src:       "package p\nfunc f(){ for i := 0; i < 10; i = i + 1 {} }\n",
			postKinds: []NodeKind{NBinary},
		},
		{
			name:      "append-post",
			src:       "package p\nfunc f(){ for x := make([]int, 0); len(x) < 10; x = append(x, 1) {} }\n",
			initKinds: []NodeKind{NCall},
			postKinds: []NodeKind{NCall},
		},
		{
			name:      "multi-assign-post",
			src:       "package p\nfunc f(){ for i, j := 0, 1; i < j; i, j = i+1, j-1 {} }\n",
			postKinds: []NodeKind{NBinary},
		},
	}

	hasKind := func(n *Node, k NodeKind) bool {
		found := false
		walk(n, func(x *Node) bool {
			if x.Kind == k {
				found = true
			}
			return !found
		})
		return found
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := Parse(tc.src)
			if got := Print(root); got != tc.src {
				t.Fatalf("Print 不等于源码：\ngot  %q\nwant %q", got, tc.src)
			}
			var h *Node
			walk(root, func(n *Node) bool {
				if n.Kind == NForHeader {
					h = n
					return false
				}
				return true
			})
			if h == nil {
				t.Fatal("未找到 NForHeader")
			}
			for _, k := range tc.initKinds {
				if h.ForInit == nil || !hasKind(h.ForInit, k) {
					t.Errorf("Init 子树应含 %s", k)
				}
			}
			for _, k := range tc.postKinds {
				if h.ForPost == nil || !hasKind(h.ForPost, k) {
					t.Errorf("Post 子树应含 %s", k)
				}
			}
		})
	}
}
