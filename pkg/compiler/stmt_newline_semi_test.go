package compiler

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// TestStmtNewlineSemicolon 锁定 Go 自动分号插入在 parseExpr 二元运算符循环中的处理。
//
// 回归 bug：parseExpr 跳过 trivia 观察二元运算符时无条件跨越换行，导致前一条
// 语句以 ')'/字面量/']' 等收尾后，下一行行首的一元 '*' 被误吞为二元乘号：
//
//	g()
//	*n++   → 被建成 g() * n++（binary），n++ 落到表达式位 → incdec-not-statement 误报
//
// Go 规范：行尾若是标识符/字面量/break|continue|fallthrough|return/++ -- ) ] }，
// 换行处自动插入分号，下一行开启新语句。修复后：
//   - 语句后行首的 *n++ 建成 NExprStmt→NIncDec(NUnary("*", n))，无诊断；
//   - 合法跨行二元表达式（运算符在行尾）不受影响；
//   - 所有场景 round-trip 无损。
func TestStmtNewlineSemicolon(t *testing.T) {
	cases := []struct {
		name, src string
	}{
		{"after-call", "package p\nfunc g(){}\nfunc f(n *int){\n\tg()\n\t*n++\n}\n"},
		{"after-assign", "package p\nfunc f(n *int, x int){\n\tx = 1\n\t*n++\n}\n"},
		{"after-ptr-assign", "package p\nfunc f(n *int, b []byte){\n\t*b = (*b)[:1]\n\t*n++\n}\n"},
		{"in-closure", "package p\nfunc f(n *int){\n\th := func() bool {\n\t\t*n++\n\t\treturn true\n\t}\n\t_ = h\n}\n"},
		// 合法跨行二元：运算符停在行尾，不应被误判为语句边界。
		{"crossline-plus", "package p\nfunc f(a, b int) int {\n\tx := a +\n\t\tb\n\treturn x\n}\n"},
		{"crossline-and", "package p\nfunc f(a, b bool) bool {\n\tx := a &&\n\t\tb\n\treturn x\n}\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := Parse(c.src)
			if got := Print(root); got != c.src {
				t.Errorf("round-trip 有损:\ngot  %q\nwant %q", got, c.src)
			}
			res, err := Compile("t.gx", c.src)
			if err != nil {
				t.Fatalf("Compile 失败: %v", err)
			}
			if got := countDiagCode(res.Diags, "incdec-not-statement"); got != 0 {
				t.Errorf("不应报 incdec-not-statement，实际 %d 条: %v\nAST:\n%s", got, res.Diags, dumpOpTree(root))
			}
			if got := countAnalDiagCode(res.Analysis, "incdec-not-statement"); got != 0 {
				t.Errorf("Analysis 不应报 incdec-not-statement，实际 %d 条", got)
			}
		})
	}
}

// TestDerefIncDecAfterCallIsUnary 确认 *n++ 在语句后行首时，'*' 是一元 NUnary，
// 而非二元乘号——直接锁定本次 bug 的 AST 结构根因。
func TestDerefIncDecAfterCallIsUnary(t *testing.T) {
	src := "package p\nfunc g(){}\nfunc f(n *int){\n\tg()\n\t*n++\n}\n"
	root := Parse(src)
	incs := allIncDec(root)
	if len(incs) != 1 {
		t.Fatalf("期望恰好 1 个 NIncDec，实际 %d:\n%s", len(incs), dumpOpTree(root))
	}
	opnd := incDecOperand(incs[0])
	if opnd == nil || opnd.Kind != NUnary || opnd.Name != "*" {
		t.Fatalf("*n++ 操作数应为 NUnary(\"*\")，got %s", dumpOpTree(opnd))
	}
	// NIncDec 的直接父节点必须是 NExprStmt，不能是 NBinary（否则说明被吞成 g() * n++）。
	if incs[0].Parent == nil || incs[0].Parent.Kind != NExprStmt {
		t.Errorf("NIncDec 父节点应为 NExprStmt，got %v", nodeKindOf(incs[0].Parent))
	}
	// 树中不应出现以 ++ 为操作数的二元乘号。
	walk(root, func(n *Node) bool {
		if n.Kind == NBinary && n.Name == "*" {
			for _, ch := range n.Children {
				if ch.Kind == NIncDec {
					t.Errorf("发现二元乘号吞并 ++: %s", dumpOpTree(n))
				}
			}
		}
		return true
	})
}

// TestLeftEndsStatement 直接覆盖辅助函数的分号触发 token 判定。
func TestLeftEndsStatement(t *testing.T) {
	mk := func(kind syntaxapi.Kind, text string) syntaxapi.Token {
		return syntaxapi.Token{Kind: kind, Text: text}
	}
	cases := []struct {
		name string
		toks []syntaxapi.Token
		want bool
	}{
		{"ident", []syntaxapi.Token{mk(syntaxapi.Ident, "g")}, true},
		{"close-paren", []syntaxapi.Token{mk(syntaxapi.Operator, ")")}, true},
		{"close-bracket", []syntaxapi.Token{mk(syntaxapi.Operator, "]")}, true},
		{"number", []syntaxapi.Token{mk(syntaxapi.Number, "1")}, true},
		{"incdec", []syntaxapi.Token{mk(syntaxapi.Operator, "++")}, true},
		{"return", []syntaxapi.Token{mk(syntaxapi.Ident, "return")}, true},
		{"plus-op", []syntaxapi.Token{mk(syntaxapi.Operator, "+")}, false},
		{"and-op", []syntaxapi.Token{mk(syntaxapi.Operator, "&&")}, false},
		{"trivia-skipped", []syntaxapi.Token{mk(syntaxapi.Ident, "g"), mk(syntaxapi.Space, " ")}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := leftEndsStatement(c.toks, len(c.toks)); got != c.want {
				t.Errorf("leftEndsStatement=%v, want %v", got, c.want)
			}
		})
	}
}
