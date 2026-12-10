package gxcore

// methodsig_bykey_test.go 的 gxcore 集成：方法调用 hover 的类型文本必须
// 走 go/types 底座给出真实签名（参数/返回），不再只显示硬编码空壳 `func (pkg.T) m()`。
// 底座失败时保留原兜底文本，零行为回归。

import (
	"strings"
	"testing"
)

const mhSrc = "package foo\n\npub type Thing int\n\n" +
	"pub func (t Thing) DoWork(x int, y string) bool { return true }\n\n" +
	"func run() {\n\tvar t Thing\n\tt.DoWork(1, \"a\")\n}\n"

// 方法调用 hover 应显示真实签名：参数 x int, y string 与返回 bool 都要在，
// 且保留原有的 `func (foo.Thing) DoWork` 展示前缀（samepkg 测试已锁定）。
func TestMethodHoverUsesRealSignature(t *testing.T) {
	w := NewWorkspace([]WSDoc{{URI: "file:///mh.gx", Src: mhSrc}})
	h := w.Hover("file:///mh.gx", 8, strings.Index(strings.Split(mhSrc, "\n")[8], "DoWork")+1)
	if h == nil {
		t.Fatal("方法调用 hover 返回 nil")
	}
	// 前缀保留。
	if !strings.Contains(h.TypeText, "foo.Thing") {
		t.Fatalf("TypeText 应保留 foo.Thing 前缀，得到 %q", h.TypeText)
	}
	// 真实参数/返回：这些是硬编码空壳签名里没有的。
	for _, want := range []string{"x int", "y string", "bool"} {
		if !strings.Contains(h.TypeText, want) {
			t.Fatalf("TypeText 应含真实签名 %q，得到 %q", want, h.TypeText)
		}
	}
	// 不再是空壳 `DoWork()`。
	if strings.Contains(h.TypeText, "DoWork()") {
		t.Fatalf("TypeText 不应是空壳 DoWork()，得到 %q", h.TypeText)
	}
}

// 方法声明处的 hover 走符号表（TypeText 可能为空），不应受本改动影响而崩溃。
func TestMethodDeclHoverStillWorks(t *testing.T) {
	w := NewWorkspace([]WSDoc{{URI: "file:///mh2.gx", Src: mhSrc}})
	line := strings.Split(mhSrc, "\n")[4] // "pub func (t Thing) DoWork..."
	h := w.Hover("file:///mh2.gx", 4, strings.Index(line, "DoWork")+1)
	if h == nil {
		t.Fatal("方法声明 hover 不应返回 nil")
	}
	if h.Name != "DoWork" {
		t.Fatalf("hover name = %q, want DoWork", h.Name)
	}
}
