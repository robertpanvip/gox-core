package lsp

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
)

// 跨函数返回值 + 方法调用跨包 receiver 的 LSP 端到端守门（docs/24 §10.14）。

const lspMethodPkg = "package foo\n\npub type Thing int\n\npub func (t Thing) DoWork() {}\n"
const lspMethodApp = "package app\n\nimport f \"mod.com/foo\"\n\nfunc makeThing() f.Thing { return 1 }\n\nfunc run() {\n    t := makeThing()\n    t.DoWork()\n}\n"

func openMethodDocs(t *testing.T) (*Server, string, string) {
	t.Helper()
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	uriPkg, uriApp := "file:///ml_foo.gx", "file:///ml_app.gx"
	s.docs[uriPkg] = &document{Text: lspMethodPkg, SymbolsDirty: true}
	s.docs[uriApp] = &document{Text: lspMethodApp, SymbolsDirty: true}
	return s, uriPkg, uriApp
}

func lspMethodPos(uri string) TextDocumentPositionParams {
	line := strings.Split(lspMethodApp, "\n")[8]
	return TextDocumentPositionParams{
		TextDocument: TextDocumentIdentifier{URI: uri},
		Position:     Position{Line: 8, Character: strings.Index(line, "DoWork")},
	}
}

func TestDesktopDefinitionCrossPackageMethod(t *testing.T) {
	s, uriPkg, uriApp := openMethodDocs(t)
	b, _ := json.Marshal(lspMethodPos(uriApp))
	res, rpcErr := s.definition(b)
	if rpcErr != nil {
		t.Fatal(rpcErr)
	}
	loc, ok := res.(Location)
	if !ok {
		t.Fatalf("definition 返回 %T，期望 Location", res)
	}
	if loc.URI != uriPkg || loc.Range.Start.Line != 4 {
		t.Fatalf("跨包方法定义应跳 foo.gx:4，得到 %+v", loc)
	}
}

func TestDesktopRenameCrossPackageMethod(t *testing.T) {
	s, uriPkg, uriApp := openMethodDocs(t)
	p := RenameParams{
		TextDocument: TextDocumentIdentifier{URI: uriApp},
		Position:     lspMethodPos(uriApp).Position,
		NewName:      "doWork",
	}
	b, _ := json.Marshal(p)
	res, rpcErr := s.rename(b)
	if rpcErr != nil {
		t.Fatal(rpcErr)
	}
	we, ok := res.(WorkspaceEdit)
	if !ok {
		t.Fatalf("rename 返回 %T，期望 WorkspaceEdit", res)
	}
	var sawPkg, sawApp bool
	for uri, edits := range we.Changes {
		for _, e := range edits {
			if e.NewText != "doWork" {
				t.Fatalf("rename 文本 = %q, want doWork", e.NewText)
			}
			if uri == uriPkg {
				sawPkg = true
			}
			if uri == uriApp {
				sawApp = true
			}
		}
	}
	if !sawPkg || !sawApp {
		t.Fatalf("跨包方法 rename 应改声明与调用点，得到 %+v", we.Changes)
	}
}
