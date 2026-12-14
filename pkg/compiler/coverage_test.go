package compiler

import (
	"testing"
)

// TestNodeKindCoverage 是 AST 覆盖度的可执行清单：逐特性 Parse，断言其落树形态。
// 分两类：
//   - structured：有专门语义 Node（可基于视图/TypeOf 做代码生成与语义分析）
//   - passthrough：仅散叶透传（round-trip 无损，但树上无语义节点，是基于树生成的盲点）
//
// 这张表就是「AST 是否覆盖全部语言特性」的权威答案，随语言演进更新。
func TestNodeKindCoverage(t *testing.T) {
	structured := []struct {
		name string
		src  string
		want NodeKind // 至少出现一个该 Kind
	}{
		{"package", "package p\n", NPackage},
		{"import", "package p\nimport \"fmt\"\n", NImport},
		{"var", "package p\nvar a int = 1\n", NVar},
		{"sig 声明", "package p\nsig n = 0\n", NVar},
		{"let 声明", "package p\nlet e = 3\n", NVar},
		{"func", "package p\nfunc F() {}\n", NFunc},
		{"方法 receiver", "package p\nfunc (r *T) M() {}\n", NPtrType},
		{"泛型参数", "package p\nfunc G[T any](x T) {}\n", NTypeParams},
		{"结果列表", "package p\nfunc F() (int, error) { return 0, nil }\n", NResultList},
		{"type struct", "package p\ntype T struct { A int }\n", NType},
		{"struct 字段", "package p\ntype T struct { A int }\n", NField},
		{"interface 方法", "package p\ntype I interface { Foo() }\n", NMethod},
		{"enum", "package p\nenum C int { A; B }\n", NEnum},
		{"enum 成员", "package p\nenum C int { A }\n", NEnumMember},
		{"if/else", "package p\nfunc f(){ if x { a() } else { b() } }\n", NIf},
		{"for", "package p\nfunc f(){ for i:=0;i<3;i++ {} }\n", NFor},
		{"for header", "package p\nfunc f(){ for i:=0;i<3;i++ {} }\n", NForHeader},
		{"return", "package p\nfunc f(){ return 1 }\n", NReturn},
		{"赋值", "package p\nfunc f(){ a = 1 }\n", NAssign},
		{"表达式语句", "package p\nfunc f(){ g() }\n", NExprStmt},
		{"块", "package p\nfunc f(){ {} }\n", NBlock},
		{"二元运算", "package p\nfunc f(){ a := 1+2 }\n", NBinary},
		{"调用", "package p\nfunc f(){ g() }\n", NCall},
		{"选择器", "package p\nfunc f(){ a.b }\n", NSelector},
		{"括号", "package p\nfunc f(){ a := (1) }\n", NParen},
		{"union", "package p\nfunc f(a int|string) {}\n", NUnion},
		{"指针类型(var)", "package p\nvar a *int\n", NPtrType},
		{"切片类型(var)", "package p\nvar a []int\n", NSliceType},
		{"map 复合类型", "package p\ntype T struct { a map[string]int }\n", NCompositeType},
		{"泛型实例化 selector", "package p\ntype T struct { a Box[int] }\n", NSelector},
		{"复合字面量 []T{}", "package p\nfunc f(){ a := []int{1} }\n", NCompositeLit},
		{"lambda", "package p\nfunc f(){ g := (x) => x+1 }\n", NLambda},
		{"错误传播 ?", "package p\nfunc f(){ x := g()? }\n", NQuestion},
		{"is 守卫", "package p\nfunc f(){ if x is int {} }\n", NTypeGuard},
		{"解构", "package p\nfunc f(){ {a,b} := obj }\n", NDestructure},
		{"标识符", "package p\n", NIdent},
		{"字面量", "package p\nvar a = 1\n", NLit},
		{"trivia", "package p // x\n", NTrivia},
		// --- Go 原生语法（AST 完备性补全）---
		{"switch", "package p\nfunc f(){ switch x { case 1: a(); default: b() } }\n", NSwitch},
		{"switch 三段式 init", "package p\nfunc f(){ switch x := g(); x { case 1: a() } }\n", NAssign},
		{"case 子句", "package p\nfunc f(){ switch x { case 1: a() } }\n", NCase},
		{"default 子句", "package p\nfunc f(){ switch x { default: b() } }\n", NCase},
		{"类型开关", "package p\nfunc f(){ switch v := x.(type) { case int: a() } }\n", NSwitch},
		{"select", "package p\nfunc f(){ select { case <-ch: a() } }\n", NSelect},
		{"defer", "package p\nfunc f(){ defer g() }\n", NDefer},
		{"go", "package p\nfunc f(){ go g() }\n", NGo},
		{"break", "package p\nfunc f(){ break }\n", NBranch},
		{"continue", "package p\nfunc f(){ continue }\n", NBranch},
		{"goto", "package p\nfunc f(){ goto L }\n", NBranch},
		{"fallthrough", "package p\nfunc f(){ fallthrough }\n", NBranch},
		{"label", "package p\nfunc f(){ L: for {} }\n", NLabel},
		{"const", "package p\nconst c = 1\n", NConst},
		{"空语句", "package p\nfunc f(){ ; }\n", NEmptyStmt},
		{"索引", "package p\nfunc f(){ a := xs[0] }\n", NIndex},
		{"切片表达式", "package p\nfunc f(){ a := xs[1:2] }\n", NSliceExpr},
		{"类型断言", "package p\nfunc f(){ a := x.(int) }\n", NTypeAssert},
		{"函数字面量", "package p\nfunc f(){ g := func(a int) int { return a } }\n", NFuncLit},
		{"一元运算", "package p\nfunc f(){ a := -x; b := !ok; c := &v; d := *p; e := <-ch }\n", NUnary},
		{"数组类型 [N]T", "package p\ntype T struct { a [3]int }\n", NArrayType},
		{"通道类型", "package p\nvar ch chan int\nvar r <-chan int\n", NChanType},
		{"函数类型", "package p\nvar f func(int) string\n", NFuncType},
		{"JSX", "package p\nfunc V() any { return <div>x</div> }\n", NJsx},
		{"struct 字段指针类型", "package p\ntype T struct { a *int }\n", NPtrType},
		{"struct 字段切片类型", "package p\ntype T struct { a []string }\n", NSliceType},
		{"切片省略上界", "package p\nfunc f(){ a := xs[:3] }\n", NSliceExpr},
		{"切片省略下界", "package p\nfunc f(){ a := xs[1:] }\n", NSliceExpr},
		{"多返回值类型断言", "package p\nfunc f(){ y, ok := z.(string) }\n", NTypeAssert},
		{"channel 接收一元", "package p\nfunc f(){ v := <-ch }\n", NUnary},
		{"无参函数字面量", "package p\nfunc f(){ h := func() {} }\n", NFuncLit},
		{"const 分组", "package p\nconst (\n a = 1\n b = 2\n)\n", NConst},
		// --- 实证补漏（清单外探测发现）---
		{"匿名 struct 类型", "package p\nvar v struct{ A int }\n", NStructType},
		{"匿名 interface 类型", "package p\nvar v interface{ Foo() }\n", NInterfaceType},
		{"map 复合字面量", "package p\nfunc f(){ m := map[string]int{\"a\":1} }\n", NCompositeLit},
		{"匿名 struct 字段", "package p\nvar v struct{ A int }\n", NField},
	}

	for _, tc := range structured {
		t.Run("structured/"+tc.name, func(t *testing.T) {
			root := Parse(tc.src)
			if !hasKind(root, tc.want) {
				t.Errorf("期望出现 %s 节点，但树里没有", tc.want.String())
			}
			// 结构化节点也必须 round-trip 无损。
			if got := Print(root); got != tc.src {
				t.Errorf("round-trip 不一致: got %q want %q", got, tc.src)
			}
		})
	}
}

func hasKind(n *Node, k NodeKind) bool {
	found := false
	walk(n, func(c *Node) bool {
		if c.Kind == k {
			found = true
			return false
		}
		return !found
	})
	return found
}
