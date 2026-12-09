package lsp

// rename_marker_test.go —— rename 对标 gopls rename/*.txt。
//
// gopls rename/basic.txt + shadow：遮蔽符号的 rename 只改词法作用域内的声明与
// 引用；同名但不同作用域的符号不得被误改。P4 前本路径走符号表按名全局替换，
// 会把包级同名符号一起改掉（损坏用户代码），现改走 gxcore 精确边。

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
)

func renameAt(t *testing.T, s *Server, uri string, src string, line, char int, newName string) WorkspaceEdit {
	t.Helper()
	p := RenameParams{
		TextDocument: TextDocumentIdentifier{URI: uri},
		Position:     Position{Line: line, Character: char},
		NewName:      newName,
	}
	body, _ := json.Marshal(p)
	res, rpcErr := s.rename(body)
	if rpcErr != nil {
		t.Fatal(rpcErr.Message)
	}
	we, ok := res.(WorkspaceEdit)
	if !ok {
		t.Fatalf("rename 返回类型: %T", res)
	}
	return we
}

func TestRenameMarkerShadowing(t *testing.T) {
	// 对标 gopls references/shadow.txt 的 rename 版本。
	src := `package main

var x = 100
func outer() {
    x := 7
    _ = x
}
func other() { _ = x }
`
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	uri := "file:///rename_shadow.gx"
	s.docs[uri] = &document{Text: src}
	we := renameAt(t, s, uri, src, 4, 4, "y") // 局部 x 声明

	edits := we.Changes[uri]
	if len(edits) != 2 {
		t.Fatalf("遮蔽局部 x 应恰有 2 处编辑（声明+内层引用），得到 %d: %+v", len(edits), edits)
	}
	for _, e := range edits {
		ln := e.Range.Start.Line
		if ln != 4 && ln != 5 {
			t.Fatalf("rename 误改了非本作用域的行 %d，编辑: %+v", ln, e)
		}
		if e.NewText != "y" {
			t.Fatalf("新名 = %q, want y", e.NewText)
		}
	}
	// 包级 x（第 2/7 行）必须原样保留。
	for _, e := range edits {
		line := strings.Split(src, "\n")[e.Range.Start.Line]
		if strings.Contains(line, "var x") || strings.Contains(line, "other()") {
			t.Fatalf("包级同名 x 被误改: line %d %q", e.Range.Start.Line, line)
		}
	}
}

func TestRenameMarkerFromReference(t *testing.T) {
	// gopls rename：从任意引用处发起，也应精确改到声明+全部引用。
	src := `func A() {}
func B() { A(); A() }
`
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	uri := "file:///rename_ref.gx"
	s.docs[uri] = &document{Text: src}
	we := renameAt(t, s, uri, src, 1, 11, "C") // 第一次 A() 调用（列 11）
	edits := we.Changes[uri]
	if len(edits) != 3 {
		t.Fatalf("应改声明+2 处调用共 3 处，得到 %d: %+v", len(edits), edits)
	}
	for _, e := range edits {
		if e.NewText != "C" {
			t.Fatalf("新名 = %q, want C", e.NewText)
		}
	}
}

func TestRenameMarkerSameName(t *testing.T) {
	// gopls renameerr：新旧同名 → 空编辑（无实际变更）。
	src := "package main\nfunc A() {}\nfunc B() { A() }\n"
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	uri := "file:///rename_same.gx"
	s.docs[uri] = &document{Text: src}
	we := renameAt(t, s, uri, src, 1, 5, "A")
	if len(we.Changes[uri]) != 0 {
		t.Fatalf("同名 rename 应返回空编辑，得到 %+v", we.Changes[uri])
	}
}
