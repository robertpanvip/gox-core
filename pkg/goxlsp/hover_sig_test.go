package goxlsp

// hover_sig_test.go —— 浏览器端方法调用 hover 必须显示 go/types 真实签名。
// 与桌面 lsp 同步：gxcore 单文档符号表 TypeText 为空时，用 typedHover 补签名。

import (
	"strings"
	"testing"
)

const lspHoverSigSrc = "package foo\n\npub type Thing int\n\n" +
	"pub func (t Thing) DoWork(x int, y string) bool { return true }\n\n" +
	"func run() {\n\tvar t Thing\n\tt.DoWork(1, \"a\")\n}\n"

// 普通函数 hover 不应被误补成不完整的 `func`（selector 限定防回归）。
func TestLspPlainFuncHoverNoRegression(t *testing.T) {
	src := "package main\n\npub func Greet(x int) {}\nfunc main() { Greet(1) }\n"
	s := New()
	s.SetSource(src)
	line := strings.Split(src, "\n")[3]
	h := s.HoverAt(3, strings.LastIndex(line, "Greet")+1)
	if h == nil {
		t.Fatal("普通函数 hover 返回 nil")
	}
	if !strings.Contains(h.Contents.Value, "函数 Greet") {
		t.Fatalf("普通函数 hover 应保持符号表原文，得到 %q", h.Contents.Value)
	}
}

// 浏览器：方法调用 hover 应含真实参数 x int / y string 与返回 bool。
func TestLspMethodCallHoverShowsSignature(t *testing.T) {
	s := New()
	s.SetSource(lspHoverSigSrc)
	line := strings.Split(lspHoverSigSrc, "\n")[8]
	col := strings.Index(line, "DoWork") + 1
	h := s.HoverAt(8, col)
	if h == nil {
		t.Fatal("方法调用 hover 返回 nil")
	}
	val := h.Contents.Value
	for _, want := range []string{"x int", "y string", "bool"} {
		if !strings.Contains(val, want) {
			t.Fatalf("hover 应含真实签名 %q，得到 %q", want, val)
		}
	}
	if strings.Contains(val, "`函数 DoWork`") {
		t.Fatalf("hover 不应以 Doc 兜底冒充签名，得到 %q", val)
	}
}
