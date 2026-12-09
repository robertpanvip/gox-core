package lsp

// crosspackage_test.go —— 跨包 selector LSP 守门（docs/24 §10.11，P6）。
// 对标 gopls definition/import.txt：消费方 import 别名后 imp.Sym 调用，
// definition/references/rename 必须跨包解析到被导入包的 pub 声明。

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
)

const (
	cpPkgSrc = "package foo\n\n// DoFoo doc\npub func doFoo() {}\n"
	cpAppSrc = "package app\n\nimport myfoo \"mod.com/foo\"\n\nfunc run() {\n    myfoo.doFoo()\n}\n"
)

func openCrossPkgDocs(t *testing.T) (*Server, string, string) {
	t.Helper()
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	uriPkg, uriApp := "file:///crosspkg_foo.gx", "file:///crosspkg_app.gx"
	s.docs[uriPkg] = &document{Text: cpPkgSrc, SymbolsDirty: true}
	s.docs[uriApp] = &document{Text: cpAppSrc, SymbolsDirty: true}
	return s, uriPkg, uriApp
}

func cpDoFooCol() int {
	return strings.Index(strings.Split(cpAppSrc, "\n")[5], "doFoo")
}

// TestDesktopDefinitionCrossPackage imp.Sym 跨包跳定义。
func TestDesktopDefinitionCrossPackage(t *testing.T) {
	s, uriPkg, uriApp := openCrossPkgDocs(t)
	p := TextDocumentPositionParams{
		TextDocument: TextDocumentIdentifier{URI: uriApp},
		Position:     Position{Line: 5, Character: cpDoFooCol()},
	}
	b, _ := json.Marshal(p)
	res, rpcErr := s.definition(b)
	if rpcErr != nil {
		t.Fatal(rpcErr)
	}
	loc, ok := res.(Location)
	if !ok {
		t.Fatalf("definition 返回 %T，期望 Location", res)
	}
	if loc.URI != uriPkg || loc.Range.Start.Line != 3 {
		t.Fatalf("跨包定义应跳 foo.gx:3，得到 %+v", loc)
	}
}

// TestDesktopReferencesCrossPackage imp.Sym 跨包查引用。
func TestDesktopReferencesCrossPackage(t *testing.T) {
	s, _, uriApp := openCrossPkgDocs(t)
	p := ReferenceParams{
		TextDocument: TextDocumentIdentifier{URI: uriApp},
		Position:     Position{Line: 5, Character: cpDoFooCol()},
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
		t.Fatalf("跨包引用应含 app.gx:5，得到 %+v", locs)
	}
}

// TestDesktopRenameCrossPackage imp.Sym 跨包 rename：声明 + selector 都改。
func TestDesktopRenameCrossPackage(t *testing.T) {
	s, uriPkg, uriApp := openCrossPkgDocs(t)
	p := RenameParams{
		TextDocument: TextDocumentIdentifier{URI: uriApp},
		Position:     Position{Line: 5, Character: cpDoFooCol()},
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
		t.Fatalf("跨包 rename 应同时改 foo.gx 声明与 app.gx selector，得到 %+v", we.Changes)
	}
}
