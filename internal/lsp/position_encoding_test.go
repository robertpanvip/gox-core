package lsp

import (
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

func TestConvertBodyPositionsToBytes(t *testing.T) {
	lines := []string{`package main`, `func f() { x := "中文"; y := 1; _ = y }`}
	linesForURI := func(uri string) []string {
		if uri == "file:///d.gx" {
			return lines
		}
		return nil
	}
	// LSP 客户端按 UTF-16 发：第 1 行 character=30（指向 y）。
	// 该行前缀 `func f() { x := "中文"; ` 的 UTF-16 长度需换算成字节列。
	body := []byte(`{"textDocument":{"uri":"file:///d.gx"},"position":{"line":1,"character":24}}`)
	out := convertBodyPositionsToBytes(body, linesForURI)
	var env reqPositionEnvelope
	if err := json.Unmarshal(out, &env); err != nil {
		t.Fatal(err)
	}
	// "func f() { x := \"" = 17 UTF-16 单元；中文=2；"\"; " = 3 单元 → 22 是 "y" 起点附近。
	// 只需验证：字节列 >= UTF-16 列（中文使其偏大），且不等于原值。
	if env.Position == nil {
		t.Fatal("position 丢失")
	}
	if env.Position.Character == 24 {
		t.Fatal("中文行应发生 UTF-16→字节换算，character 不应保持不变")
	}
	if env.Position.Character < 24 {
		t.Fatalf("字节列应 >= UTF-16 列，实际 %d", env.Position.Character)
	}
	// 往返：把得到的字节列转回 UTF-16 应回到 24。
	if back := byteColToUtf16ForTest(lines[1], env.Position.Character); back != 24 {
		t.Fatalf("往返失败: byte=%d → utf16=%d, want 24", env.Position.Character, back)
	}
}

func TestConvertBodyPositionsNoDoc(t *testing.T) {
	// 无文档上下文（如 initialize）应保持 body 不变。
	body := []byte(`{"textDocument":{"uri":"file:///none.gx"},"position":{"line":0,"character":5}}`)
	out := convertBodyPositionsToBytes(body, func(string) []string { return nil })
	if string(out) != string(body) {
		t.Fatalf("无文档时 body 不应变化: %s", out)
	}
}

func TestConvertDiagnosticsToUtf16(t *testing.T) {
	lines := []string{`package main`, `func f() { x := "中文"; y? }`}
	// 诊断字节列指向 y? 处（字节列较大），转 UTF-16 后应偏小。
	diags := []Diagnostic{{
		Range: Range{
			Start: Position{Line: 1, Character: 26},
			End:   Position{Line: 1, Character: 28},
		},
		Severity: 1, Source: "gox", Message: "test",
	}}
	for i := range diags {
		diags[i].Range.Start.Character = byteColToUtf16ForTest(lines[diags[i].Range.Start.Line], diags[i].Range.Start.Character)
		diags[i].Range.End.Character = byteColToUtf16ForTest(lines[diags[i].Range.End.Line], diags[i].Range.End.Character)
	}
	if diags[0].Range.Start.Character >= 26 {
		t.Fatalf("中文行 UTF-16 列应小于字节列，实际 %d", diags[0].Range.Start.Character)
	}
}

// byteColToUtf16ForTest 复用 compiler 的转换，保持测试与生产同一套逻辑。
func byteColToUtf16ForTest(line string, col int) int {
	return compiler.ByteColToUtf16Col(line, col)
}

func TestPullDiagnosticCharacterIsUtf16(t *testing.T) {
	// 端到端：中文后的 ? 误用诊断，经 handleRequest 出来 character 应是 UTF-16 列。
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	src := "package main\nfunc h() error { x := \"中文\"; y?; return nil }\n"
	s.docs["file:///d.gx"] = &document{Text: src}
	req := &RequestMessage{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "textDocument/diagnostic"}
	body := []byte(`{"textDocument":{"uri":"file:///d.gx"}}`)
	result, rpcErr := s.handleRequest(req, body)
	if rpcErr != nil {
		t.Fatal(rpcErr.Message)
	}
	report, ok := result.(map[string]any)
	if !ok {
		t.Fatalf("diagnostic 结果类型应为 map, got %T", result)
	}
	items, ok := report["items"].([]any)
	if !ok || len(items) == 0 {
		t.Fatalf("应有诊断: %+v", report)
	}
	d := items[0].(map[string]any)
	start := d["range"].(map[string]any)["start"].(map[string]any)
	char := asInt(start["character"])
	line := asInt(start["line"])
	if line != 1 {
		t.Fatalf("诊断应在第 1 行, got %d", line)
	}
	// 该行含中文（UTF-8 6 字节 / UTF-16 2 单元），UTF-16 列应明显小于字节列。
	// 编译错误「? 只能跟在函数调用后」的字节列在 30+，UTF-16 应 < 30。
	if char >= 30 {
		t.Fatalf("诊断 character 应已转成 UTF-16 小列, got %d", char)
	}
}

// asInt 兼容 json 解码出的 float64 与转换函数写入的 int。
func asInt(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	}
	return 0
}

func TestRenameParameterFallback(t *testing.T) {
	// 函数参数不在符号表里，rename 应通过词法提取兜底成功。
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	src := "package main\nfunc f(count int) int { return count + 1 }\n"
	s.docs["file:///p.gx"] = &document{Text: src}
	// character=9 指向 count（"func f(" 后，字节列；handleRequest 会做 UTF-16→字节，
	// 但这里直接调 rename，ASCII 行等价）
	res, e := s.rename([]byte(`{"textDocument":{"uri":"file:///p.gx"},"position":{"line":1,"character":9},"newName":"total"}`))
	if e != nil {
		t.Fatalf("参数 rename 不应报错: %v", e.Message)
	}
	we, ok := res.(WorkspaceEdit)
	if !ok {
		t.Fatalf("类型: %T", res)
	}
	edits := we.Changes["file:///p.gx"]
	if len(edits) != 2 {
		t.Fatalf("参数声明+使用应改 2 处，实际 %d: %+v", len(edits), edits)
	}
}
