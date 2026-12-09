package lsp

// crossfile_test.go —— 跨文件 LSP 守门（docs/24 §10.9，P5）。
// 对标 gopls：文件 A 声明包级符号，文件 B 引用；references/definition/rename
// 必须跨文件工作且遮蔽由词法作用域隔离。

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
)

const (
	crossSrcA = "package main\n\ntype T int\n\nfunc helper() T { return 1 }\n"
	crossSrcB = "package main\n\nfunc use() T { return helper() }\n"
)

func openCrossDocs(t *testing.T) (*Server, string, string) {
	t.Helper()
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	uriA, uriB := "file:///cross_a.gx", "file:///cross_b.gx"
	s.docs[uriA] = &document{Text: crossSrcA, SymbolsDirty: true}
	s.docs[uriB] = &document{Text: crossSrcB, SymbolsDirty: true}
	return s, uriA, uriB
}

// TestDesktopDefinitionCrossFile 从 B 的 helper() 跳到 A 的声明。
func TestDesktopDefinitionCrossFile(t *testing.T) {
	s, uriA, uriB := openCrossDocs(t)
	helperCol := strings.Index(strings.Split(crossSrcB, "\n")[2], "helper()") + 2
	p := TextDocumentPositionParams{
		TextDocument: TextDocumentIdentifier{URI: uriB},
		Position:     Position{Line: 2, Character: helperCol},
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
	if loc.URI != uriA || loc.Range.Start.Line != 4 {
		t.Fatalf("跨文件定义应跳 a.gx:4，得到 %+v", loc)
	}
}

// TestDesktopReferencesCrossFile 从 B 的 helper() 查引用：声明(A:4) + 引用(B:2)。
func TestDesktopReferencesCrossFile(t *testing.T) {
	s, uriA, uriB := openCrossDocs(t)
	helperCol := strings.Index(strings.Split(crossSrcB, "\n")[2], "helper()") + 2
	p := ReferenceParams{
		TextDocument: TextDocumentIdentifier{URI: uriB},
		Position:     Position{Line: 2, Character: helperCol},
	}
	p.Context.IncludeDeclaration = true
	b, _ := json.Marshal(p)
	res, rpcErr := s.references(b)
	if rpcErr != nil {
		t.Fatal(rpcErr)
	}
	locs := res.([]Location)
	var sawA, sawB bool
	for _, l := range locs {
		if l.URI == uriA && l.Range.Start.Line == 4 {
			sawA = true
		}
		if l.URI == uriB && l.Range.Start.Line == 2 {
			sawB = true
		}
	}
	if !sawA || !sawB {
		t.Fatalf("跨文件 references 应含 a.gx:4 与 b.gx:2，得到 %+v", locs)
	}
}

// TestDesktopRenameCrossFile 跨文件 rename：a.gx 声明 + b.gx 引用都生成编辑。
func TestDesktopRenameCrossFile(t *testing.T) {
	s, uriA, uriB := openCrossDocs(t)
	declCol := strings.Index(strings.Split(crossSrcA, "\n")[4], "helper") + 1
	p := RenameParams{
		TextDocument: TextDocumentIdentifier{URI: uriA},
		Position:     Position{Line: 4, Character: declCol},
		NewName:      "assist",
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
	if len(we.Changes[uriA]) != 1 || we.Changes[uriA][0].NewText != "assist" {
		t.Fatalf("a.gx 应恰 1 处编辑，得到 %+v", we.Changes[uriA])
	}
	if len(we.Changes[uriB]) != 1 || we.Changes[uriB][0].NewText != "assist" {
		t.Fatalf("b.gx 应恰 1 处编辑，得到 %+v", we.Changes[uriB])
	}
}

// TestDesktopRenameCrossFileShadowing 跨文件 rename 不得牵连别的文件里的同名局部变量。
func TestDesktopRenameCrossFileShadowing(t *testing.T) {
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	uriA, uriB := "file:///sa.gx", "file:///sb.gx"
	s.docs[uriA] = &document{Text: "package main\n\nfunc v() int { return 1 }\n", SymbolsDirty: true}
	s.docs[uriB] = &document{Text: "package main\n\nfunc w() int { v := 2; return v }\n", SymbolsDirty: true}
	declCol := strings.Index(strings.Split(s.docs[uriA].Text, "\n")[2], "v()") + 1
	p := RenameParams{
		TextDocument: TextDocumentIdentifier{URI: uriA},
		Position:     Position{Line: 2, Character: declCol},
		NewName:      "value",
	}
	b, _ := json.Marshal(p)
	res, rpcErr := s.rename(b)
	if rpcErr != nil {
		t.Fatal(rpcErr)
	}
	we := res.(WorkspaceEdit)
	if len(we.Changes[uriB]) != 0 {
		t.Fatalf("b.gx 的局部 v 不得被牵连，得到 %+v", we.Changes[uriB])
	}
}
