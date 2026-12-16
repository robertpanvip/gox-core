package compiler

import "testing"

// TestRecvChanReturnType 锁定函数返回类型为 receive-only channel（<-chan T）时的解析。
//
// 回归 bug：isTypeStart 此前只认 Ident/[/*，导致
//
//	func (g *Group) DoChan(...) <-chan Result { ... }
//
// 的返回类型未被解析，函数体 '{' 及之后全部散成顶层叶子，体内 c.dups++ 变成
// 游离 ++ 触发 incdec-not-statement 误报（singleflight DoChan）。
func TestRecvChanReturnType(t *testing.T) {
	src := `package p

type Result struct{ v any }

type Group struct{ dups int }

func (g *Group) DoChan(key string, fn func() (any, error)) <-chan Result {
	ch := make(chan Result, 1)
	g.dups++
	return ch
}
`
	root := Parse(src)
	if got := Print(root); got != src {
		t.Errorf("round-trip 有损:\ngot  %q\nwant %q", got, src)
	}
	res, err := Compile("t.gx", src)
	if err != nil {
		t.Fatalf("Compile 失败: %v", err)
	}
	if got := countDiagCode(res.Diags, "incdec-not-statement"); got != 0 {
		t.Errorf("不应报 incdec-not-statement，实际 %d 条: %v\nAST:\n%s", got, res.Diags, dumpOpTree(root))
	}
	// 生成的 Go 必须是合法的：返回类型未被解析时函数体会散成顶层叶子，go/parser 会报错。
	if err := res.Validate(); err != nil {
		t.Errorf("生成 Go 非法（函数体可能被拆散）: %v", err)
	}
}
