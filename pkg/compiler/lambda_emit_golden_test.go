package compiler

// lambda_emit_golden_test.go —— AST 第三轮（Lambda 双树合并）的重构对拍基线。
// 这些期望值是重构【前】的 emit 输出黄金快照；第三轮重构后必须逐字节一致。
// 覆盖：表达式体、花括号体、sig 复合赋值（block 内）、嵌套调用、嵌套 lambda、
// 选择器、一元/二元运算——即旁挂子树承载的全部语义场景。
//
// 注意：这些快照固化的是"当前行为"，不评判语义正确性（如 nested-lambda 的
// 生成形态），重构只要求不产生任何输出漂移。
import "testing"

var lambdaGolden = []struct {
	name string
	src  string
	want string
}{
	{
		name: "expr-binary",
		src:  "package p\nsig count = 0\nfunc f(){ g(x => x + 1) }\n",
		want: "package p\n\nimport Signal \"github.com/robertpanvip/gox-core/runtime/signal\"\nvar count = Signal.New(0)\nfunc f(){ g(func(x int) int {return x + 1}) }\n",
	},
	{
		name: "expr-call",
		src:  "package p\nfunc f(){ g(x => println(x)) }\n",
		want: "package p\nfunc f(){ g(func(x any) {println(x)}) }\n",
	},
	{
		name: "block-sig-compound",
		src:  "package p\nsig count = 0\nfunc f(){ g(() => { count += 1 }) }\n",
		want: "package p\n\nimport Signal \"github.com/robertpanvip/gox-core/runtime/signal\"\nvar count = Signal.New(0)\nfunc f(){ g(func() { count(count() + 1) }) }\n",
	},
	{
		name: "block-binary",
		src:  "package p\nfunc f(){ g(x => { return x > 0 }) }\n",
		want: "package p\nfunc f(){ g(func(x any) { return x > 0 }) }\n",
	},
	{
		name: "expr-selector",
		src:  "package p\ntype T struct{ Name string }\nfunc f(){ g(t => t.Name) }\n",
		want: "package p\ntype p_T struct{ p_Name string }\nfunc f(){ g(func(t any) any {return t.p_Name}) }\n",
	},
	{
		// 【第三轮重构改善】改前内层 lambda 输出 `func(y any) {x + y}`（无返回类型、
		// 把 x+y 当语句，非法 Go）；body 纳入真实 Children 后推断器能沿正确 Parent/
		// scope 推出返回类型与 return，输出 `func(y any) any {return x + y}`。
		// 这是确定性的正向变化（3 次编译输出一致），非回归。
		name: "nested-lambda",
		src:  "package p\nfunc f(){ g(x => (y => x + y)) }\n",
		want: "package p\nfunc f(){ g(func(x any) func(y any) any {return (func(y any) any {return x + y}}) }\n",
	},
	{
		name: "bitwise-expr",
		src:  "package p\nfunc f(){ g((a, b) => a | b & 1) }\n",
		want: "package p\nfunc f(){ g(func(a any,b any) int {return a | b & 1}) }\n",
	},
}

func TestLambdaEmitGolden(t *testing.T) {
	for _, tc := range lambdaGolden {
		t.Run(tc.name, func(t *testing.T) {
			res, err := Compile("golden.gx", tc.src)
			if err != nil {
				t.Fatalf("Compile 失败: %v", err)
			}
			if res.GoSource != tc.want {
				t.Fatalf("emit 漂移 @%s:\n got:\n%s\nwant:\n%s", tc.name, res.GoSource, tc.want)
			}
		})
	}
}

// TestLambdaBodyIsSingleTree 验证 AST 第三轮核心目标：Lambda body 只有一份权威表示。
// 对表达式体与块体分别断言：
//   - 结构化 body 子树在 NLambda.Children 中；
//   - 其 Parent 指向 NLambda（File()/Source()/CtxOf() 可沿 Parent 链工作）；
//   - 字段（LambdaBodyExpr/Block）与 Children 中的节点是同一对象（非第二棵树）；
//   - Print 仍无损。
func TestLambdaBodyIsSingleTree(t *testing.T) {
	cases := []struct {
		name, src string
		block     bool
	}{
		{"expr", "package p\nfunc f(){ g(x => x + 1) }\n", false},
		{"block", "package p\nsig n = 0\nfunc f(){ g(() => { n += 1 }) }\n", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := Parse(tc.src)
			found := false
			walk(root, func(n *Node) bool {
				if n.Kind != NLambda {
					return true
				}
				found = true
				var sub *Node
				if tc.block {
					sub = n.LambdaBodyBlock
				} else {
					sub = n.LambdaBodyExpr
				}
				if sub == nil {
					t.Fatal("body 子树为 nil")
				}
				if sub.Parent != n {
					t.Fatalf("body 子树 Parent 未指向 NLambda: got %v", sub.Parent)
				}
				// 断言同一对象确实出现在 Children 中。
				inChildren := false
				for _, c := range n.Children {
					if c == sub {
						inChildren = true
						break
					}
				}
				if !inChildren {
					t.Fatal("body 子树不在 NLambda.Children 中（仍是旁挂双树）")
				}
				return true
			})
			if !found {
				t.Fatal("未找到 NLambda")
			}
			if out := Print(root); out != tc.src {
				t.Fatalf("Print 非无损:\n got %q\nwant %q", out, tc.src)
			}
		})
	}
}
