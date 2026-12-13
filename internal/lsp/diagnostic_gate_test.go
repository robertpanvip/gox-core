package lsp

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/internal/buildcheck"
	"github.com/robertpanvip/gox-core/internal/check"
	"github.com/robertpanvip/gox-core/pkg/compiler"
	"github.com/robertpanvip/gox-core/pkg/sourcemap"
)

// ===== P0-1: InvalidGo 诊断闸门 =====
//
// 契约：GX 层已有诊断（编译错误 / 词法 / GX 语法码）时，诊断面板只应展示
// GX 原生诊断，不得混入对降级产物的 go build / go/parser 语法噪声
// （如 "expected ';', found scene"——scene 是降级产物标识符，用户从未写过）。
//
// 注意 strict: 这些测试锁定行为，不因实现简化而改动（工程纪律）。

func diagCodes(ds []Diagnostic) []string {
	out := make([]string, 0, len(ds))
	for _, d := range ds {
		if d.Code == nil {
			out = append(out, "")
		} else {
			out = append(out, *d.Code)
		}
	}
	return out
}

func hasCode(ds []Diagnostic, code string) bool {
	for _, c := range diagCodes(ds) {
		if c == code {
			return true
		}
	}
	return false
}

func hasMessageContaining(ds []Diagnostic, sub string) bool {
	for _, d := range ds {
		if strings.Contains(d.Message, sub) {
			return true
		}
	}
	return false
}

// 有 GX 语法诊断（jsx-multi-root）+ 产物非法时，只发布 GX 诊断。
func TestInvalidGoSuppressesGoNoiseWhenGxDiagnosticExists(t *testing.T) {
	src := "package main\nfunc Two() any { return <div>a</div><div>b</div> }\nfunc main(){ _ = Two() }\n"
	checker := buildcheck.New(8)
	checker.SetToolchain("go", "GOTOOLCHAIN=go1.27.4")
	diags, res, err := compileAndCheck(src, checker)
	if err != nil {
		t.Fatalf("编译诊断化错误应保持 err==nil: %v", err)
	}
	if res == nil || !res.InvalidGo {
		t.Fatalf("该样例应触发 InvalidGo 闸门，res=%v", res)
	}
	if !hasCode(diags, "jsx-multi-root") {
		t.Fatalf("应保留 GX 诊断 jsx-multi-root，实际 codes=%v", diagCodes(diags))
	}
	for _, noise := range []string{"found scene", "found 'EOF'", "expected '}'", "expected ';'"} {
		if hasMessageContaining(diags, noise) {
			t.Fatalf("不应出现 Go/parse 语法噪声 %q，实际消息=%v", noise, diagMessages(diags))
		}
	}
	if hasCode(diags, "parse") {
		t.Fatalf("有 GX 诊断时不应叠 parse 诊断，实际 codes=%v", diagCodes(diags))
	}
}

// 快路径（didChange 同步）同样遵守闸门：不启动 go build 也不能漏 Go 噪声。
func TestInvalidGoFastPathSuppressesGoNoise(t *testing.T) {
	src := "package main\nfunc Two() any { return <div>a</div><div>b</div> }\nfunc main(){ _ = Two() }\n"
	diags, res, err := compileAndCheckFast(src)
	if err != nil {
		t.Fatalf("快路径不应报错: %v", err)
	}
	if res == nil || !res.InvalidGo {
		t.Fatalf("应触发 InvalidGo，res=%v", res)
	}
	if !hasCode(diags, "jsx-multi-root") {
		t.Fatalf("快路径应保留 jsx-multi-root，实际 codes=%v", diagCodes(diags))
	}
	if hasCode(diags, "parse") || hasMessageContaining(diags, "found scene") {
		t.Fatalf("快路径不应有 parse/Go 噪声，实际=%v", diagMessages(diags))
	}
}

// 无 GX 诊断但产物非法（signal 被当声明关键字）：保留 parse 兜底但归一化消息，
// 不得出现裸 Go 文案。这是 pipeline.go「GoSource 保留供 LSP 产出 parse 诊断」的兜底契约。
func TestInvalidGoWithoutGxDiagKeepsNormalizedParseFallback(t *testing.T) {
	src := "package main\nsignal x = 1\nfunc main(){}\n"
	checker := buildcheck.New(8)
	checker.SetToolchain("go", "GOTOOLCHAIN=go1.27.4")
	diags, res, _ := compileAndCheck(src, checker)
	if res == nil || !res.InvalidGo {
		t.Fatalf("该样例应触发 InvalidGo，res=%v", res)
	}
	if len(diags) == 0 {
		t.Fatal("无 GX 诊断时也应保留 parse 兜底，不得零诊断")
	}
	// go build 那一路（code=nil）不应与 parse 兜底重复出现。
	for _, c := range diagCodes(diags) {
		if c == "" {
			t.Fatalf("InvalidGo 兜底路径不应混入 go build 裸消息，实际 codes=%v", diagCodes(diags))
		}
	}
	if !hasCode(diags, "parse") {
		t.Fatalf("应有 parse 兜底诊断，实际 codes=%v", diagCodes(diags))
	}
	for _, d := range diags {
		if !strings.HasPrefix(d.Message, "parse:") {
			t.Fatalf("parse 兜底消息应带 parse: 前缀，实际 %q", d.Message)
		}
		if strings.Contains(d.Message, "found signal") {
			t.Fatalf("parse 兜底消息应归一化，不得暴露裸 Go 文案: %q", d.Message)
		}
	}
}

func diagMessages(ds []Diagnostic) []string {
	out := make([]string, 0, len(ds))
	for _, d := range ds {
		out = append(out, d.Message)
	}
	return out
}

// ===== P0-2: Go 诊断消息归一化 =====

func TestNormalizeGoMessage(t *testing.T) {
	cases := []struct{ in, want string }{
		{"undefined: zzz", "未定义标识符 zzz"},
		{"declared and not used: x", "变量 x 声明后未使用"},
		{"x declared and not used", "变量 x 声明后未使用"},
		{"cannot use x (variable of type int) as string value in assignment", "类型不匹配：不能把 int 用作 string"},
		{"cannot use 42 (untyped int constant) as string value in variable declaration", "类型不匹配：不能把 int 用作 string"},
		{`cannot use "x" (untyped string constant) as int value in assignment`, "类型不匹配：不能把 string 用作 int"},
		{"expected ';', found scene", "语法问题：此处需要语句分隔，请检查 GX 语法"},
		{"expected declaration, found signal", "语法问题：signal 不能用于此处声明，请检查 GX 语法"},
		{"expected '}', found 'EOF'", "语法问题：缺少闭合的 }"},
		{"syntax error: unexpected }", "语法问题：出现了多余的 }"},
		{"some unknown go error", "some unknown go error"}, // 未识别的保留原文
	}
	for _, c := range cases {
		got := normalizeGoMessage(c.in)
		if got != c.want {
			t.Errorf("normalizeGoMessage(%q)\n got  %q\n want %q", c.in, got, c.want)
		}
	}
}

func TestToDiagnosticsNormalizesMessage(t *testing.T) {
	// toDiagnostics 应对 go build 消息做归一化（保留位置回投）。
	sm := sourcemap.Build("", nil) // 空 sourcemap：无法映射时回退 Go 坐标
	diags := toDiagnostics(sm, []buildcheck.Diagnostic{{Line: 1, Col: 1, Message: "undefined: zzz"}})
	if len(diags) != 1 {
		t.Fatalf("应有 1 条诊断, got %d", len(diags))
	}
	if diags[0].Message != "未定义标识符 zzz" {
		t.Fatalf("消息应归一化, got %q", diags[0].Message)
	}
}

// ===== 合法产物：两路诊断照常，零回归 =====

func TestValidCodeKeepsBothDiagnosticSources(t *testing.T) {
	src := `package main
func f(v int | string) {
	println(v + 1)
}
func main() { f(1) }
`
	checker := buildcheck.New(8)
	checker.SetToolchain("go", "GOTOOLCHAIN=go1.27.4")
	diags, _, _ := compileAndCheck(src, checker)
	if !hasCode(diags, "union-operand") {
		t.Fatalf("合法产物的 GX 语义诊断应保留，实际 codes=%v", diagCodes(diags))
	}
}

// ===== 供其他测试复用的 GX 分析诊断提取 =====

func TestGxDiagnosticsFromAnalysis(t *testing.T) {
	res, err := compiler.Compile("in.gx", "package main\nfunc Two() any { return <div>a</div><div>b</div> }\nfunc main(){ _ = Two() }\n")
	if err != nil || res == nil {
		t.Fatalf("compile: %v", err)
	}
	ds := gxDiagnosticsFromAnalysis(res)
	if len(ds) != 1 || ds[0].Code != "jsx-multi-root" {
		t.Fatalf("应从 Analysis 提取 GX 诊断, got %+v", ds)
	}
	// 归一化后的 GX 诊断也应遵守统一出口（Code 前缀）。
	lsp := toGxDiagnostics(ds)
	if len(lsp) != 1 || !strings.HasPrefix(lsp[0].Message, "jsx-multi-root:") {
		t.Fatalf("toGxDiagnostics 应带 code 前缀, got %+v", lsp)
	}
}

// 确保 check 包导入被使用（保留以示意 GX 诊断类型来源）。
var _ = check.Diagnostic{}

// ===== P1-1: 同位置 GX 诊断优先，压掉 Go 派生诊断 =====

// union 未收窄：GX 诊断（union-operand）与 go build 诊断（mismatched types any）
// 落在同一位置。GX 诊断已精确描述根因且可读，Go 那条里的 any 是降级产物概念、
// 用户源码里没有——应压掉，避免两条诊断打架。
func TestGxDiagnosticSuppressesGoDiagAtSamePosition(t *testing.T) {
	src := "package main\nfunc f(v int | string) {\n\tprintln(v + 1)\n}\nfunc main() { f(1) }\n"
	checker := buildcheck.New(8)
	checker.SetToolchain("go", "GOTOOLCHAIN=go1.27.4")
	diags, _, _ := compileAndCheck(src, checker)

	if !hasCode(diags, "union-operand") {
		t.Fatalf("应保留 GX 诊断 union-operand，实际 codes=%v", diagCodes(diags))
	}
	for _, noise := range []string{"mismatched types any", "invalid operation: v + 1"} {
		if hasMessageContaining(diags, noise) {
			t.Fatalf("同位置 GX 诊断应压掉 Go 派生诊断 %q，实际=%v", noise, diagMessages(diags))
		}
	}
	// 该位置最终应只剩一条 GX 诊断。
	cnt := 0
	for _, d := range diags {
		if d.Range.Start.Line == 2 && d.Range.Start.Character == 9 {
			cnt++
		}
	}
	if cnt != 1 {
		t.Fatalf("位置 2:9 应只剩 1 条诊断，实际 %d 条: %v", cnt, diagMessages(diags))
	}
}

// GX 未覆盖的类型错（union 赋值）只有 go 诊断：不得因抑制逻辑误删，
// 归一化后仍须保留，且关键类型信息（any/int）不丢。
func TestGoDiagnosticKeptWhenNoGxOverlap(t *testing.T) {
	src := "package main\nfunc main() { var a int | string = 1; var b int = a; _ = b }\n"
	checker := buildcheck.New(8)
	checker.SetToolchain("go", "GOTOOLCHAIN=go1.27.4")
	diags, _, _ := compileAndCheck(src, checker)
	if len(diags) == 0 {
		t.Fatal("GX 未覆盖时 go 诊断应保留，不得零诊断")
	}
	found := false
	for _, d := range diags {
		if strings.Contains(d.Message, "int") {
			found = true
		}
	}
	if !found {
		t.Fatalf("保留的 go 诊断应含类型信息 int: %v", diagMessages(diags))
	}
}

// 纯 Go 诊断（同位置无 GX 诊断）也须保留。
func TestPureGoDiagnosticKept(t *testing.T) {
	src := "package main\nfunc main() { var s string = 1; _ = s }\n"
	checker := buildcheck.New(8)
	checker.SetToolchain("go", "GOTOOLCHAIN=go1.27.4")
	diags, _, _ := compileAndCheck(src, checker)
	if len(diags) == 0 {
		t.Fatal("纯 Go 类型错应保留诊断")
	}
	if !hasMessageContaining(diags, "string") {
		t.Fatalf("go 诊断应保留类型信息 string: %v", diagMessages(diags))
	}
}
