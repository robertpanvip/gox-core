package compiler

import (
	"strings"
	"testing"
)

// E3 对拍：树驱动改写 rewriteSignalsByTree 必须与 E1 的 rewriteSignals 字节一致。
// 覆盖 sig 声明（有/无初值）、读、写、复合、自增、遮蔽、selector、字段键、
// 右值嵌套读、Signal.xxx 手写包名等形态。

func parityRewrite(t *testing.T, src string) {
	t.Helper()
	toks := New(src).AllTokens()
	b := Bind(toks)
	ast := ParseSignalExprs(toks, b)
	if !ast.HasSignal() {
		return // 无 sig 的源码两条路径都直通，无需对拍
	}
	gotTree := rewriteSignalsByTree(toks, ast, b)
	gotLegacy := rewriteSignals(toks, ast, b)

	var sbTree, sbLegacy strings.Builder
	for _, tk := range gotTree {
		if !tk.Skip {
			sbTree.WriteString(tk.Text)
		}
	}
	for _, tk := range gotLegacy {
		if !tk.Skip {
			sbLegacy.WriteString(tk.Text)
		}
	}
	if sbTree.String() != sbLegacy.String() {
		t.Errorf("树驱动改写与 E1 不一致\n--- tree ---\n%s\n--- legacy ---\n%s",
			sbTree.String(), sbLegacy.String())
	}
}

func TestExprTreeRewriteParity(t *testing.T) {
	cases := []string{
		// 基本声明 + 读
		`package main
sig count = 0
func main() { println(count) }
`,
		// 无初值声明
		`package main
sig total
sig name = "x"
func main() {}
`,
		// 写 / 复合 / 自增自减
		`package main
sig count = 0
func main() {
    count = 5
    count += 2
    count -= 1
    count *= 3
    count++
    count--
}
`,
		// 右值嵌套读
		`package main
sig a = 1
sig b = 2
func main() {
    a = b + a
    b = a * 2
}
`,
		// 遮蔽：参数 / 局部变量
		`package main
sig count = 0
func f(count int) int { return count + 1 }
func main() {
    println(count)
    {
        count := 9
        println(count)
    }
}
`,
		// selector / 字段键 / map 键 / case
		`package main
sig n = 1
type S struct{ n int }
func main() {
    s := S{n: 2}
    _ = s.n
    m := map[int]int{n: 3}
    switch n { case n: println(n) }
}
`,
		// 手写 Signal 包名（should be marked IsGen）
		`package main
sig x = Signal.New(0)
func main() { println(x) }
`,
		// computed 派生
		`package main
sig count = 0
func main() {
    let doubled = Signal.computed(() => count * 2)
    println(doubled)
}
`,
		// 多 sig + 交错
		`package main
sig a = 1
sig b = 2
sig c = 3
func main() {
    a = b
    b = c
    c = a + b
    println(a, b, c)
}
`,
	}
	for i, src := range cases {
		t.Run(strings.TrimSpace(src[:40])+"#"+string(rune('A'+i)), func(t *testing.T) {
			parityRewrite(t, src)
		})
	}
}
