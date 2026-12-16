package compiler

import "testing"

// TestSelectorAcrossTrivia 回归：Go 在 '.' 后不插入分号，因此字段名可以是
// 空格/注释/换行之后的下一个标识符。此前解析器只检查紧邻 token，遇到
// `v.\n Field` / `v. /*c*/ Field` 时 NSelector 缺失 field，emit 出非法的
// `v..`，导致真实 Go 代码（如 cmd/cgo test.go 的跨行 selector）改名 .gx 后
// 语法检查失败。
func TestSelectorAcrossTrivia(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "space-after-dot",
			src: `package p
type T struct{ X int }
func f(v T) int {
	return v. X
}
`,
		},
		{
			name: "newline-after-dot",
			src: `package p
type T struct{ X int }
func f(v T) int {
	return v.
		X
}
`,
		},
		{
			name: "block-comment-after-dot",
			src: `package p
type T struct{ X int }
func f(v T) int {
	return v. /* c */ X
}
`,
		},
		{
			name: "line-comment-after-dot",
			src: `package p
type T struct{ X int }
func f(v T) int {
	return v. // c
		X
}
`,
		},
		{
			name: "chained-selector",
			src: `package p
type Inner struct{ Y int }
type Outer struct{ In Inner }
func f(o Outer) int {
	return o.
		In.
		Y
}
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := Parse(tc.src)
			if got := Print(root); got != tc.src {
				t.Fatalf("Print(Parse(src)) != src:\ngot  %q\nwant %q", got, tc.src)
			}

			// 每个 NSelector 必须投影出非空 Field，否则 emit 会产出残缺代码。
			walk(root, func(n *Node) bool {
				if n.Kind == NSelector {
					v := n.View.(*SelectorView)
					if v == nil || v.Field == nil {
						t.Errorf("NSelector 缺少 Field，节点文本=%q", Print(n))
					}
				}
				return true
			})

			res := GenerateGoResult(root)
			if err := res.Validate(); err != nil {
				t.Fatalf("生成 Go 非法: %v\n生成源码:\n%s", err, res.GoSource)
			}
		})
	}
}

// TestTypeAssertAcrossTrivia 回归：类型断言 x.(T) 的 '.' 与 '(' 之间允许 trivia。
func TestTypeAssertAcrossTrivia(t *testing.T) {
	src := `package p
func f(x any) int {
	return x. (int)
}
`
	root := Parse(src)
	if got := Print(root); got != src {
		t.Fatalf("Print(Parse(src)) != src:\ngot  %q\nwant %q", got, src)
	}
	res := GenerateGoResult(root)
	if err := res.Validate(); err != nil {
		t.Fatalf("生成 Go 非法: %v\n生成源码:\n%s", err, res.GoSource)
	}
}
