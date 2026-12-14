package compiler

import (
	"reflect"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// TestViewPointsToChildDescendant 锁定不变量：每个节点的 View 视图里持有的 *Node
// 指针，必须都是该节点 Children 子树里的后代（视图是 Children 的命名指针别名，
// 不是第二棵树）。用反射递归提取所有 *Node 字段（含 []*Node 与嵌套 struct）。
func TestViewPointsToChildDescendant(t *testing.T) {
	sources := []string{
		"package p\nfunc f(a int) int { b := a + 1; return b }\n",
		"package p\ntype T struct { A int; B string }\nfunc f(){ t := T{A:1}; _ = t.A }\n",
		"package p\nfunc f(){ g := (x) => x + 1; _ = g(2) }\n",
		"package p\nfunc f(){ if x > 0 { g() } else { h() }; for i:=0;i<3;i++{} }\n",
		"package p\nfunc f(xs []int){ for _, v := range []int{1,2,3} { println(v) } }\n",
		"package p\nfunc f(){ for i := calculate(1 + 2); i < 10; i = i + 1 {} }\n",
		"package p\nfunc f(){ switch x := calculate(1 + 2); x { case 1: g() } }\n",
		"package p\nfunc f(){ switch a, b := getPair(); a { default: } }\n",
	}

	// descendantSet 收集 n 的整棵 Children 子树中的节点指针（不含 n 自身）。
	descendantSet := func(n *Node) map[*Node]bool {
		set := map[*Node]bool{}
		for _, c := range n.Children {
			walk(c, func(x *Node) bool {
				set[x] = true
				return true
			})
		}
		return set
	}
	// collectNodePtrs 用反射递归提取 v 中所有 *Node 指针。
	collectNodePtrs := func(v any) []*Node {
		var out []*Node
		var visit func(reflect.Value)
		visit = func(rv reflect.Value) {
			if !rv.IsValid() {
				return
			}
			switch rv.Kind() {
			case reflect.Interface, reflect.Ptr:
				if rv.IsNil() {
					return
				}
				if rv.Type() == reflect.TypeOf((*Node)(nil)) {
					out = append(out, rv.Interface().(*Node))
					return
				}
				visit(rv.Elem())
			case reflect.Slice, reflect.Array:
				for i := 0; i < rv.Len(); i++ {
					visit(rv.Index(i))
				}
			case reflect.Struct:
				for i := 0; i < rv.NumField(); i++ {
					visit(rv.Field(i))
				}
			}
		}
		visit(reflect.ValueOf(v))
		return out
	}

	for si, src := range sources {
		root := Parse(src)
		walk(root, func(n *Node) bool {
			if n.View == nil {
				return true
			}
			set := descendantSet(n)
			for _, ptr := range collectNodePtrs(n.View) {
				if ptr == nil {
					continue
				}
				if !set[ptr] {
					t.Fatalf("源码 #%d: %s 的 View 指向非后代节点 %s(text=%q from=%d)",
						si, n.Kind, ptr.Kind, ptr.Text(), ptr.From)
				}
			}
			return true
		})
	}
}

// TestTokenUniqueOwnership 锁定完整 token 覆盖不变量（评审第六轮升级）：
//  1. 每个有效 token 位置恰好被一个叶子持有——不缺失、不重复消费；
//  2. 每个内部节点的区间覆盖其全部子节点（From<=child.From, To>=child.To）；
//  3. 每个节点的 Children 按源码位置单调排列；
//  4. 每个子节点的 Parent 指向直接父节点。
//
// 旁挂 JsxInfo 不在 Children，不计入本约束。
func TestTokenUniqueOwnership(t *testing.T) {
	sources := []string{
		"package p\nfunc f(a int) int { b := a + 1; return b }\n",
		"package p\ntype T struct { A int; B string }\nfunc f(){ t := T{A:1}; _ = t }\n",
		"package p\nfunc f(){ if x { g() } else { h() }; for i:=0;i<3;i++{} }\n",
		"package p\nfunc f(xs []int){ for _, v := range []int{1,2,3} { println(v) } }\n",
		"package p\nfunc f(){ for i, j := 0, 1; i < j; i, j = i+1, j-1 {} }\n",
		"package p\nfunc f(){ i++; j-- }\n",
		"package p\nfunc f(){ for i:=0;i<3;i-- {} }\n",
	}
	for si, src := range sources {
		toks := syntaxapi.New(src).AllTokens()
		count := len(toks)
		seen := map[int]int{} // token 位置 → 持有它的叶子数
		root := Parse(src)
		walk(root, func(n *Node) bool {
			// (2)(3)(4)：内部节点区间覆盖、Children 单调、Parent 指向。
			prevFrom := -1
			for _, c := range n.Children {
				if c.Parent != n {
					t.Fatalf("源码 #%d: %s 的子节点 Parent 未指向直接父节点", si, n.Kind)
				}
				if c.From < prevFrom {
					t.Fatalf("源码 #%d: %s 的 Children 非源码单调（%d < %d）", si, n.Kind, c.From, prevFrom)
				}
				prevFrom = c.From
				if c.From < n.From || c.To > n.To {
					t.Fatalf("源码 #%d: %s 区间 [%d,%d) 未覆盖子节点 %s [%d,%d)",
						si, n.Kind, n.From, n.To, c.Kind, c.From, c.To)
				}
			}
			// (1)：叶必须恰覆盖单 token，登记持有次数。
			if len(n.Children) == 0 {
				if n.To != n.From+1 {
					t.Fatalf("源码 #%d: 叶 %s 区间非单 token [%d,%d)", si, n.Kind, n.From, n.To)
				}
				if n.From < 0 || n.From >= count {
					t.Fatalf("源码 #%d: 叶 token 下标越界 idx=%d (count=%d)", si, n.From, count)
				}
				seen[n.From]++
			}
			return true
		})
		// 完整覆盖：每个 token 位置恰有一个叶子持有。
		for i := 0; i < count; i++ {
			if seen[i] != 1 {
				t.Errorf("源码 #%d: token %d (%q) 被 %d 个叶子持有，want 1",
					si, i, toks[i].Text, seen[i])
			}
		}
	}
}
