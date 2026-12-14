package compiler

import "testing"

// TestForHeaderStructured 是 P1-3「ForHeader 结构化」的先红测试。
// 三段式 for 的 header 应拆成 Init/Cond/Post 结构化子树；
// range 形式应标记为 IsRange 且 Init 承载 NAssign；
// 条件式/无限式保持合理（cond 子树 / 空）。
func TestForHeaderStructured(t *testing.T) {
	cases := []struct {
		name        string
		src         string
		wantInit    NodeKind // 0 表示无
		wantCond    NodeKind
		wantPost    NodeKind
		wantIsRange bool
	}{
		{"three-clause", "package p\nfunc f(){ for i := 0; i < 10; i++ {} }\n", NAssign, NBinary, NExprStmt, false},
		{"condition-only", "package p\nfunc f(){ for x > 0 {} }\n", 0, NBinary, 0, false},
		{"range", "package p\nfunc f(xs []int){ for i, v := range xs {} }\n", NAssign, 0, 0, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := Parse(tc.src)
			found := false
			walk(root, func(n *Node) bool {
				if n.Kind != NFor {
					return true
				}
				for _, c := range n.Children {
					if c.Kind != NForHeader {
						continue
					}
					found = true
					checkFor := func(label string, got *Node, want NodeKind) {
						if want == 0 {
							if got != nil {
								t.Errorf("%s 应为 nil，got %s", label, got.Kind)
							}
							return
						}
						if got == nil {
							t.Errorf("%s 应为 %s，got nil", label, want)
							return
						}
						if got.Kind != want {
							t.Errorf("%s kind got %s want %s", label, got.Kind, want)
						}
						if len(got.Children) == 0 {
							t.Errorf("%s 应为结构化子树(有 Children)", label)
						}
					}
					checkFor("Init", c.ForInit, tc.wantInit)
					checkFor("Cond", c.ForCond, tc.wantCond)
					checkFor("Post", c.ForPost, tc.wantPost)
					if c.IsRange != tc.wantIsRange {
						t.Errorf("IsRange got %v want %v", c.IsRange, tc.wantIsRange)
					}
				}
				return true
			})
			if !found {
				t.Fatal("未找到 NForHeader")
			}
		})
	}
}

// TestForHeaderEmitParity 保证结构化后 emit 与 compiler 逐 token 对拍一致。
func TestForHeaderEmitParity(t *testing.T) {
	cases := []string{
		"package p\nfunc f(){ for i := 0; i < 10; i++ {} }\n",
		"package p\nfunc f(){ for x > 0 {} }\n",
		"package p\nfunc f(){ for {} }\n",
		"package p\nfunc f(xs []int){ for i, v := range xs {} }\n",
		"package p\nfunc f(){ for i, j := 0, 1; i < j; i, j = i+1, j-1 {} }\n",
		"package p\nsig n = 0\nfunc f(){ for i := 0; i < n; i++ {} }\n",
	}
	for i, src := range cases {
		t.Run(itoa(i), func(t *testing.T) { assertGoParity(t, src) })
	}
}

// TestForInitScopeBinding 锁定结构化后 for init 变量仍被正确登记作用域
// （collectForInit 必须能从结构化 Init 读 LHS，否则条件体的 i 绑定丢失）。
func TestForInitScopeBinding(t *testing.T) {
	cases := []string{
		"package p\nsig i = 5\nfunc f(){ for i := 0; i < 3; i++ {} }\n", // init 遮蔽外层 sig i
		"package p\nfunc f(xs []int){ for i, v := range xs { _, _ = i, v } }\n",
	}
	for i, src := range cases {
		t.Run(itoa(i), func(t *testing.T) { assertGoParity(t, src) })
	}
}
