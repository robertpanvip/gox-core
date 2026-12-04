package lsp

import (
	"testing"

	"github.com/robertpanvip/gox-core/internal/buildcheck"
	"github.com/robertpanvip/gox-core/internal/check"
)

func TestToGxDiagnostics(t *testing.T) {
	// GX 语义诊断（1 基）转 LSP（0 基），带 code 与 code 前缀消息。
	in := []check.Diagnostic{{Line: 3, Col: 5, Code: "union-operand", Message: "未收窄"}}
	out := toGxDiagnostics(in)
	if len(out) != 1 {
		t.Fatalf("应有 1 条诊断, got %d", len(out))
	}
	d := out[0]
	if d.Range.Start.Line != 2 || d.Range.Start.Character != 4 {
		t.Errorf("1 基应转 0 基: got %+v", d.Range.Start)
	}
	if d.Code == nil || *d.Code != "union-operand" {
		t.Errorf("应带 code: %+v", d)
	}
	if d.Message != "union-operand: 未收窄" {
		t.Errorf("消息应带 code 前缀: %q", d.Message)
	}
}

func TestCompileAndCheckMergesSemanticDiagnostics(t *testing.T) {
	// 未收窄的联合变量参与运算：GX 语义层应报 union-operand。
	src := `package main
func f(v int | string) {
	println(v + 1)
}
func main() { f(1) }
`
	checker := buildcheck.New(8)
	checker.SetToolchain("go", "GOTOOLCHAIN=go1.27.4")
	diags, _, err := compileAndCheck(src, checker)
	if err != nil && len(diags) == 0 {
		t.Fatalf("compileAndCheck 应返回诊断: %v", err)
	}
	found := false
	for _, d := range diags {
		if d.Code != nil && *d.Code == "union-operand" {
			found = true
		}
	}
	if !found {
		t.Fatalf("应包含 union-operand 语义诊断, got %+v", diags)
	}
}

func TestCompileAndCheckCleanCode(t *testing.T) {
	src := `package main
func main() { println("ok") }
`
	checker := buildcheck.New(8)
	checker.SetToolchain("go", "GOTOOLCHAIN=go1.27.4")
	diags, _, _ := compileAndCheck(src, checker)
	if len(diags) != 0 {
		t.Fatalf("干净代码应无诊断: %+v", diags)
	}
}

func TestCompileErrorDiagnostic(t *testing.T) {
	// 转译失败也应产出一条诊断供 LSP 展示（带「行:列」前缀时定位到出错行）。
	// 守卫位于条件首位或非首位（&& 链上）现已支持收窄（不再报错）；
	// 改用联合目标形态触发 Compile 错误（单个类型断言无法表达联合，保持报错）。
	src := `package main
func f() {
    var v int | string = 1
    if v is (int|string) {
    }
}
`
	checker := buildcheck.New(8)
	diags, res, _ := compileAndCheck(src, checker)
	if len(diags) == 0 || res != nil {
		t.Fatalf("编译失败应产出诊断且无产物: diags=%+v res=%v", diags, res)
	}
}

func TestCompileErrorDiagnosticUsesPosition(t *testing.T) {
	// 编译期错误（? 误用）自带「行:列:」前缀，诊断应定位到出错的 .gx 行，
	// 而不是统一落在 0:0。这里 x? 在第 2 行第 27 列（1 基）→ LSP (1, 26)。
	src := `package main
func h() error { x := 1; x?; return nil }
`
	checker := buildcheck.New(8)
	diags, _, _ := compileAndCheck(src, checker)
	if len(diags) == 0 {
		t.Fatal("? 误用应产出诊断")
	}
	d := diags[0]
	if d.Range.Start.Line != 1 || d.Range.Start.Character != 26 {
		t.Fatalf("诊断应定位到 (1,26)，实际 ( %d,%d): %s",
			d.Range.Start.Line, d.Range.Start.Character, d.Message)
	}
}

func TestUnterminatedLiteralSuppressesCascade(t *testing.T) {
	// 词法级未闭合（反引号 raw string 没写完）：转译产物必是残缺 Go，
	// go parser/types 的级联错误（parse: expected ')' / is not used /
	// raw string not terminated ...）全是首因的衍生噪声。此时只应发布
	// 精确的 GX 词法诊断（unterminated-string），不再叠加 go 侧噪音。
	src := "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(`hello\n}\n"
	checker := buildcheck.New(8)
	diags, _, _ := compileAndCheck(src, checker)
	if len(diags) == 0 {
		t.Fatal("未闭合字面量应产出 unterminated-string 诊断")
	}
	for _, d := range diags {
		if d.Code == nil || (*d.Code != "unterminated-string" && *d.Code != "unterminated-comment") {
			t.Fatalf("只应发布词法诊断，混入了: %s", d.Message)
		}
	}
}

func TestUnterminatedLiteralRecovered(t *testing.T) {
	// 字面量闭合后级联错误消失、诊断清空。
	src := "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(`hello`)\n}\n"
	checker := buildcheck.New(8)
	diags, _, _ := compileAndCheck(src, checker)
	for _, d := range diags {
		if d.Code != nil && (*d.Code == "unterminated-string" || *d.Code == "unterminated-comment") {
			t.Fatalf("闭合后不应再有 unterminated 诊断: %s", d.Message)
		}
	}
}

// TestFastDiagnosticsDoNotRequireGoBuild 固化 didChange 的同步快路径：
// GX 词法/语义诊断必须在不启动 go build（也不传 checker）的情况下产出。
func TestFastDiagnosticsDoNotRequireGoBuild(t *testing.T) {
	src := "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(`hello\n}\n"
	diags, _, err := compileAndCheckFast(src)
	if err != nil {
		t.Fatalf("快路径不应把未闭合字面量当编译失败: %v", err)
	}
	if len(diags) != 1 || diags[0].Code == nil || *diags[0].Code != "unterminated-string" {
		t.Fatalf("快路径应只给 unterminated-string，实际 %v", diags)
	}
}
