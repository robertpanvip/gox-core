package compiler

import (
	goparser "go/parser"
	"go/token"
	"strings"
	"testing"
)

// TestFuncSignatureAsTypeDoesNotSwallowRest 回归：`func(params) results` 作为类型
// 出现在 make([]func() T, n) 等上下文时，parseFuncLit 曾逐叶吞结果到下一个 '{'，
// 把 ',' 之后的实参和后续语句的 '{' 误当自己的 body，导致块不闭合、吞掉整个文件。
// 典型受害：widgets/nav.gx 的 Tabs 内 `builders := make([]func() *scene.Instance, len(panels))`
// 吞掉后面所有声明，使 Segmented 的 `pub` 与 `width?={}` 原样残留成非法 Go。
func TestFuncSignatureAsTypeDoesNotSwallowRest(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "make slice of func type (pointer result)",
			src: "package p\n" +
				"func f() {\n" +
				"  builders := make([]func() *scene.Instance, len(panels))\n" +
				"  _ = builders\n" +
				"}\n" +
				"pub func g() {}\n",
		},
		{
			name: "make slice of func type (ident result)",
			src: "package p\n" +
				"func f() {\n" +
				"  xs := make([]func() any, 2)\n" +
				"  _ = xs\n" +
				"}\n" +
				"func g() {}\n",
		},
		{
			name: "func type followed by block statement",
			src: "package p\n" +
				"func f() {\n" +
				"  cbs := make([]func() int, 1)\n" +
				"  for i := range cbs {\n" +
				"    _ = i\n" +
				"  }\n" +
				"}\n" +
				"func g() {}\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// 1. 建树期：后续顶层 func 必须仍是顶层节点，没被吞进 f 的 block。
			root := Parse(tc.src)
			topFuncs := 0
			for _, ch := range root.Children {
				if ch.Kind == NFunc {
					topFuncs++
				}
			}
			if topFuncs != 2 {
				t.Errorf("顶层 func 数=%d, want 2（后续声明被吞）\nAST=%s", topFuncs, dumpTree(root))
			}

			// 2. 降级产物与 compiler 对拍（忽略空白/注释）。
			assertGoParity(t, tc.src)

			// 3. 产物是合法 Go（原 bug 下 pub/JSX 原样残留会在此暴露）。
			got := GenerateGoFromTree(root)
			if _, err := goparser.ParseFile(token.NewFileSet(), "in.gx", got, goparser.AllErrors); err != nil {
				t.Errorf("产物非合法 Go: %v\n got=%q", err, got)
			}
		})
	}
}

// dumpTree 输出精简 AST（仅 kind + 短 token），用于失败诊断。
func dumpTree(n *Node) string {
	var b strings.Builder
	var walk func(*Node, int)
	walk = func(x *Node, d int) {
		if x == nil {
			return
		}
		for i := 0; i < d; i++ {
			b.WriteString("  ")
		}
		b.WriteString(x.Kind.String())
		if len(x.Children) == 0 && len(x.Tok.Text) < 20 {
			b.WriteString(" ")
			b.WriteString(x.Tok.Text)
		}
		b.WriteByte('\n')
		for _, c := range x.Children {
			walk(c, d+1)
		}
	}
	walk(n, 0)
	return b.String()
}
