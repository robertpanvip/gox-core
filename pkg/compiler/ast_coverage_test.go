package compiler

// ast_coverage_test.go —— AST 建树专项 P2：Token 覆盖与 View 后代不变量。
//
// 这两项是"基于 AST 的代码生成"的前置安全网：
//   - Token 覆盖：主树叶子恰好消费每个源码 token 一次（EOF 除外），保证无损树结构；
//   - View 后代：View 中引用的 *Node 必须属于宿主节点的子树，防止视图脱离主树
//     （第三轮/第五轮的旁挂子树若未纳入 Children，这里会立刻报警）。
//
// 仅对合法语料断言；畸形输入的健壮性由 ast_invariant_test.go 的 Fuzz 覆盖。
import (
	"reflect"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

func TestTokenCoverage(t *testing.T) {
	sources := []string{
		"package p\n",
		"package p\nfunc f(){ a := 1+2 }\n",
		"package p\nfunc f(){ g := (x) => x+1; _ = g }\n",
		"package p\ntype T struct{ A int }\nfunc f(){ t := T{A:1}; _ = t }\n",
		"package p\nfunc f(){ if x { g() } else { h() }; for i:=0;i<3;i++{} }\n",
		"package p\nfunc f(){ switch x { case 1: a(); default: b() } }\n",
		"package p\nfunc f(){ m := map[int]int{1:2}; _ = m }\n",
		"package p\nsig n = 0\nfunc f(){ g(() => { n += 1 }) }\n",
		"package p\nfunc f(){ switch x := calculate(1 + 2); x { case 1: g() } }\n",
		"package p\ntype T struct{ K int }\nfunc f(){ switch x := (T{K: 1}).K; x { case 1: } }\n",
		"package p\nfunc f(x any){ switch v := x.(type) { case int: _ = v } }\n",
	}
	for i, src := range sources {
		if bad := tokenCoverageError(src); bad != "" {
			t.Fatalf("源码 #%d 违反 Token 覆盖: %s\n源码: %q", i, bad, src)
		}
	}
}

// tokenCoverageError 返回首个 token 覆盖违规描述（空串表示通过），供 Test/Fuzz 复用。
func tokenCoverageError(src string) string {
	toks := syntaxapi.New(src).AllTokens()
	count := make([]int, len(toks))
	root := Parse(src)
	walk(root, func(n *Node) bool {
		if len(n.Children) == 0 && n.From >= 0 && n.From < len(count) {
			count[n.From]++
		}
		return true
	})
	for k := 0; k < len(toks)-1; k++ {
		if count[k] != 1 {
			return "token[" + itoa(k) + "]=" + toks[k].Text + " 消费次数=" + itoa(count[k])
		}
	}
	return ""
}

var nodePtrType = reflect.TypeOf((*Node)(nil))

// assertViewDescendantError 检查每个节点的 View 引用的 *Node 是否属于其子树。
// 用反射遍历 View 的所有指针/接口/切片/结构体字段，收集 *Node 引用。
func viewDescendantError(root *Node) string {
	var bad string
	walk(root, func(n *Node) bool {
		if bad != "" || n.View == nil {
			return bad == ""
		}
		desc := map[*Node]bool{}
		walk(n, func(c *Node) bool { desc[c] = true; return true })

		v := reflect.ValueOf(n.View)
		if v.Kind() == reflect.Ptr && !v.IsNil() {
			v = v.Elem()
		}
		if v.Kind() != reflect.Struct {
			return true
		}
		t := v.Type()
		for i := 0; i < v.NumField(); i++ {
			fv := v.Field(i)
			collectNodePtrs(fv, func(ref *Node) {
				if bad != "" || ref == nil {
					return
				}
				if !desc[ref] {
					bad = n.Kind.String() + "@" + itoa(n.From) + " 的 View." + t.Field(i).Name +
						" 引用 " + ref.Kind.String() + "@" + itoa(ref.From) + "，不在其子树"
				}
			})
		}
		return bad == ""
	})
	return bad
}

// collectNodePtrs 递归收集 v 中的 *Node 引用（指针/接口/切片/数组/结构体）。
func collectNodePtrs(v reflect.Value, fn func(*Node)) {
	if !v.IsValid() {
		return
	}
	switch v.Kind() {
	case reflect.Ptr:
		if v.Type() == nodePtrType {
			if nd, ok := v.Interface().(*Node); ok {
				fn(nd)
			}
			return
		}
		if !v.IsNil() {
			collectNodePtrs(v.Elem(), fn)
		}
	case reflect.Interface:
		if !v.IsNil() {
			collectNodePtrs(v.Elem(), fn)
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			collectNodePtrs(v.Index(i), fn)
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			collectNodePtrs(v.Field(i), fn)
		}
	}
}

func TestViewDescendant(t *testing.T) {
	sources := []string{
		"package p\nfunc f(a int) int { b := a+1; return b }\n",
		"package p\nfunc f(){ g := (x) => x+1; _ = g }\n",
		"package p\nfunc f(){ a := 1; a = a+1; _ = a }\n",
		"package p\ntype T struct{ A int }\nfunc f(){ t := T{A:1}; _ = t.A }\n",
		"package p\nfunc f(){ if x { g() }; for i:=0;i<3;i++{} }\n",
		"package p\nfunc f(a, b int){ c := a | b; _ = c }\n",
		"package p\nsig n = 0\nfunc f(){ g(() => { n += 1 }) }\n",
	}
	for i, src := range sources {
		if bad := viewDescendantError(Parse(src)); bad != "" {
			t.Fatalf("源码 #%d 违反 View 后代: %s\n源码: %q", i, bad, src)
		}
	}
}
