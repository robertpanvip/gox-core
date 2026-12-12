package gxcore

import (
	"strings"
	"testing"
)

// chaincompletion_test.go —— 链式 receiver 补全守门（editorapi Completion）。
// 现有 Completion 只用 resolveReceiver 解析点号左侧紧邻的单个标识符，
// 字段链 b.inner. 与调用链 makeThing(). 的接收者类型无法解析 → 补全为空。
// receiverTypeKeyAt 已支持两种链式形态，Completion 应复用它。

// ccFoo 定义 Thing + DoWork + Other，供链式补全验证。
const ccFoo = "package foo\n\npub type Thing int\n\npub func (t Thing) DoWork() {}\npub func (t Thing) Other() {}\n"

// 字段链源码：line0 package,1 空,2 import,3 空,4 type Box struct{,5 inner f.Thing,6 },
// 7 空,8 func run{,9 var b Box,10 b.inner.,11 }
const ccFieldChainSrc = "package app\n\nimport f \"mod.com/foo\"\n\ntype Box struct {\n    inner f.Thing\n}\n\nfunc run() {\n    var b Box\n    b.inner.\n}\n"

// TestCompletionFieldChain 字段链 b.inner. 应补全 inner 类型 Thing 的方法。
func TestCompletionFieldChain(t *testing.T) {
	w := NewWorkspace([]WSDoc{
		{URI: "file:///cc_foo.gx", Src: ccFoo},
		{URI: "file:///cc_field.gx", Src: ccFieldChainSrc},
	})
	line := strings.Split(ccFieldChainSrc, "\n")[10]
	col := strings.Index(line, "b.inner.") + len("b.inner.")
	items := w.Completion("file:///cc_field.gx", 10, col)
	names := map[string]bool{}
	for _, it := range items {
		names[it.Name] = true
	}
	if !names["DoWork"] || !names["Other"] {
		t.Fatalf("字段链 b.inner. 应补全 DoWork/Other，得到 %+v", items)
	}
}

// 调用链源码：line0 package,1 空,2 import,3 空,4 func makeThing,5 空,
// 6 func run{,7 makeThing().,8 }
const ccCallChainSrc = "package app\n\nimport f \"mod.com/foo\"\n\nfunc makeThing() f.Thing { return 1 }\n\nfunc run() {\n    makeThing().\n}\n"

// TestCompletionCallChain 调用链 makeThing(). 应补全返回类型 Thing 的方法。
func TestCompletionCallChain(t *testing.T) {
	w := NewWorkspace([]WSDoc{
		{URI: "file:///cc_foo.gx", Src: ccFoo},
		{URI: "file:///cc_call.gx", Src: ccCallChainSrc},
	})
	line := strings.Split(ccCallChainSrc, "\n")[7]
	col := strings.Index(line, "makeThing().") + len("makeThing().")
	items := w.Completion("file:///cc_call.gx", 7, col)
	names := map[string]bool{}
	for _, it := range items {
		names[it.Name] = true
	}
	if !names["DoWork"] || !names["Other"] {
		t.Fatalf("调用链 makeThing(). 应补全 DoWork/Other，得到 %+v", items)
	}
}

// TestCompletionChainWithPrefix 链式补全在已敲入前缀时仍应定位到链尾点号。
func TestCompletionChainWithPrefix(t *testing.T) {
	lines := strings.Split(ccFieldChainSrc, "\n")
	lines[10] = "    b.inner.D" // 已敲前缀 D，光标在行尾
	src := strings.Join(lines, "\n")
	w := NewWorkspace([]WSDoc{
		{URI: "file:///cc_foo.gx", Src: ccFoo},
		{URI: "file:///cc_pref.gx", Src: src},
	})
	col := strings.Index(lines[10], "b.inner.D") + len("b.inner.D")
	items := w.Completion("file:///cc_pref.gx", 10, col)
	names := map[string]bool{}
	for _, it := range items {
		names[it.Name] = true
	}
	if !names["DoWork"] {
		t.Fatalf("带前缀的字段链补全应含 DoWork，得到 %+v", items)
	}
}

// ccStructFieldsSrc —— struct 字段含 sig / 普通 / pub 三种修饰符（§11.1）。
// line0 package,1 空,2 type Runner struct{,3 sig onOutput,4 name,5 pub onPick,6 },
// 7 空,8 func run{,9 r := Runner{},10 }.
const ccStructFieldsSrc = "package app\n\npub type Runner struct {\n    sig onOutput func(string)\n    name string\n    pub onPick func(int) string\n}\n\nfunc run() {\n    r := Runner{}\n    _ = r\n}\n"

// TestCompletionStructSigPubFields 点号补全应给出真实字段名与类型，
// 且不得把修饰符 sig / pub 当成成员名、也不得把修饰符拼进类型文本。
func TestCompletionStructSigPubFields(t *testing.T) {
	w := NewWorkspace([]WSDoc{{URI: "file:///cc_fields.gx", Src: ccStructFieldsSrc}})
	g := w.groupFor("file:///cc_fields.gx")
	idx := buildTypeIndex(g)
	fields := idx.types["Runner"].fields
	want := map[string]string{
		"onOutput": "func(string)",
		"name":     "string",
		"onPick":   "func(int) string",
	}
	if len(fields) != len(want) {
		t.Fatalf("字段表应为 %v，得到 %v", want, fields)
	}
	for n, ty := range want {
		if got := fields[n]; got != ty {
			t.Errorf("字段 %q 类型应为 %q，得到 %q", n, ty, got)
		}
	}
	if _, ok := fields["sig"]; ok {
		t.Error("修饰符 sig 不应成为字段名")
	}
	if _, ok := fields["pub"]; ok {
		t.Error("修饰符 pub 不应成为字段名")
	}
}
