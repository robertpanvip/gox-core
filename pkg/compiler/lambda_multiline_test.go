package compiler

import (
	"strings"
	"testing"
)

// collapseWS 把任意空白（含换行/tab）压成单个空格，便于对跨行产物做稳定断言。
func collapseWS(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// TestLambdaMultilineArrowNewline 保护既有能力：箭头后换行、body 在下一行，
// 类型推断照常工作。
func TestLambdaMultilineArrowNewline(t *testing.T) {
	src := `package main
func main() {
	f := x =>
		x + 1
	println(f(2))
}
`
	got := compileOK(t, "lambdamulti_arrow.gx", src)
	containsAll(t, collapseWS(got), collapseWS(`func(x int) int {return x + 1}`))
}

// TestLambdaMultilineExprContinuation 核心场景：表达式中间跨行（运算符后换行）。
// 之前 lambdaBodyEnd 在顶层换行处截断，body 只剩 `x +`，生成非法 Go。
func TestLambdaMultilineExprContinuation(t *testing.T) {
	src := `package main
func main() {
	f := x => x +
		1
	println(f(2))
}
`
	got := compileOK(t, "lambdamulti_cont.gx", src)
	containsAll(t, collapseWS(got), collapseWS(`func(x int) int {return x + 1}`))
	if strings.Contains(got, "func(x any) any") {
		t.Fatalf("跨行表达式不应降级 any:\n%s", got)
	}
}

// TestLambdaMultilineParenExpr 括号包裹的跨行表达式：剥括号后按算术推断，
// 不再因顶层运算符深度 >0 而降级 any。
func TestLambdaMultilineParenExpr(t *testing.T) {
	src := `package main
func main() {
	f := x => (x +
		1)
	println(f(2))
}
`
	got := compileOK(t, "lambdamulti_paren.gx", src)
	containsAll(t, collapseWS(got), collapseWS(`func(x int) int {return (x + 1)}`))
}

// TestLambdaMultilineCommentContinuation 续行中间夹行注释：`x + // ...` 后换行
// 仍是同一表达式，注释不能截断 body。
func TestLambdaMultilineCommentContinuation(t *testing.T) {
	src := `package main
func main() {
	f := x => x + // add one
		1
	println(f(2))
}
`
	got := compileOK(t, "lambdamulti_comment.gx", src)
	// 注释保留在 body 内，续行的 1 也在 body 内（未被截断成孤儿 token）。
	containsAll(t, collapseWS(got), collapseWS(`func(x int) int {return x + // add one 1}`))
}

// TestLambdaMultilineAsCallArg 多行 lambda 作为集合回调实参：body 末尾的排版
// 换行不能留在生成的 `}` 与宿主 `)` 之间（否则 missing ',' before newline）。
func TestLambdaMultilineAsCallArg(t *testing.T) {
	src := `package main
func main() {
	xs := []int{1, 2, 3}
	ys := xs.map(x =>
		x * 2
	)
	println(ys)
}
`
	got := compileOK(t, "lambdamulti_arg.gx", src)
	containsAll(t, collapseWS(got), collapseWS(`xs.Map(func(x int) int {return x * 2})`))
}

// TestLambdaMultilineBlockBody 多行花括号块 body 保持 void 语义，不包裹 return。
func TestLambdaMultilineBlockBody(t *testing.T) {
	src := `package main
func main() {
	f := x => {
		y := x + 1
		println(y)
	}
	f(2)
}
`
	got := compileOK(t, "lambdamulti_block.gx", src)
	containsAll(t, got, `func(x int) {`)
	if strings.Contains(got, "return y") {
		t.Fatalf("块 body 不应包裹 return:\n%s", got)
	}
}
