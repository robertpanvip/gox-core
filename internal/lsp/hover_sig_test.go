package lsp

// hover_sig_test.go —— 方法调用 hover 必须显示 go/types 真实签名（参数/返回），
// 不再只显示 "函数 DoWork" 这种无签名文本。gxcore 单文档符号表的 TypeText 为空时，
// 用 typecheck 底座的 typedHover 补齐真实签名。

import (
	"strings"
	"testing"
)

const hoverSigSrc = "package foo\n\npub type Thing int\n\n" +
	"pub func (t Thing) DoWork(x int, y string) bool { return true }\n\n" +
	"func run() {\n\tvar t Thing\n\tt.DoWork(1, \"a\")\n}\n"

// 桌面：方法调用 hover 应含真实参数 x int / y string 与返回 bool。
func TestDesktopMethodCallHoverShowsSignature(t *testing.T) {
	s, uri := openDoc(hoverSigSrc)
	line := strings.Split(hoverSigSrc, "\n")[8]
	h, rpcErr := s.hover(positionBody(uri, 8, strings.Index(line, "DoWork")+1))
	if rpcErr != nil {
		t.Fatal(rpcErr.Message)
	}
	hover, ok := h.(Hover)
	if !ok {
		t.Fatalf("返回类型 %T", h)
	}
	val := hover.Contents.Value
	for _, want := range []string{"x int", "y string", "bool"} {
		if !strings.Contains(val, want) {
			t.Fatalf("hover 应含真实签名 %q，得到 %q", want, val)
		}
	}
	if strings.Contains(val, "`函数 DoWork`") {
		t.Fatalf("hover 不应以 Doc 兜底冒充签名，得到 %q", val)
	}
}

// 普通函数 hover 不应被误补成不完整的 `func`（selector 限定防回归）。
func TestDesktopPlainFuncHoverNoRegression(t *testing.T) {
	src := "package main\n\npub func Greet(x int) {}\nfunc main() { Greet(1) }\n"
	s, uri := openDoc(src)
	line := strings.Split(src, "\n")[3]
	h, rpcErr := s.hover(positionBody(uri, 3, strings.LastIndex(line, "Greet")+1))
	if rpcErr != nil {
		t.Fatal(rpcErr.Message)
	}
	hover, ok := h.(Hover)
	if !ok {
		t.Fatalf("返回类型 %T", h)
	}
	val := hover.Contents.Value
	if !strings.Contains(val, "函数 Greet") {
		t.Fatalf("普通函数 hover 应保持符号表原文，得到 %q", val)
	}
}

// 方法声明处 hover 保持原行为（符号表有 Detail），不回归。
func TestDesktopMethodDeclHoverUnchanged(t *testing.T) {
	s, uri := openDoc(hoverSigSrc)
	line := strings.Split(hoverSigSrc, "\n")[4]
	h, rpcErr := s.hover(positionBody(uri, 4, strings.Index(line, "DoWork")+1))
	if rpcErr != nil {
		t.Fatal(rpcErr.Message)
	}
	hover, ok := h.(Hover)
	if !ok {
		t.Fatalf("返回类型 %T", h)
	}
	if !strings.Contains(hover.Contents.Value, "DoWork") {
		t.Fatalf("声明 hover 应含 DoWork，得到 %q", hover.Contents.Value)
	}
}
