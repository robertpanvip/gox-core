package lsp

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
)

// 点导入（import . "mod.com/foo"）裸名 LSP 端到端守门：
// definition / references / rename 都经 gxcore.Workspace 的点导入解析。

const lspDIPkgSrc = "package foo\n\npub func doFoo() {}\n"
const lspDIAppSrc = "package app\n\nimport . \"mod.com/foo\"\n\nfunc run() {\n    doFoo()\n}\n"

func openDIDocs(t *testing.T) (*Server, string, string) {
	t.Helper()
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	uriPkg, uriApp := "file:///foo.gx", "file:///app.gx"
	s.docs[uriPkg] = &document{Text: lspDIPkgSrc, SymbolsDirty: true}
	s.docs[uriApp] = &document{Text: lspDIAppSrc, SymbolsDirty: true}
	return s, uriPkg, uriApp
}

func diUsePos(uri string) TextDocumentPositionParams {
	line := strings.Split(lspDIAppSrc, "\n")[5]
	return TextDocumentPositionParams{
		TextDocument: TextDocumentIdentifier{URI: uri},
		Position:     Position{Line: 5, Character: strings.Index(line, "doFoo")},
	}
}

func TestDesktopDefinitionDotImport(t *testing.T) {
	s, uriPkg, uriApp := openDIDocs(t)
	b, _ := json.Marshal(diUsePos(uriApp))
	res, rpcErr := s.definition(b)
	if rpcErr != nil {
		t.Fatal(rpcErr)
	}
	loc, ok := res.(Location)
	if !ok {
		t.Fatalf("definition 返回 %T，期望 Location", res)
	}
	if loc.URI != uriPkg || loc.Range.Start.Line != 2 {
		t.Fatalf("点导入裸名应跳 foo.gx:2，得到 %+v", loc)
	}
}

func TestDesktopReferencesDotImport(t *testing.T) {
	s, _, uriApp := openDIDocs(t)
	p := ReferenceParams{
		TextDocument: TextDocumentIdentifier{URI: uriApp},
		Position:     diUsePos(uriApp).Position,
	}
	p.Context.IncludeDeclaration = true
	b, _ := json.Marshal(p)
	res, rpcErr := s.references(b)
	if rpcErr != nil {
		t.Fatal(rpcErr)
	}
	locs, ok := res.([]Location)
	if !ok {
		t.Fatalf("references 返回 %T，期望 []Location", res)
	}
	var sawApp bool
	for _, l := range locs {
		if l.URI == uriApp && l.Range.Start.Line == 5 {
			sawApp = true
		}
	}
	if !sawApp {
		t.Fatalf("点导入引用应含 app.gx:5，得到 %+v", locs)
	}
}

func TestDesktopRenameDotImport(t *testing.T) {
	s, uriPkg, uriApp := openDIDocs(t)
	p := RenameParams{
		TextDocument: TextDocumentIdentifier{URI: uriApp},
		Position:     diUsePos(uriApp).Position,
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
		t.Fatalf("点导入 rename 应同时改 foo.gx 声明与 app.gx 裸名，得到 %+v", we.Changes)
	}
}

func TestDesktopRenameDotImportFromDecl(t *testing.T) {
	s, uriPkg, uriApp := openDIDocs(t)
	line := strings.Split(lspDIPkgSrc, "\n")[2]
	p := RenameParams{
		TextDocument: TextDocumentIdentifier{URI: uriPkg},
		Position:     Position{Line: 2, Character: strings.Index(line, "doFoo")},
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
	var sawApp bool
	for uri, edits := range we.Changes {
		if uri == uriApp && len(edits) > 0 {
			sawApp = true
		}
	}
	if !sawApp {
		t.Fatalf("从声明发起 rename 应改 app.gx 点导入裸名，得到 %+v", we.Changes)
	}
}
