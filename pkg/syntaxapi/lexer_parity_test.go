package syntaxapi_test

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/syntax"
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// 阶段 C 对拍：syntaxapi 词法器与 syntax 词法器（阶段 F 前的过渡副本）
// 必须在所有 GX 语法形态上逐 token 等价，避免调用点改指新包后产物漂移。
func TestLexerParityWithSyntax(t *testing.T) {
	cases := []string{
		"",
		"package main",
		"var x int = 1 + 2 * 3",
		"a <<= b &^= c ... d := e == f != g <= h >= i && j || k <- l ++ m -- n += o",
		"sig count int = 0\nlet name = \"hi\"\n",
		"// 行注释\n/* 块注释 */\nvar y = 0.5e-3",
		"`raw string`\n`template ${x}`",
		"'a' '\\n' \"esc\\\"q\"",
		"if x < y { return a < b }",
		"<div class=\"x\">{name}<Card p={v} /></div>",
		"<>frag</>",
		"< if={cond}>{a}< else>{b}</>",
		"<><X if={ok}>{v}</></>",
		"// <img> in comment\n<div>// <fake>\n text</div>",
		"var t = Type{a: 1, b: [2,3]}",
		"\r\nwin\r\nlines\r\n",
		"中文标识符 = 值",
		"unterminated /* never closed",
		`unterminated " string`,
	}
	for i, src := range cases {
		a := syntax.New(src).AllTokens()
		b := syntaxapi.New(src).AllTokens()
		if len(a) != len(b) {
			t.Fatalf("case %d %q: token 数量 %d != %d", i, src, len(a), len(b))
		}
		for j := range a {
			if a[j] != b[j] {
				t.Fatalf("case %d %q token[%d]: syntax=%+v syntaxapi=%+v", i, src, j, a[j], b[j])
			}
		}
	}
}

// 仅比较两版词法器的未闭合诊断：syntaxapi 导出 ScanUnterminated，
// syntax 侧通过公开 API 间接获得同类诊断，这里直接验证 syntaxapi 侧形态。
func TestScanUnterminated(t *testing.T) {
	cases := []struct {
		src      string
		wantCode string
	}{
		{"var x = /* oops", "unterminated-comment"},
		{"var x = \"oops\n", "unterminated-string"},
		{"var x = `oops", "unterminated-string"},
	}
	for _, c := range cases {
		diags := syntaxapi.ScanUnterminated(c.src)
		if len(diags) == 0 {
			t.Fatalf("%q: 期望诊断 %s, 实得空", c.src, c.wantCode)
		}
		if diags[0].Code != c.wantCode {
			t.Errorf("%q: code=%q want %q", c.src, diags[0].Code, c.wantCode)
		}
	}
}
