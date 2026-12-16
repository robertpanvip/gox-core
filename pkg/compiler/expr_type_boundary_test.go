package compiler

import (
	"strings"
	"testing"
)

// TestBitOrInParenNotUnion 回归：括号内索引取值后的 '|' 是位或运算符，
// 不是 union 类型分隔符。此前 arg1[0] 被当数组类型原子、'|' 被当 union，
// 生成 `any` 而非位或（cmd/link/internal/ld/dwarf.go 等真实代码踩中）。
func TestBitOrInParenNotUnion(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "nested-bitor",
			src: `package p
func f(arg1 [4]uint64) uint64 {
	x1 := (arg1[0] | (arg1[1] | (arg1[2] | arg1[3])))
	return x1
}
`,
		},
		{
			name: "index-bitor-ident",
			src: `package p
func f(xs []int, i int) int {
	return xs[i] | xs[i+1]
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
			res := GenerateGoResult(root)
			// 位或必须保留为 '|'，不能被替换成 union 的 `any`。
			if !strings.Contains(res.GoSource, "|") || strings.Contains(res.GoSource, "any") {
				t.Fatalf("位或被误当 union（应保留 '|'），生成源码:\n%s", res.GoSource)
			}
			if err := res.Validate(); err != nil {
				t.Fatalf("生成 Go 非法: %v\n生成源码:\n%s", err, res.GoSource)
			}
		})
	}
}

// TestMultilineAnonymousInterfaceType 回归：interface/struct 关键字与 '{' 之间
// 允许空格/换行（关键字后不插分号）。此前只认紧邻 '{'，导致 `*(*interface {\n M()\n})(v)`
// 的类型体丢失、'{' 被当调用实参，生成非法 Go（reflect/value.go 等踩中）。
func TestMultilineAnonymousInterfaceType(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "interface-space",
			src: `package p
func f(v any) any {
	return (*(*interface { M() })(v))
}
`,
		},
		{
			name: "interface-multiline",
			src: `package p
func f(v any) any {
	return (*(*interface {
		M()
	})(v))
}
`,
		},
		{
			name: "struct-multiline",
			src: `package p
func f(v any) any {
	return (*(*struct {
		X int
	})(v))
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
			res := GenerateGoResult(root)
			if err := res.Validate(); err != nil {
				t.Fatalf("生成 Go 非法: %v\n生成源码:\n%s", err, res.GoSource)
			}
		})
	}
}
