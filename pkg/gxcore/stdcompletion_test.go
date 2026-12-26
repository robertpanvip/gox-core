package gxcore

// StdCompletion 的行为测试：std 包限定符、已敲前缀、非点号上下文。
// 注意分工：用户包 receiver（局部变量/类型成员/跨包）由 Workspace.Completion
// 精确语义图先行命中，不进本路径；gxcore 转译管线对局部变量 selector 的点号
// 锚点有列偏差（产物双点、InvalidGo），类型层兜底对它返回 nil 属预期——
// LSP 侧由 queryCompileCache 管线覆盖，PSI 侧由精确语义图覆盖。
// 与 internal/lsp completion_typed_test.go 的场景对齐，保证 LSP/PSI 同源。

import (
	"strings"
	"testing"
)

// offAfter 返回 src 中最后一次出现 needle 的末尾偏移（即光标紧贴其后的位置）。
func offAfter(t *testing.T, src, needle string) int {
	t.Helper()
	idx := strings.LastIndex(src, needle)
	if idx < 0 {
		t.Fatalf("needle %q not found in source", needle)
	}
	return idx + len(needle)
}

func findStdItem(items []StdCompletionItem, name string) *StdCompletionItem {
	for i := range items {
		if items[i].Name == name || items[i].GoName == name {
			return &items[i]
		}
	}
	return nil
}

// `fmt.` 列出 fmt 导出成员，含 GX 小写与 Go 原始拼写两条信息。
func TestStdCompletionFmtDot(t *testing.T) {
	src := "package main\n\nimport \"fmt\"\n\nfunc demo() {\n\tfmt.\n}\n"
	items := StdCompletion(src, offAfter(t, src, "fmt."))
	if len(items) == 0 {
		t.Fatal("StdCompletion(fmt.) returned nil")
	}
	if findStdItem(items, "Println") == nil {
		t.Fatalf("fmt. should include Println, got %d items", len(items))
	}
	if findStdItem(items, "println") == nil {
		t.Fatalf("fmt. should include GX lowercase println alias, got %d items", len(items))
	}
	if it := findStdItem(items, "Sprintf"); it == nil || it.Kind != "function" {
		t.Fatalf("Sprintf kind = %+v", it)
	} else if !strings.Contains(it.Signature, "string") {
		t.Fatalf("Sprintf signature should mention string, got %q", it.Signature)
	} else if it.Pkg != "fmt" {
		t.Fatalf("Sprintf pkg = %q, want fmt", it.Pkg)
	}
}

// `fmt.P|`：光标在已敲前缀末尾仍可补全。
func TestStdCompletionFmtTypedPrefix(t *testing.T) {
	src := "package main\n\nimport \"fmt\"\n\nfunc demo() {\n\tfmt.P\n}\n"
	items := StdCompletion(src, offAfter(t, src, "fmt.P"))
	if findStdItem(items, "Println") == nil {
		t.Fatalf("fmt.P should include Println, got %d items", len(items))
	}
}

// 非点号上下文返回 nil（调用方回退符号表路径，零回归）。
func TestStdCompletionNonDotContext(t *testing.T) {
	src := "package main\n\nimport \"fmt\"\n\nfunc demo() {\n\tfmt\n}\n"
	if items := StdCompletion(src, offAfter(t, src, "\tfmt")); items != nil {
		t.Fatalf("identifier without dot should return nil, got %d items", len(items))
	}
	if items := StdCompletion(src, 0); items != nil {
		t.Fatalf("offset 0 should return nil, got %d items", len(items))
	}
	if items := StdCompletion("", 0); items != nil {
		t.Fatal("empty source should return nil")
	}
}

// strings.：普通导出名给出 replace/Replace 双拼写。
func TestStdCompletionStringsDot(t *testing.T) {
	src := "package main\n\nimport \"strings\"\n\nfunc demo() {\n\tstrings.\n}\n"
	items := StdCompletion(src, offAfter(t, src, "strings."))
	if findStdItem(items, "replace") == nil {
		t.Fatalf("strings. should include replace, got %d items", len(items))
	}
	if findStdItem(items, "Replace") == nil {
		t.Fatal("strings. should include Replace")
	}
}
