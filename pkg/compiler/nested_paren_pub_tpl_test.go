package compiler

import (
	"strings"
	"testing"
)

// genOK 编译源码为 Go，断言无诊断且生成 Go 非空。
func genOK(t *testing.T, src string) string {
	t.Helper()
	root := Parse(src)
	res := GenerateGoResult(root)
	if len(res.Diags) > 0 {
		t.Fatalf("不应有诊断，实际 %v\n源码:\n%s\n生成:\n%s", res.Diags, src, res.GoSource)
	}
	if res.InvalidGo {
		t.Fatalf("生成 Go 非法:\n%s", res.GoSource)
	}
	return res.GoSource
}

// TestCallCalleeNestedParenKeepsCloseParens 覆盖：调用 callee 是多重括号表达式
// 或括号类型转换调用时，callee 括号内的 ')' 不得被 emitCallParen 吞掉。
// 历史 bug：emit 对所有 NCall 的 NParen 子节点一律 emitCallParen，导致
// callee 括号第一个 ')' 之后的闭括号丢失（`((((panic))))(0)` → `((((panic)(0)`）。
func TestCallCalleeNestedParenKeepsCloseParens(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string // 生成 Go 中必须出现的片段（完整闭括号序列）
	}{
		{
			name: "multi_paren_call",
			src: `package p
func f() int {
	{
		panic := func(interface{}){}
		((((panic))))(0)
	}
	return 0
}
`,
			want: "((((panic))))(0)",
		},
		{
			name: "paren_type_conversion_call",
			src: `package p
import "unsafe"
func callback(lparam uintptr) uintptr {
	(*(*func())(unsafe.Pointer(&lparam)))()
	return 0
}
`,
			want: "(*(*func())(unsafe.Pointer(&lparam)))()",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := genOK(t, c.src)
			if !strings.Contains(got, c.want) {
				t.Fatalf("生成 Go 缺少完整括号片段 %q\n生成:\n%s", c.want, got)
			}
		})
	}
}

// TestStructFieldNamedPubOrSig 覆盖：多名字字段里第一个名字恰好叫 pub/sig 时，
// 是合法 Go 标识符而非 GX 修饰符，不得被剥离（`pub, priv any` → `, priv any`）。
func TestStructFieldNamedPubOrSig(t *testing.T) {
	got := genOK(t, `package p
type S struct {
	name string
	pub, priv any
	sig, flag int
}
func f() { _ = S{} }
`)
	for _, frag := range []string{"pub, priv any", "sig, flag int"} {
		if !strings.Contains(got, frag) {
			t.Fatalf("生成 Go 缺少字段片段 %q\n生成:\n%s", frag, got)
		}
	}
}

// TestRawStringNonExprInterpolationIsLiteral 覆盖：Go raw string 里的 ${/}、${:}
// 之类是普通文本（script 测试模板占位符），不是 JS 模板插值，不得降级成
// fmt.Sprint(/) 等非法 Go，应作为字面文本原样保留。
func TestRawStringNonExprInterpolationIsLiteral(t *testing.T) {
	got := genOK(t, "package p\nconst tmpl = `env GOPATH=$WORK${/}d1${:}$WORK`\n")
	if strings.Contains(got, "fmt.Sprint(/)") || strings.Contains(got, "fmt.Sprint(:)") {
		t.Fatalf("非表达式插值被错误降级:\n%s", got)
	}
	if !strings.Contains(got, "${/}") || !strings.Contains(got, "${:}") {
		t.Fatalf("非表达式插值未作为字面保留:\n%s", got)
	}
}

// TestTemplateValidInterpolationStillWorks 覆盖：合法插值仍正常降级，避免上一条修复误伤。
func TestTemplateValidInterpolationStillWorks(t *testing.T) {
	got := genOK(t, "package p\nfunc f(name string) string { return `hello ${name}` }\n")
	if !strings.Contains(got, "fmt.Sprint(name)") {
		t.Fatalf("合法插值未被降级:\n%s", got)
	}
}
