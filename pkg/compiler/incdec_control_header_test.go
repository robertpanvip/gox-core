package compiler

import "testing"

// TestIncDecStatementsAfterSelectorOrIndex 回归真实 Go 代码改名为 .gx 后，
// selector/index 表达式作为控制头时，body 内的 ++/-- 必须仍是合法语句。
func TestIncDecStatementsAfterSelectorOrIndex(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "range-selector",
			src: `package p

var n int

type T struct{ M map[int]int }

func f(t T) {
	for k, v := range t.M {
		_, _ = k, v
		n++
	}
}
`,
		},
		{
			name: "switch-selector",
			src: `package p

var n int

type T struct{ X int }

func f(t T) {
	switch t.X {
	case 1:
		n++
	}
}
`,
		},
		{
			name: "switch-index",
			src: `package p

var n int

func f(s []byte) {
	switch s[0] {
	case 1:
		n++
	}
}
`,
		},
		{
			name: "three-clause-multi-post",
			src: `package p

var n int

func f(path []int) {
	for i, j := 0, len(path)-1; i < j; i, j = i+1, j-1 {
		path[i], path[j] = path[j], path[i]
		n++
	}
}
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := Parse(tc.src)
			if got := Print(root); got != tc.src {
				t.Fatalf("Print(Parse(src)) != src:\ngot  %q\nwant %q", got, tc.src)
			}

			incCount := 0
			walk(root, func(n *Node) bool {
				if n.Kind == NIncDec {
					incCount++
					if n.Parent == nil || n.Parent.Kind != NExprStmt {
						t.Errorf("NIncDec 父节点应为 NExprStmt，实际 %v", n.Parent)
					}
				}
				return true
			})
			if incCount != 1 {
				t.Fatalf("NIncDec 数量 = %d, want 1", incCount)
			}

			res := GenerateGoResult(root)
			for _, d := range res.Diags {
				if d.Code == "incdec-not-statement" {
					t.Errorf("合法语句 ++ 被误报: %+v", d)
				}
			}
			if err := res.Validate(); err != nil {
				t.Fatalf("生成 Go 非法: %v", err)
			}
		})
	}
}
