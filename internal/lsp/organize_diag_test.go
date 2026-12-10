package lsp

import (
	"io"
	"strings"
	"testing"
)

// pull diagnostics（3.17）+ organizeImports codeAction 红测试。

func TestPullDiagnosticDesktop(t *testing.T) {
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	src := "package main\n\nfunc main() {\n\ts := 1\n\tvar g string = s\n\t_ = g\n}\n"
	s.docs["file:///pd.gx"] = &document{Text: src}
	res, e := s.pullDiagnostic([]byte(`{"textDocument":{"uri":"file:///pd.gx"}}`))
	if e != nil {
		t.Fatal(e.Message)
	}
	rep, ok := res.(DiagnosticReport)
	if !ok {
		t.Fatalf("类型: %T", res)
	}
	if rep.Kind != "full" || len(rep.Items) == 0 {
		t.Fatalf("报告: %+v", rep)
	}
	// 验证「类型不匹配」诊断存在且保留关键类型信息（int → string）。
	// 不断言英文原文 "cannot use"：Go 诊断消息已归一化为 GX 术语
	// （见 normalizeGoMessage），但归一化必须保留 int/string 类型名，
	// 否则用户无法从消息判断错在哪。归一化前后此断言均成立。
	found := false
	for _, it := range rep.Items {
		if strings.Contains(it.Message, "int") && strings.Contains(it.Message, "string") {
			found = true
		}
	}
	if !found {
		t.Fatalf("应含类型不匹配诊断（保留 int/string 类型信息）: %+v", rep.Items)
	}
}

func TestCodeActionOrganizeDesktop(t *testing.T) {
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	src := "package main\n\nimport \"strings\"\nimport \"fmt\"\n\nfunc main() { _, _ = strings.Builder{}, fmt.Println }\n"
	s.docs["file:///og.gx"] = &document{Text: src}
	res, e := s.codeAction([]byte(`{"textDocument":{"uri":"file:///og.gx"},"range":{"start":{"line":2,"character":0},"end":{"line":2,"character":0}},"context":{"diagnostics":[]}}`))
	if e != nil {
		t.Fatal(e.Message)
	}
	acts, ok := res.([]CodeAction)
	if !ok {
		t.Fatalf("类型: %T", res)
	}
	for _, a := range acts {
		if a.Kind == "source.organizeImports" {
			ed := a.Edit.Changes["file:///og.gx"][0]
			if strings.Contains(ed.NewText, `"fmt"`) && strings.Contains(ed.NewText, `"strings"`) {
				return
			}
		}
	}
	t.Fatalf("缺 organize 动作: %+v", acts)
}
