package lsp

import (
	"io"
	"strings"
	"testing"
)

// P3：桌面 LSP 定义跳转改调 gxcore 统一核心后，遮蔽场景应解析到内层声明，
// 而非旧符号表「按名字取首个」跳到包级 var。
func TestDefinitionShadowingViaGxcore(t *testing.T) {
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	src := `package main

var x = 100
func outer() {
    x := 7
    y := x
    _ = y
}
`
	s.docs["file:///s.gx"] = &document{Text: src}
	// 第 5 行 "    y := x"，光标落在右侧 x（字节列 9）。
	res, rpcErr := s.definition([]byte(`{"textDocument":{"uri":"file:///s.gx"},"position":{"line":5,"character":9}}`))
	if rpcErr != nil {
		t.Fatal(rpcErr.Message)
	}
	loc, ok := res.(Location)
	if !ok {
		t.Fatalf("返回类型: %T", res)
	}
	if loc.Range.Start.Line != 4 {
		t.Fatalf("遮蔽 x 应跳到第 4 行局部 := 声明，实际第 %d 行", loc.Range.Start.Line)
	}
}

// P3：同名多处声明时，调用点应跳到词法作用域内的声明（旧符号表按名首个会跳错）。
func TestDefinitionUsesGxcoreNotNameFirst(t *testing.T) {
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	src := `package main

pub func Greet() {}
func scope() {
    Greet()
}
`
	s.docs["file:///g.gx"] = &document{Text: src}
	res, rpcErr := s.definition([]byte(`{"textDocument":{"uri":"file:///g.gx"},"position":{"line":4,"character":6}}`))
	if rpcErr != nil {
		t.Fatal(rpcErr.Message)
	}
	loc, ok := res.(Location)
	if !ok {
		t.Fatalf("返回类型: %T", res)
	}
	if loc.Range.Start.Line != 2 {
		t.Fatalf("Greet 调用应跳到第 2 行声明，实际第 %d 行", loc.Range.Start.Line)
	}
}
