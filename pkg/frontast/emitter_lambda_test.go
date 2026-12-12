package frontast

import (
	"strings"
	"testing"
)

// TestEmitterLambdaParamInfer 验证 lambda 参数/返回类型在建树阶段被推断回填（读节点旁挂信息）。
func TestEmitterLambdaParamInfer(t *testing.T) {
	cases := []struct {
		src       string
		wantParam []string // 参数 TypeText
		wantRes   string   // LambdaResult
	}{
		{"package p\nfunc f(){ g(x => x + 1) }\n", []string{"int"}, "int"},
		{"package p\nfunc f(){ g((x int) => x + 1) }\n", []string{"int"}, "int"},
		{"package p\nfunc f(){ g((x int, y string) => x) }\n", []string{"int", "string"}, "int"},
		{"package p\nfunc f(){ g(() => 42) }\n", nil, "int"},
		{"package p\nfunc f(){ g(x => { return x }) }\n", []string{"any"}, "void"},
		{"package p\nfunc f(){ g(x => println(x)) }\n", []string{"any"}, "void"},
		{"package p\nfunc f(){ g(x => x > 0) }\n", []string{"int"}, "bool"},
		{"package p\nfunc f(){ g(x => len(x)) }\n", []string{"string"}, "int"},
		{"package p\nfunc f(){ g(x => \"hi\" + x) }\n", []string{"string"}, "string"},
		{"package p\nfunc f(){ g(() => true) }\n", nil, "bool"},
		{"package p\nfunc f(){ g(x => !x) }\n", []string{"any"}, "bool"},
		{"package p\ntype T struct{ Name string }\nfunc f(){ g(t => t.Name) }\n", []string{"any"}, "any"},
	}
	for _, tc := range cases {
		root := Parse(tc.src)
		found := false
		walk(root, func(n *Node) bool {
			if n.Kind != NLambda {
				return true
			}
			found = true
			var gotParam []string
			for _, t := range n.LambdaParamTypes {
				gotParam = append(gotParam, t)
			}
			if strings.Join(gotParam, ",") != strings.Join(tc.wantParam, ",") {
				t.Errorf("参数类型错: src=%q want=%v got=%v", tc.src, tc.wantParam, gotParam)
			}
			if n.LambdaResult != tc.wantRes {
				t.Errorf("返回类型错: %q want=%q got=%q", tc.src, tc.wantRes, n.LambdaResult)
			}
			// 推断结果必须与原始 TypeText 分离：显式标注不可被覆盖。
			// (x int) 的原始 TypeText 必须仍是 "int"。
			for _, lp := range n.LambdaParams {
				if lp.TypeText == "any" {
					t.Errorf("原始 TypeText 被推断结果污染: %q", tc.src)
				}
			}
			return false
		})
		if !found {
			t.Errorf("未找到 NLambda: %q", tc.src)
		}
	}
}

// TestEmitterLambdaParity 对拍 compiler（token 级忽略空白）：lambda 降级产物一致。
func TestEmitterLambdaParity(t *testing.T) {
	cases := []string{
		"package p\nfunc f(){ g(x => x + 1) }\n",
		"package p\nfunc f(){ g((x int) => x + 1) }\n",
		"package p\nfunc f(){ g((x int, y string) => x) }\n",
		"package p\nfunc f(){ g(() => 42) }\n",
		"package p\nfunc f(){ g(x => { return x }) }\n",
		"package p\nfunc f(){ g(x => println(x)) }\n",
		"package p\nfunc f(){ g(x => x > 0) }\n",
		"package p\nfunc f(){ g(x => len(x)) }\n",
		"package p\nfunc f(){ g(x => \"hi\" + x) }\n",
		"package p\nfunc g() {}\nfunc f(){ g2(() => g()) }\n",
		"package p\nfunc f(){ effect(() => println(1)) }\n",
		"package p\nfunc f(){ g((x, y) => x + y) }\n",
		"package p\nfunc f(){ g(() => true) }\n",
		"package p\nfunc f(){ g(x => !x) }\n",
		"package p\ntype T struct{ Name string }\nfunc f(){ g(t => t.Name) }\n",
	}
	for _, src := range cases {
		assertGoParity(t, src)
	}
}

// TestEmitterLambdaReadOnly 验证 lambda 降级不改树：Print(Parse(src))==src。
func TestEmitterLambdaReadOnly(t *testing.T) {
	for _, src := range []string{
		"package p\nfunc f(){ g(x => x + 1) }\n",
		"package p\nfunc f(){ g((x int, y string) => x) }\n",
		"package p\nfunc f(){ g(x => { return x }) }\n",
	} {
		root := Parse(src)
		_ = GenerateGoFromTree(root)
		if got := Print(root); got != src {
			t.Errorf("树被改动: src=%q print=%q", src, got)
		}
	}
}
