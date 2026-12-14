package compiler

// ast_invariant_test.go —— AST 建树专项第二轮：结构不变量与 Fuzz。
//
// 不变量（沿主树 Children 遍历；LambdaBodyExpr/Block 第三轮起已在 Children 中，
// 共同参与检查；JsxInfo 仍是单 token 旁挂结构化视图，不在 Children）：
//   I1 每个节点的 Children.Parent == 自己；
//   I2 Children 按源码顺序（From 单调不减）；
//   I3 叶节点 From+1 == To 且 Tok 有效（From 在 token 区间内）；
//   I4 父 From <= 子 From，父 To >= 子 To（区间包含）；
//   I5 根 From >= 0。
//
// 旁挂子树是"独立语法树、共享 token 引用"，不计入主树的"token 恰好消费一次"约束，
// 由单独测试验证其 Parent 与 token 来源（第二轮不强行统一，留给第三轮 Lambda 重构）。
import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// forInvariantCases 是 AST 第五轮结构化（CompositeLit/Case/ForHeader）后补充的
// 合法语料，用于 I1-I5 严格不变量回归：确保结构化子树仍满足 Parent/区间包含。
var forInvariantCases = []string{
	"package p\nfunc f(){ for i, j := 0, 1; i < j; i, j = i+1, j-1 {} }\n",
	"package p\nfunc f(xs []int){ for _, v := range []int{1,2,3} { println(v) } }\n",
	"package p\nfunc f(){ for x := make([]int, 0); len(x) < 10; x = append(x, 1) {} }\n",
	"package p\nfunc f(){ switch x { case 1, 2: g(); case a+b: h(); default: k() } }\n",
}

// assertASTInvariant 对主树执行 I1-I5，返回首个违规描述（空串表示通过）。
func assertASTInvariant(root *Node, tokenCount int) string {
	if root == nil {
		return "root 为 nil"
	}
	var bad string
	walk(root, func(n *Node) bool {
		if bad != "" {
			return false
		}
		if n.From < 0 || n.To < n.From {
			bad = "I5/I3 区间非法: From=" + itoa(n.From) + " To=" + itoa(n.To) + " " + n.Kind.String()
			return false
		}
		prevFrom := -1
		for _, c := range n.Children {
			if c.Parent != n {
				bad = "I1 Parent 错误: " + c.Kind.String()
				return false
			}
			if c.From < prevFrom {
				bad = "I2 Children 非源码顺序: " + n.Kind.String()
				return false
			}
			prevFrom = c.From
			if c.From < n.From || c.To > n.To {
				bad = "I4 父区间未包含子: parent=" + n.Kind.String() + " child=" + c.Kind.String()
				return false
			}
			if len(c.Children) == 0 { // 叶
				if c.To != c.From+1 {
					bad = "I3 叶区间非单 token: " + c.Kind.String()
					return false
				}
				if c.From < 0 || (tokenCount > 0 && c.From >= tokenCount) {
					bad = "I3 叶 token 越界: idx=" + itoa(c.From)
					return false
				}
			}
		}
		return true
	})
	return bad
}

func TestASTInvariantBasic(t *testing.T) {
	sources := []string{
		"package p\n",
		"package p\nfunc f(){ a := 1+2 }\n",
		"package p\nfunc f(){ a := x | y; b := ^x; c &= 1 }\n",
		"package p\ntype T struct { A int; B string }\nfunc f(){ t := T{A:1}; _ = t }\n",
		"package p\nfunc f(){ if x { g() } else { h() }; for i:=0;i<3;i++{} }\n",
		"package p\nfunc f(){ g := (x) => x+1; _ = g }\n",
		"package p\ntype Box[T any] struct{ V T }\nfunc f(){ var b Box[int]; _ = b.V }\n",
		"package p\nfunc f(){ switch x { case 1: a(); default: b() } }\n",
	}
	sources = append(sources, forInvariantCases...)
	for i, src := range sources {
		toks := syntaxapi.New(src).AllTokens()
		root := Parse(src)
		if bad := assertASTInvariant(root, len(toks)); bad != "" {
			t.Fatalf("源码 #%d 违反 AST 不变量: %s\n源码: %q", i, bad, src)
		}
	}
}

func FuzzParser(f *testing.F) {
	// 种子语料：覆盖嵌套/不完整/深层结构/随机运算符。
	seeds := []string{
		"package p\nfunc f(){ a := 1+2 }\n",
		"package p\nfunc f(){ a := ((1+2)*3) }\n",
		"package p\nfunc f(){ a := x | y &^ z << 2 }\n",
		"package p\nfunc f(){ t := T{A:1, B:g()+1} }\n",
		"package p\ntype Box[T any] struct{ V T }\n",
		"package p\nfunc f(){ if x { }\n",        // 不完整
		"package p\nfunc f(){ s := \"unclosed\n", // 不闭合字符串
		"package p\nfunc f(){ a := }\n",          // 不完整表达式
		"package p\n",
		"",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		toks := syntaxapi.New(src).AllTokens()
		root := Parse(src)
		if root == nil {
			t.Fatal("Parse 返回 nil")
		}
		// Fuzz 聚焦健壮性四类：不 panic、不死循环、不越界、不吞后续声明。
		// 健壮性不变量：所有节点 From/To 非负且不越界（防 token 下标越界）。
		// 注意：畸形输入下 parser 用零值空 NPunct 作"缺失操作数"占位（见
		// ast_parser_expr.go parsePrimary 的 atEnd 分支），区间严格包含不变量
		// I2/I4 在畸形输入下不保证成立——该边界属第四轮"错误恢复增强"，此处
		// 只断言健壮性；合法源码的严格不变量由 TestASTInvariantBasic 覆盖。
		bad := assertRobustness(root, len(toks))
		if bad != "" {
			t.Fatalf("违反健壮性不变量: %s\n源码: %q", bad, src)
		}
		// Print 必须能终止且不 panic。
		_ = Print(root)
	})
}

// assertRobustness 检查 Fuzz 关心的健壮性边界（不依赖区间严格性）：
// 所有节点 From/To 非负，且 From/To 不越过 token 总数（防越界索引）。
func assertRobustness(root *Node, tokenCount int) string {
	var bad string
	walk(root, func(n *Node) bool {
		if bad != "" {
			return false
		}
		if n.From < 0 || n.To < 0 {
			bad = "负区间: From=" + itoa(n.From) + " To=" + itoa(n.To)
			return false
		}
		if tokenCount > 0 && (n.From > tokenCount || n.To > tokenCount) {
			bad = "token 下标越界: From=" + itoa(n.From) + " To=" + itoa(n.To) + " count=" + itoa(tokenCount)
			return false
		}
		return true
	})
	return bad
}
