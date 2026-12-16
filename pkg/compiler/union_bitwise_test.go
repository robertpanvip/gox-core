package compiler

import (
	"strings"
	"testing"
)

// TestUnionNotConfusedWithBitwise 验证值表达式中的位或 '|' 不被误判为 union 类型。
// fasthttp/swar.go 的 SWAR 位运算 `((q-low)&^q|(s-low)&^s)&high != 0` 曾因
// parseParenGroup 把 `q|(s-low)` 当 union 生成 `any`，产出非法 Go。
func TestUnionNotConfusedWithBitwise(t *testing.T) {
	cases := []struct{ name, expr string }{
		{"swar-two", "((q-lo)&^q|(s-lo)&^s)&hi != 0"},
		{"swar-three", "((q-lo)&^q|(s-lo)&^s|(b-lo)&^b)&hi != 0"},
		{"func-call-operand", "((w-repeatByte(0x20))&^w|(x-lo)&^x)&hi != 0"},
		{"bare-or", "a | b"},
		{"paren-or", "(a | b) & c"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := "package p\nconst lo, hi uint64 = 1, 2\nfunc f(q, s, b, w, x, a, c uint64) bool {\n  return " + tc.expr + "\n}\n"
			root := Parse(src)
			if got := Print(root); got != src {
				t.Fatalf("round-trip 有损:\n got=%q\nwant=%q", got, src)
			}
			got := GenerateGoFromTree(root)
			if strings.Contains(got, "any") {
				t.Errorf("位或被误判 union(生成 any):\n%s", got)
			}
			if !strings.Contains(got, "|") {
				t.Errorf("位或丢失:\n%s", got)
			}
		})
	}
}

// TestUnionGuardStillWorks 验证修复未破坏真正的 union guard 参数 `x int|string`。
func TestUnionGuardStillWorks(t *testing.T) {
	src := "package p\nfunc f(x int|string) any { return x }\n"
	root := Parse(src)
	if got := Print(root); got != src {
		t.Fatalf("round-trip 有损:\n got=%q\nwant=%q", got, src)
	}
	got := GenerateGoFromTree(root)
	if !strings.Contains(got, "switch x.(type)") {
		t.Errorf("union guard 守卫缺失:\n%s", got)
	}
}
