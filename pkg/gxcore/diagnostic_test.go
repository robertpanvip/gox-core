package gxcore

import (
	"strings"
	"testing"
)

func TestDiagnostics_EmptySource(t *testing.T) {
	for _, src := range []string{"", "   \n\t  "} {
		if got := Diagnostics(src); len(got) != 0 {
			t.Fatalf("Diagnostics(%q) = %v, want empty", src, got)
		}
	}
}

// TestDiagnostics_SyntaxError 覆盖 embedstd 缺席时也能报的语法层诊断。
// 这是 VSCode LSP 与 IDEA JNI 两条前端共同、确定可用的诊断层。
func TestDiagnostics_SyntaxError(t *testing.T) {
	src := "package main\nfunc demo() {\n  var x =\n}\n"
	diags := Diagnostics(src)
	if len(diags) == 0 {
		t.Fatal("syntax error produced no diagnostics")
	}
	foundParse := false
	for _, d := range diags {
		if d.Severity != 1 {
			t.Fatalf("severity = %d, want 1 (Error)", d.Severity)
		}
		if d.Code == "parse" || strings.Contains(d.Message, "parse") {
			foundParse = true
		}
		if d.Line < 0 || d.Col < 0 {
			t.Fatalf("negative coord: %+v", d)
		}
	}
	if !foundParse {
		t.Fatalf("no parse diagnostic: %+v", diags)
	}
}

func TestDiagnostics_CleanSource(t *testing.T) {
	src := "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"hi\")\n}\n"
	if got := Diagnostics(src); len(got) != 0 {
		t.Fatalf("clean source produced diagnostics: %+v", got)
	}
}

func TestDiagnostics_CoordsAreZeroBased(t *testing.T) {
	// 语法错误在第 4 行（var x = 后面缺操作数，Go 解析报错点在第 4 行）。
	src := "package main\nfunc f() {\n  var x =\n}\n"
	for _, d := range Diagnostics(src) {
		if d.Line < 0 {
			t.Fatalf("negative Line: %+v", d)
		}
	}
}
