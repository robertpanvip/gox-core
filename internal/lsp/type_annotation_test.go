package lsp

// type_annotation_test.go —— 类型标注的语义守门（对标 gopls definition/nearby.txt）。
//
// parser 为 `var x *T` 的类型标注建 NIdentExpr 引用节点后：
//   - definition 从 `*` 应跳到 type T 声明（nearby 语义）；
//   - rename/highlight 的编辑范围必须精确落在类型名 T，不能把 `*T` 整段替换
//     （否则 `var b *T` rename 成 `*Foo` 时会破坏指针语义）。
// 这两者的分离正是 gopls「跳转用语义对象、编辑用 token 位置」的范式。

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
)

func typeAnnotationServer(src string) (*Server, string) {
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	uri := "file:///type_annotation.gx"
	s.docs[uri] = &document{Text: src}
	return s, uri
}

func TestDesktopDefinitionNearbyStar(t *testing.T) {
	// 对标 gopls nearby.txt：光标在 `*T` 的 '*'（line4 col6）应跳到 type T（line2）。
	src := "package main\n\ntype T int\n\nvar _ *T\n"
	s, uri := typeAnnotationServer(src)
	res, rpcErr := s.definition(positionBody(uri, 4, 6))
	if rpcErr != nil {
		t.Fatal(rpcErr.Message)
	}
	loc, ok := res.(Location)
	if !ok {
		t.Fatalf("返回类型 %T", res)
	}
	if loc.Range.Start.Line != 2 || loc.Range.Start.Character != 5 {
		t.Fatalf("definition('*') = (%d,%d)，期望 type T@(2,5)",
			loc.Range.Start.Line, loc.Range.Start.Character)
	}
}

func TestDesktopRenameTypeAnnotationPrecise(t *testing.T) {
	// 类型 rename 的编辑范围必须精确落在 T（col7-8），不能含 `*` 前缀（col6）。
	src := "package main\n\ntype T int\n\nvar b *T\n"
	s, uri := typeAnnotationServer(src)
	p := RenameParams{
		TextDocument: TextDocumentIdentifier{URI: uri},
		Position:     Position{Line: 4, Character: 7}, // 光标在 T
		NewName:      "Foo",
	}
	b, _ := json.Marshal(p)
	res, rpcErr := s.rename(b)
	if rpcErr != nil {
		t.Fatal(rpcErr.Message)
	}
	we, ok := res.(WorkspaceEdit)
	if !ok {
		t.Fatalf("返回类型 %T", res)
	}
	edits := we.Changes[uri]
	if len(edits) != 2 {
		t.Fatalf("应改 type 声明 + 类型引用共 2 处，得到 %d: %+v", len(edits), edits)
	}
	for _, e := range edits {
		line := strings.Split(src, "\n")[e.Range.Start.Line]
		if strings.Contains(line, "var b") {
			// `var b *T`：T 在 col7-8，编辑不得从 col6（`*`）开始。
			if e.Range.Start.Character != 7 || e.Range.End.Character != 8 {
				t.Fatalf("类型引用编辑范围 = [%d,%d)，期望 [7,8)（精确落在 T，不含 '*'）: %+v",
					e.Range.Start.Character, e.Range.End.Character, e)
			}
		}
		if e.NewText != "Foo" {
			t.Fatalf("新名 = %q, want Foo", e.NewText)
		}
	}
}
