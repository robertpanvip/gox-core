package lsp

// renameerr_marker_test.go —— rename 负向场景对标 gopls rename/basic.txt errors.go。
//
// gopls errors.go 标记：
//   func _(x []int) {                          //@renameerr("_", "blank", `can't rename "_"`)
//       x = append(x, 1)                       //@renameerr("append", "blank", "built in and cannot be renamed")
//       x = nil                                //@renameerr("nil", "blank", "built in and cannot be renamed")
//       x = nil                                //@renameerr("x", "x", "old and new names are the same: x")
//       _ = 1                                  //@renameerr("1", "x", "no identifier found")
//
// 当前 GX rename 对 `_` / builtin / 数字会落到 wordAtPos+findIdentifierEdits 按名
// 全局替换兜底（只挡关键字），实测会把这些符号全改掉——损坏用户代码。本文件锁定
// 这些负向必须返回 RPC 错误、不产生任何编辑。同名 x→x 由 TestRenameMarkerSameName 覆盖。

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
)

func renameErrAt(t *testing.T, s *Server, uri string, line, char int, newName string) *RPCError {
	t.Helper()
	p := RenameParams{
		TextDocument: TextDocumentIdentifier{URI: uri},
		Position:     Position{Line: line, Character: char},
		NewName:      newName,
	}
	b, _ := json.Marshal(p)
	res, rpcErr := s.rename(b)
	if rpcErr == nil {
		t.Fatalf("期望 rename 报错，实际成功: res=%+v", res)
	}
	return rpcErr
}

func openRenameErrDoc(src string) (*Server, string, []string) {
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	uri := "file:///renameerr.gx"
	s.docs[uri] = &document{Text: src}
	return s, uri, strings.Split(src, "\n")
}

func TestRenameErrBlankIdentifier(t *testing.T) {
	src := `package main

func f() {
    x := 1
    _ = x
}
`
	s, uri, lines := openRenameErrDoc(src)
	e := renameErrAt(t, s, uri, 4, colOf(lines[4], "_", 1), "blank")
	if !strings.Contains(e.Message, `"_"`) {
		t.Fatalf("错误信息应指出不能重命名 \"_\"，得到: %s", e.Message)
	}
}

func TestRenameErrBuiltinAppend(t *testing.T) {
	src := `package main

func f() {
    x := append([]int{1}, 2)
    _ = x
}
`
	s, uri, lines := openRenameErrDoc(src)
	e := renameErrAt(t, s, uri, 3, colOf(lines[3], "append", 1), "zap")
	if !strings.Contains(e.Message, "built in") {
		t.Fatalf("错误信息应指出内建函数不能重命名，得到: %s", e.Message)
	}
}

func TestRenameErrBuiltinNil(t *testing.T) {
	src := `package main

func f() {
    var x = nil
    _ = x
}
`
	s, uri, lines := openRenameErrDoc(src)
	e := renameErrAt(t, s, uri, 3, colOf(lines[3], "nil", 1), "zap")
	if !strings.Contains(e.Message, "built in") {
		t.Fatalf("错误信息应指出内建符号不能重命名，得到: %s", e.Message)
	}
}

func TestRenameErrNonIdentifier(t *testing.T) {
	// gopls `_ = 1` 的光标落在数字 1 上 → "no identifier found"。
	src := `package main

func f() {
    _ = 1
}
`
	s, uri, lines := openRenameErrDoc(src)
	e := renameErrAt(t, s, uri, 3, colOf(lines[3], "1", 1), "x")
	if !strings.Contains(e.Message, "no identifier") {
		t.Fatalf("错误信息应指出无标识符，得到: %s", e.Message)
	}
}

func TestRenameErrShadowedBuiltinAllowed(t *testing.T) {
	// 反向守门：内建名被局部遮蔽时是合法符号，应能正常重命名（不能名单误伤）。
	src := `package main

func f() {
    len := 5
    _ = len
}
`
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	uri := "file:///renameerr_shadow_builtin.gx"
	s.docs[uri] = &document{Text: src}
	lines := strings.Split(src, "\n")
	p := RenameParams{
		TextDocument: TextDocumentIdentifier{URI: uri},
		Position:     Position{Line: 3, Character: colOf(lines[3], "len", 1)},
		NewName:      "length",
	}
	b, _ := json.Marshal(p)
	res, rpcErr := s.rename(b)
	if rpcErr != nil {
		t.Fatalf("被遮蔽的局部 len 应可重命名，却报错: %s", rpcErr.Message)
	}
	we, ok := res.(WorkspaceEdit)
	if !ok || len(we.Changes[uri]) == 0 {
		t.Fatalf("遮蔽 len 应产生编辑，实际 %+v", res)
	}
}
