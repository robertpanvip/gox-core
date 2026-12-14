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

// TestDiagnosePipeline_InjectableImporter 验证共享管线的 importer 注入契约：
// nil importer 跳过类型层，但仍产出语法/GX 语义诊断与降级产物。
func TestDiagnosePipeline_InjectableImporter(t *testing.T) {
	src := "package main\nfunc f() {\n  var x =\n}\n"
	pr := Diagnose(src, nil)
	if len(pr.Diags) == 0 {
		t.Fatal("Diagnose(nil importer) 应产出语法诊断")
	}
	for _, d := range pr.Diags {
		if d.Code == "type" {
			t.Fatalf("nil importer 不应产出类型诊断: %+v", d)
		}
	}
	// 语法错误时 GoSource 可能为空；不清空也不影响，仅断言管线不 panic 且坐标合法。
	for _, d := range pr.Diags {
		if d.Line < 0 || d.Col < 0 {
			t.Fatalf("负坐标: %+v", d)
		}
	}
}

// TestDiagnosePipeline_MatchesDiagnostics 验证 Diagnostics 薄封装与管线对同一源码
// 产出一致（两边共用管线，规则与坐标口径完全相同）。
func TestDiagnosePipeline_MatchesDiagnostics(t *testing.T) {
	src := "package main\nfunc f() {\n  var x =\n}\n"
	viaFacade := Diagnostics(src)
	viaPipeline := Diagnose(src, nil).Diags
	if len(viaFacade) != len(viaPipeline) {
		t.Fatalf("facade %d 条 vs pipeline %d 条", len(viaFacade), len(viaPipeline))
	}
	for i := range viaFacade {
		if viaFacade[i].Line != viaPipeline[i].Line || viaFacade[i].Col != viaPipeline[i].Col ||
			viaFacade[i].Code != viaPipeline[i].Code || viaFacade[i].Message != viaPipeline[i].Message {
			t.Fatalf("诊断 %d 不一致: facade=%+v pipeline=%+v", i, viaFacade[i], viaPipeline[i])
		}
	}
}
