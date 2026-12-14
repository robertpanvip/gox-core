package compiler

import "testing"

// TestCaseExprStructured 是 P1-2「Case 表达式结构化」的先红测试。
// case 冒号前的表达式应由散叶升级为结构化子树：
//
//	case a+b:  → NCase 含 NBinary
//	case 1,2,3: → NCase 含多个表达式子树（逗号散叶分隔）
//	default:    → 无表达式，保持原样
func TestCaseExprStructured(t *testing.T) {
	cases := []struct {
		name      string
		src       string
		wantKinds []NodeKind // 冒号前表达式子树 kind 序列（按顺序）
	}{
		{
			"binary",
			"package p\nfunc f(a, b int){ switch { case a+b: g() } }\nfunc g(){}\n",
			[]NodeKind{NBinary},
		},
		{
			"multi-value",
			"package p\nfunc f(x int){ switch x { case 1, 2, 3: g() } }\nfunc g(){}\n",
			[]NodeKind{NLit, NLit, NLit},
		},
		{
			"logical",
			"package p\nfunc f(x int){ switch { case x > 0 && x < 10: g() } }\nfunc g(){}\n",
			[]NodeKind{NBinary},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := Parse(tc.src)
			found := false
			walk(root, func(n *Node) bool {
				if n.Kind != NCase || n.IsDefault {
					return true
				}
				found = true
				// 收集冒号前的表达式子树：非 trivia、非 'case' 关键字、非 ':' 的子节点。
				var exprs []*Node
				for _, c := range n.Children {
					if c.Kind == NTrivia || c.Kind == NKeyword ||
						(c.Kind == NPunct && (c.Tok.Text == ":" || c.Tok.Text == ",")) {
						continue
					}
					// 语句（冒号后的）不作为表达式：用 From < 冒号位置区分。
					if c.Kind == NExprStmt || c.Kind == NEmptyStmt || c.Kind == NAssign || c.Kind == NBlock {
						continue
					}
					exprs = append(exprs, c)
				}
				if len(exprs) != len(tc.wantKinds) {
					t.Fatalf("case 表达式子树数 got %d want %d: %v", len(exprs), len(tc.wantKinds), exprs)
				}
				for i, e := range exprs {
					if e.Kind != tc.wantKinds[i] {
						t.Fatalf("expr[%d] kind got %s want %s", i, e.Kind, tc.wantKinds[i])
					}
				}
				return false
			})
			if !found {
				t.Fatal("未找到 NCase")
			}
		})
	}
}

// TestCaseExprEmitParity 保证 case 表达式结构化后 emit 与 compiler 逐 token 对拍一致。
func TestCaseExprEmitParity(t *testing.T) {
	cases := []string{
		"package p\nfunc f(a, b int){ switch { case a+b: g() } }\nfunc g(){}\n",
		"package p\nfunc f(x int){ switch x { case 1, 2, 3: g(); case x+1: g() } }\nfunc g(){}\n",
		"package p\nfunc f(x int){ switch { case x > 0 && x < 10: g() } }\nfunc g(){}\n",
		"package p\nfunc f(x any){ switch x.(type) { case int: g(); case string: g() } }\nfunc g(){}\n",
		"package p\nfunc f(x int){ switch x { default: g() } }\nfunc g(){}\n",
		// 复合字面量 case 表达式：'{' 与内部 ':' 属于表达式，不能作为 case 边界。
		"package p\ntype T struct{ K int }\nfunc f(){ switch x { case T{K: 1}: g() } }\nfunc g(){}\n",
	}
	for i, src := range cases {
		t.Run(itoa(i), func(t *testing.T) { assertGoParity(t, src) })
	}
}

// TestCaseExprRoundTrip 锁定 case 复合字面量表达式的无损 round-trip（曾因 '{' 误判边界回归）。
func TestCaseExprRoundTrip(t *testing.T) {
	sources := []string{
		"package p\nfunc f() { switch x { case T{}: } }\n",
		"package p\nfunc f() { switch x { case T{K: 1, J: 2}: } }\n",
		"package p\nfunc f() { switch x { case 1, 2, 3: } }\n",
		"package p\nfunc f(a, b int) { switch { case a+b: } }\n",
	}
	for _, src := range sources {
		if got := Print(Parse(src)); got != src {
			t.Fatalf("case round-trip 有损\n got=%q\nwant=%q", got, src)
		}
	}
}
