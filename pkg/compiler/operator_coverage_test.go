package compiler

// operator_coverage_test.go —— AST 建树专项第一轮：运算符覆盖缺口回归。
//
// 此前 binaryPrec/isUnaryOp/isAssignOp 三处独立维护且不完整：位运算符
// | ^ & &^ << >>、一元 ^、复合赋值 &= |= ^= <<= >>= &^= 均未进入 Pratt 解析，
// 导致 `a := x | y` 被拆成 `a := x` + 散落的 `| y`，下游拿不到完整表达式子树。
//
// 本测试按运算符枚举，断言：
//   - 生成完整的 NBinary/NUnary/NAssign 节点；
//   - 视图投影的 Op 文本正确、左右操作数非空（防止"token 挂进树但结构错"的假绿）；
//   - Print(Parse(src)) == src 无损仍成立。
import (
	"strings"
	"testing"
)

// findViewNodes 收集子树中 kind 匹配且视图 Op 文本等于 wantOp 的节点数。
// 同时校验视图的操作数结构完整（binary 需 Left/Right，unary 操作数在 Children）。
func countBinaryOp(root *Node, wantOp string) int {
	n := 0
	walk(root, func(x *Node) bool {
		if x.Kind != NBinary {
			return true
		}
		if v, ok := x.View.(*BinaryView); ok && v.Op != nil && v.Op.Text() == wantOp && v.Left != nil && v.Right != nil {
			n++
		}
		return true
	})
	return n
}

func countUnaryOp(root *Node, wantOp string) int {
	n := 0
	walk(root, func(x *Node) bool {
		if x.Kind != NUnary {
			return true
		}
		if x.Name == wantOp && len(x.Children) >= 1 {
			n++
		}
		return true
	})
	return n
}

func countAssignOp(root *Node, wantOp string) int {
	n := 0
	walk(root, func(x *Node) bool {
		if x.Kind != NAssign {
			return true
		}
		if v, ok := x.View.(*AssignView); ok && v.Op != nil && v.Op.Text() == wantOp && len(v.LHS) > 0 && len(v.RHS) > 0 {
			n++
		}
		return true
	})
	return n
}

func TestBinaryBitwiseOperatorsBuildTree(t *testing.T) {
	// 每个运算符：期望在树中出现至少一次完整 NBinary(op)。
	cases := []struct {
		op  string
		src string
	}{
		{"|", "package p\nfunc f(){ a := x | y; _ = a }\n"},
		{"^", "package p\nfunc f(){ a := x ^ y; _ = a }\n"},
		{"&", "package p\nfunc f(){ a := x & y; _ = a }\n"},
		{"&^", "package p\nfunc f(){ a := x &^ y; _ = a }\n"},
		{"<<", "package p\nfunc f(){ a := x << y; _ = a }\n"},
		{">>", "package p\nfunc f(){ a := x >> y; _ = a }\n"},
	}
	for _, c := range cases {
		t.Run(c.op, func(t *testing.T) {
			root := Parse(c.src)
			if got := countBinaryOp(root, c.op); got < 1 {
				t.Fatalf("运算符 %q 应生成完整 NBinary（含左右操作数）, 得到 %d\nAST: %s", c.op, got, dumpOpTree(root))
			}
			if out := Print(root); out != c.src {
				t.Fatalf("无损打印失败:\n got %q\nwant %q", out, c.src)
			}
		})
	}
}

func TestUnaryBitwiseNotBuildTree(t *testing.T) {
	const src = "package p\nfunc f(){ a := ^x; _ = a }\n"
	root := Parse(src)
	if got := countUnaryOp(root, "^"); got < 1 {
		t.Fatalf("一元 ^ 应生成完整 NUnary, 得到 %d\nAST: %s", got, dumpOpTree(root))
	}
	if out := Print(root); out != src {
		t.Fatalf("无损打印失败:\n got %q\nwant %q", out, src)
	}
}

func TestCompoundAssignOperatorsBuildTree(t *testing.T) {
	cases := []struct {
		op  string
		src string
	}{
		{"&=", "package p\nfunc f(){ a &= 1 }\n"},
		{"|=", "package p\nfunc f(){ a |= 1 }\n"},
		{"^=", "package p\nfunc f(){ a ^= 1 }\n"},
		{"<<=", "package p\nfunc f(){ a <<= 1 }\n"},
		{">>=", "package p\nfunc f(){ a >>= 1 }\n"},
		{"&^=", "package p\nfunc f(){ a &^= 1 }\n"},
	}
	for _, c := range cases {
		t.Run(c.op, func(t *testing.T) {
			root := Parse(c.src)
			if got := countAssignOp(root, c.op); got < 1 {
				t.Fatalf("复合赋值 %q 应生成完整 NAssign（含左右操作数）, 得到 %d\nAST: %s", c.op, got, dumpOpTree(root))
			}
			if out := Print(root); out != c.src {
				t.Fatalf("无损打印失败:\n got %q\nwant %q", out, c.src)
			}
		})
	}
}

// dumpOpTree 以缩进文本输出树结构，便于失败定位。
func dumpOpTree(root *Node) string {
	var sb strings.Builder
	var rec func(*Node, int)
	rec = func(n *Node, d int) {
		sb.WriteString(strings.Repeat("  ", d))
		sb.WriteString(n.Kind.String())
		if n.Name != "" {
			sb.WriteString("(" + n.Name + ")")
		}
		sb.WriteString("\n")
		for _, c := range n.Children {
			rec(c, d+1)
		}
	}
	rec(root, 0)
	return sb.String()
}
