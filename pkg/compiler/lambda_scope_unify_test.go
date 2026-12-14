package compiler

import "testing"

// TestLambdaBodyCollectedOnce 是"统一 Lambda Scope 收集"专项的先红测试。
//
// 第三轮把 Lambda body 子树纳入 NLambda.Children 后，主树 collect 会递归进入
// body（block 或 expr）。此时旧的 resolveLambdaBodyBlocks 又对同一棵 body 子树
// 单独 collect + resolveRefsIn，造成同一批节点被收集两次、nodeScope 被写入两次、
// 声明 Binding 被附着两次。两次结果互相覆盖，emit 输出看不出差异，故必须用结构
// 计数钩子把"重复收集"变成可复现的失败。
//
// 统一后：每个 AST 节点在 collect 阶段应恰好被访问 1 次。
func TestLambdaBodyCollectedOnce(t *testing.T) {
	cases := []struct {
		name, src string
	}{
		{
			"block-with-short-decl",
			"package p\nsig count = 0\nfunc f(){ g(() => { x := 1; count += x }) }\n",
		},
		{
			"block-nested-lambda",
			"package p\nfunc f(){ g(x => (y => { z := x + y; return z })) }\n",
		},
		{
			"expr-body",
			"package p\nfunc f(){ g(x => x + 1) }\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := Parse(tc.src)
			r := Resolve(root)
			if r == nil || r.collectVisits == nil {
				t.Fatal("Resolver.collectVisits 未初始化")
			}
			// 遍历整棵主树（body 已在 Children 中），断言每个节点恰好 collect 一次。
			var dups, missing int
			var firstDup string
			walk(root, func(n *Node) bool {
				c := r.collectVisits[n]
				if c == 0 {
					missing++
				} else if c > 1 {
					dups++
					if firstDup == "" {
						firstDup = n.Kind.String() + "@" + itoa(n.From) + " x" + itoa(c)
					}
				}
				return true
			})
			if dups > 0 || missing > 0 {
				t.Fatalf("collect 访问次数异常: 重复=%d(例 %s), 未访问=%d；期望每节点恰好 1 次",
					dups, firstDup, missing)
			}
		})
	}
}

// TestLambdaBodyScopeSemantics 验证统一收集后 Lambda body 内的声明遮蔽与引用绑定
// 仍正确（双重收集曾靠"后写覆盖"得到正确结果，统一后必须显式保证）：
//   - block body 内短声明遮蔽外层 sig，引用不再读调用化；
//   - 表达式体/块体内的参数与局部声明能被正确绑定。
//
// 用 assertGoParity 与 compiler 逐 token 对拍。
func TestLambdaBodyScopeParity(t *testing.T) {
	cases := []string{
		"package p\nsig count = 0\nfunc f(){ g(() => { count := 5; _ = count }) }\n",
		"package p\nfunc f(){ g(x => { y := x + 1; return y }) }\n",
		"package p\nsig count = 0\nlet d = Signal.computed(() => count * 2)\n",
	}
	for i, src := range cases {
		t.Run(itoa(i), func(t *testing.T) { assertGoParity(t, src) })
	}
}
