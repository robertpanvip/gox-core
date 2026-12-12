package frontast

import (
	"testing"
)

// 切片类型 []T 与复合字面量 []T{...} 建成聚合节点，是 collections/objectlit 的前置。
func TestSliceTypeAndCompositeLit(t *testing.T) {
	cases := []struct {
		name           string
		src            string
		wantSliceTypes int
		wantComposite  int
	}{
		{"slice-param", "package main\nfunc f(xs []int) {}\n", 1, 0},
		{"slice-return", "package main\nfunc f() []int { return nil }\n", 1, 0},
		{"slice-nested", "package main\nfunc f(xs [][]int) {}\n", 2, 0},
		{"slice-lit", "package main\nfunc f() { xs := []int{1,2}; _ = xs }\n", 0, 1},
		{"slice-lit-empty", "package main\nfunc f() { xs := []string{}; _ = xs }\n", 0, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tree := Parse(c.src)
			if got := Print(tree); got != c.src {
				t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
			st, cl := 0, 0
			walk(tree, func(n *Node) bool {
				switch n.Kind {
				case NSliceType:
					st++
				case NCompositeLit:
					cl++
				}
				return true
			})
			if st != c.wantSliceTypes {
				t.Errorf("NSliceType=%d want %d", st, c.wantSliceTypes)
			}
			if cl != c.wantComposite {
				t.Errorf("NCompositeLit=%d want %d", cl, c.wantComposite)
			}
		})
	}
}
