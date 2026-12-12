package frontast

import (
	"testing"
)

// TestP1FuncReturnInferParity 覆盖 P1「函数返回类型丢失」：省略返回类型的函数
// 由 FuncView.InferredReturn 推断后插入参数表之后（对齐 compiler.transformFuncReturnInfer）。
func TestP1FuncReturnInferParity(t *testing.T) {
	cases := []string{
		"package main\nfunc f0(){ return 1 }\nfunc f1(){ return \"a\" }\n",
		"package main\nfunc f() int { return 1 }\n", // 显式返回类型不受影响
	}
	for _, src := range cases {
		assertGoParity(t, src)
	}
}

// TestP1LambdaSigReadParity 覆盖箭头函数 body 内的 sig 读补 ()：
// resolver 把 Children 中带 Bind 的标识符位置绑定回填到旁挂 LambdaBodyExpr。
func TestP1LambdaSigReadParity(t *testing.T) {
	cases := []string{
		"package main\nsig count = 0\nlet d = Signal.computed(() => count * 2)\n",
		"package main\nsig count = 0\nlet d = Signal.computed(() => count)\n",
	}
	for _, src := range cases {
		assertGoParity(t, src)
	}
}

// TestP1SigShadowShortDeclParity 覆盖 P1「sig 遮蔽短声明」：
//   - `sig count=0; count:=5` 遮蔽后引用不再读调用化；
//   - `sig count=10; count:=count+1` 的 RHS 仍指向外层 sig（补 ()），且不栈溢出。
func TestP1SigShadowShortDeclParity(t *testing.T) {
	cases := []string{
		"package main\nfunc f(){ sig count = 0; count := 5; _ = count }\n",
		"package main\nfunc f(){ sig count = 10; count := count + 1; _ = count }\n",
		"package main\nsig count = 0\nfunc f() int { count := 5; return count }\n",
		"package main\nfunc f() int { n := 5; return n }\n",
	}
	for _, src := range cases {
		assertGoParity(t, src)
	}
}

// TestP1CollectionsMapFilterParity 覆盖 P1「collections 提升」中的 MapFilter 融合
// 参数丢失：func(...) 字面量作为实参必须进 CallView.Args（isExprKind 含 NFuncLit）。
func TestP1CollectionsMapFilterParity(t *testing.T) {
	cases := []string{
		"package main\nfunc f(xs []int){ y := xs.flatMap(x => []int{x}); _ = y }\n",
		"package main\nimport \"strconv\"\nfunc keep(s string) bool { return s != \"\" }\nfunc f(nums []int){ labels := nums.map(strconv.itoa).filter(func(s string) bool { return keep(s) }); _ = labels }\n",
	}
	for _, src := range cases {
		assertGoParity(t, src)
	}
}

// TestP1PubConstParity 覆盖 P1「enum/const 成员引用」相关：pub const 小写名提升导出，
// 修复 parser 的 pub 前缀 switch 漏掉 const 分支。
func TestP1PubConstParity(t *testing.T) {
	cases := []string{
		"package main\npub const max_size = 100\nfunc f(){ _ = max_size }\n",
		"package main\npub enum color { red, green }\nfunc f(){ var c color = colorRed; _ = c }\n",
	}
	for _, src := range cases {
		assertGoParity(t, src)
	}
}
