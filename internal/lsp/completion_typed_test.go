package lsp

import (
	"io"
	"runtime"
	"strings"
	"testing"
)

// TestCompletionTypedMember 桌面 LSP 点号补全走类型层：b.（*strings.Replacer）
// 应含 Replace。依赖本机 GOROOT 源码（与 embed 无关，桌面天然可用）。
func TestCompletionTypedMember(t *testing.T) {
	gr := runtime.GOROOT()
	if gr == "" {
		t.Skip("无 GOROOT")
	}
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	src := "package main\n\nimport \"strings\"\n\nfunc f() {\n\tb := strings.NewReplacer()\n\tb.\n\t_ = b\n}\n"
	s.docs["file:///t.gx"] = &document{Text: src}
	res, rpcErr := s.completion([]byte(`{"textDocument":{"uri":"file:///t.gx"},"position":{"line":6,"character":3}}`))
	if rpcErr != nil {
		t.Fatal(rpcErr.Message)
	}
	list, ok := res.(CompletionList)
	if !ok {
		t.Fatalf("返回类型错误: %T", res)
	}
	for _, it := range list.Items {
		if it.Label == "Replace" {
			return
		}
	}
	t.Fatalf("桌面 b. 应含 Replace, got %d items", len(list.Items))
}

// typedCompletionScenario 按真实编辑场景请求补全（经 s.completion 全链路）。
func typedCompletionScenario(t *testing.T, line string, char int) []CompletionItem {
	t.Helper()
	gr := runtime.GOROOT()
	if gr == "" {
		t.Skip("无 GOROOT")
	}
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	src := "package main\n\nimport \"fmt\"\n\nfunc main() {\n" + line + "\n}\n"
	s.docs["file:///t.gx"] = &document{Text: src}
	res, rpcErr := s.completion([]byte(
		`{"textDocument":{"uri":"file:///t.gx"},"position":{"line":5,"character":` +
			itoa(char) + `}}`))
	if rpcErr != nil {
		t.Fatal(rpcErr.Message)
	}
	list, ok := res.(CompletionList)
	if !ok {
		t.Fatalf("返回类型错误: %T", res)
	}
	return list.Items
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	b := []byte{}
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func hasLabel(items []CompletionItem, name string) bool {
	for _, it := range items {
		if it.Label == name {
			return true
		}
	}
	return false
}

// TestCompletionWhileTypingEmptyMember 正在输入 `fmt.`（点号后为空、转译 InvalidGo）
// 也必须出候选——此前直接放弃回退关键字列表，fmt. 无任何成员提示。
func TestCompletionWhileTypingEmptyMember(t *testing.T) {
	items := typedCompletionScenario(t, "\tfmt.", 5)
	if !hasLabel(items, "Println") {
		t.Fatalf("fmt.(空) 应含 Println, got %d items", len(items))
	}
}

// TestCompletionWhileTypingPrefix 点号后已敲前缀（`fmt.P`，光标在 P 后）同样出候选。
func TestCompletionWhileTypingPrefix(t *testing.T) {
	items := typedCompletionScenario(t, "\tfmt.P", 6)
	if !hasLabel(items, "Println") {
		t.Fatalf("fmt.P 应含 Println, got %d items", len(items))
	}
}
