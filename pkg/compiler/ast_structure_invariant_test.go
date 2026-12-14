package compiler

import (
	"reflect"
	"testing"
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

// TestTokenUniqueOwnership 锁定不变量：合法源码里每个源码 token 位置只被一个叶子
// 节点持有（From/To 单 token 的叶子），不重复消费。旁挂 JsxInfo 不在 Children，
// 不计入本约束。
func TestTokenUniqueOwnership(t *testing.T) {
	sources := []string{
		"package p\nfunc f(a int) int { b := a + 1; return b }\n",
		"package p\ntype T struct { A int; B string }\nfunc f(){ t := T{A:1}; _ = t }\n",
		"package p\nfunc f(){ if x { g() } else { h() }; for i:=0;i<3;i++{} }\n",
		"package p\nfunc f(xs []int){ for _, v := range []int{1,2,3} { println(v) } }\n",
		"package p\nfunc f(){ for i, j := 0, 1; i < j; i, j = i+1, j-1 {} }\n",
	}
	for si, src := range sources {
		seen := map[int]bool{}
		root := Parse(src)
		walk(root, func(n *Node) bool {
			if len(n.Children) == 0 { // 叶：From..To 应恰为单 token
				if n.To == n.From+1 {
					if seen[n.From] {
						t.Fatalf("源码 #%d: token 位置 %d 被重复持有（%s text=%q）",
							si, n.From, n.Kind, n.Text())
					}
					seen[n.From] = true
				}
			}
			return true
		})
	}
}
