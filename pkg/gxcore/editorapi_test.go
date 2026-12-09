package gxcore

import (
	"strings"
	"testing"
)

// ===== Completion =====

func TestCompletionTypeMethods(t *testing.T) {
	src := "package foo\n\npub type Thing int\n\npub func (t Thing) DoWork() {}\npub func (t Thing) Other() {}\n\nfunc run() {\n\tvar t Thing\n\tt.\n}\n"
	w := NewWorkspace([]WSDoc{{URI: "file:///cm_type.gx", Src: src}})
	line := 9
	col := strings.Index(strings.Split(src, "\n")[line], "t.") + 2
	items := w.Completion("file:///cm_type.gx", line, col)
	names := map[string]bool{}
	for _, it := range items {
		names[it.Name] = true
	}
	if !names["DoWork"] || !names["Other"] {
		t.Fatalf("t. 应含 DoWork/Other，得到 %+v", items)
	}
}

func TestCompletionStructFields(t *testing.T) {
	src := "package foo\n\npub type Box struct {\n\tName string\n\tValue int\n}\n\nfunc run() {\n\tvar b Box\n\tb.\n}\n"
	w := NewWorkspace([]WSDoc{{URI: "file:///cm_field.gx", Src: src}})
	line := 9
	col := strings.Index(strings.Split(src, "\n")[line], "b.") + 2
	items := w.Completion("file:///cm_field.gx", line, col)
	names := map[string]bool{}
	for _, it := range items {
		names[it.Name] = true
	}
	if !names["Name"] || !names["Value"] {
		t.Fatalf("b. 应含字段 Name/Value，得到 %+v", items)
	}
}

func TestCompletionPackageAlias(t *testing.T) {
	srcFoo := "package foo\n\npub type Thing int\npub func Greet() {}\n"
	srcApp := "package app\n\nimport f \"mod.com/foo\"\n\nfunc run() {\n\tf.\n}\n"
	w := NewWorkspace([]WSDoc{
		{URI: "file:///cm_foo.gx", Src: srcFoo},
		{URI: "file:///cm_app.gx", Src: srcApp},
	})
	line := 5
	col := strings.Index(strings.Split(srcApp, "\n")[line], "f.") + 2
	items := w.Completion("file:///cm_app.gx", line, col)
	names := map[string]bool{}
	for _, it := range items {
		names[it.Name] = true
	}
	if !names["Thing"] || !names["Greet"] {
		t.Fatalf("f. 应含被导入包 pub 成员 Thing/Greet，得到 %+v", items)
	}
}

func TestCompletionNoReceiverFallback(t *testing.T) {
	// std 包（fmt 不在 workspace）应返回 nil，交回 LSP typecheck 路径。
	src := "package main\n\nimport \"fmt\"\n\nfunc run() {\n\tfmt.\n}\n"
	w := NewWorkspace([]WSDoc{{URI: "file:///cm_std.gx", Src: src}})
	line := 5
	col := strings.Index(strings.Split(src, "\n")[line], "fmt.") + 4
	if items := w.Completion("file:///cm_std.gx", line, col); items != nil {
		t.Fatalf("fmt. 未解析应回退 nil，得到 %+v", items)
	}
}

// ===== SignatureHelp =====

func TestSignatureFunction(t *testing.T) {
	src := "package foo\n\npub func Add(a int, b int) int { return a + b }\n\nfunc run() {\n\tAdd(1, )\n}\n"
	w := NewWorkspace([]WSDoc{{URI: "file:///sig_fn.gx", Src: src}})
	line := 5
	col := strings.Index(strings.Split(src, "\n")[line], ")") // 光标在 ')' 前
	sig := w.SignatureAt("file:///sig_fn.gx", line, col)
	if sig == nil {
		t.Fatal("Add(1, ) 应解析到签名")
	}
	if !strings.Contains(sig.Label, "Add(") || sig.ActiveParam != 1 {
		t.Fatalf("活动参数应为 1，签名=%+v", sig)
	}
	if len(sig.Params) != 2 || !strings.Contains(sig.Params[0], "int") {
		t.Fatalf("参数类型应为 int/int，得到 %+v", sig.Params)
	}
}

func TestCompletionPrefixStillLocatesDot(t *testing.T) {
	// 光标在点号后已敲前缀 `t.D`，应越过前缀定位点号。
	src := "package foo\n\npub type Thing int\n\npub func (t Thing) DoWork() {}\n\nfunc run() {\n\tvar t Thing\n\tt.D\n}\n"
	w := NewWorkspace([]WSDoc{{URI: "file:///cm_prefix.gx", Src: src}})
	line := 8
	row := strings.Split(src, "\n")[line]
	col := strings.Index(row, "t.D") + len("t.D")
	items := w.Completion("file:///cm_prefix.gx", line, col)
	names := map[string]bool{}
	for _, it := range items {
		names[it.Name] = true
	}
	if !names["DoWork"] {
		t.Fatalf("t.D 应仍解析 receiver 并含 DoWork，得到 %+v", items)
	}
}

func TestSignatureMethod(t *testing.T) {
	src := "package foo\n\npub type Thing int\n\npub func (t Thing) DoWork(x int, y string) bool { return true }\n\nfunc run() {\n\tvar t Thing\n\tt.DoWork(1, )\n}\n"
	w := NewWorkspace([]WSDoc{{URI: "file:///sig_m.gx", Src: src}})
	line := 8
	if sig := w.SignatureAt("file:///unknown.gx", line, 3); sig != nil {
		t.Fatalf("未知 uri 应返回 nil")
	}
	col := strings.Index(strings.Split(src, "\n")[line], ")") // 实参 ',' 后
	sig := w.SignatureAt("file:///sig_m.gx", line, col)
	if sig == nil {
		t.Fatalf("方法签名不应为 nil")
	}
	if !strings.Contains(sig.Label, "DoWork") || !strings.Contains(sig.Label, "string") {
		t.Fatalf("方法签名标签不符: %q", sig.Label)
	}
	if sig.ActiveParam != 1 {
		t.Fatalf("活动参数应为 1: %+v", sig)
	}
}

func TestSignatureAtCallOpen(t *testing.T) {
	src := "package foo\n\npub func Add(a int, b string) int { return 0 }\n\nfunc run() {\n\tAdd(\n}\n"
	w := NewWorkspace([]WSDoc{{URI: "file:///sig_open.gx", Src: src}})
	line := 5
	col := strings.Index(strings.Split(src, "\n")[line], "Add(") + len("Add(")
	sig := w.SignatureAt("file:///sig_open.gx", line, col)
	if sig == nil {
		t.Fatalf("Add( 签名不应为 nil")
	}
	if len(sig.Params) != 2 || sig.Params[0] != "int" || sig.Params[1] != "string" {
		t.Fatalf("参数不符: %+v", sig)
	}
	if !strings.Contains(sig.Label, "int") {
		t.Fatalf("签名应含返回类型 int: %q", sig.Label)
	}
}

func TestSignatureUnknownReturnsNil(t *testing.T) {
	src := "package foo\n\nfunc run() {\n\tnoSuch(\n}\n"
	w := NewWorkspace([]WSDoc{{URI: "file:///sig_none.gx", Src: src}})
	line := 3
	col := strings.Index(strings.Split(src, "\n")[line], "noSuch(") + len("noSuch(")
	if sig := w.SignatureAt("file:///sig_none.gx", line, col); sig != nil {
		t.Fatalf("未收录函数应返回 nil 供回退，得到 %+v", sig)
	}
}
