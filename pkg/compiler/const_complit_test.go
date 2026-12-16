package compiler

import "testing"

// TestConstValueCompositeLit 锁定 const 值含复合字面量/嵌套括号时的解析边界。
//
// 回归 bug：parseConst 单行分支逐叶处理，遇任意 '}' 即停。`const n = len(B{}.arr)`
// 在 B{ 之后即终止，B 的 '}' 被 parseBlock 误当函数体闭合，后续 `.arr)` 及
// `for i++` 全部散落到文件顶层，游离 ++ 触发 incdec-not-statement（括号表达式）。
// 修复：按 ()[]{} 深度跟踪，只在深度 0 的 '}'/换行处结束声明。
func TestConstValueCompositeLit(t *testing.T) {
	cases := []struct{ name, src string }{
		{"selector-after-lit", `package p
type B struct{ arr [16]int }
func f() {
	const nsub = len(B{}.arr)
	n := 0
	for i := 0; i < n; i++ {
		_ = i
	}
	_ = nsub
}
`},
		{"cast-and-lit", `package p
type B struct{ arr [16]int }
func f() {
	const nsub = uintptr(len(B{}.arr))
	n := 0
	for i := 0; i < n; i++ {
		_ = i
	}
	_ = nsub
}
`},
		{"grouped-with-call", `package p
func g() int { return 1 }
func f() {
	const (
		a = g()
		b = len([]int{1, 2})
	)
	n := 0
	for i := 0; i < n; i++ {
		_ = i
	}
	_, _ = a, b
}
`},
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
			if err := res.Validate(); err != nil {
				t.Errorf("生成 Go 非法: %v", err)
			}
		})
	}
}

// TestConstLitKeepsTrailingFor 确认 const 复合字面量后紧跟的 for 循环被正确建成
// 函数体内的 NFor（未被散落到顶层）。
func TestConstLitKeepsTrailingFor(t *testing.T) {
	src := `package p
type B struct{ arr [16]int }
func f() {
	const n = len(B{}.arr)
	for i := 0; i < n; i++ {
		_ = i
	}
}
`
	root := Parse(src)
	fors := 0
	walk(root, func(n *Node) bool {
		if n.Kind == NFor {
			fors++
		}
		return true
	})
	if fors != 1 {
		t.Errorf("期望 1 个 NFor，got %d\nAST:\n%s", fors, dumpOpTree(root))
	}
}
