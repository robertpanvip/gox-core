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

// TestCompletionLowercasePrefix GX 小写写法必须可补全：规范「书写约定」
// 允许小写外部符号（upperFirst 还原），IDE 又按 label 大小写敏感过滤，
// 因此 fmt.p 必须能看到小写 println，否则小写前缀永远得不到提示。
func TestCompletionLowercasePrefix(t *testing.T) {
	items := typedCompletionScenario(t, "\tfmt.p", 6)
	if !hasLabel(items, "println") {
		var labels []string
		for _, it := range items {
			labels = append(labels, it.Label)
		}
		t.Fatalf("fmt.p 应含小写 println, got %d items: %v", len(items), labels)
	}
	for _, it := range items {
		if it.Label == "println" {
			if it.FilterText != "println" || it.InsertText != "println" {
				t.Fatalf("println 的 filterText/insertText 应为小写，实际 %q/%q", it.FilterText, it.InsertText)
			}
			if it.Data != "fmt.Println" {
				t.Fatalf("小写别名 Data 应指向 Go 真实符号 fmt.Println，实际 %q", it.Data)
			}
			return
		}
	}
}

// TestCompletionLowercaseGxStyle 大写拼写别名必须保留，且 GX 小写写法排在其前。
func TestCompletionLowercaseGxStyle(t *testing.T) {
	items := typedCompletionScenario(t, "\tfmt.", 5)
	if !hasLabel(items, "Println") || !hasLabel(items, "println") {
		t.Fatalf("fmt. 应同时含 Println 与 println, got %d items", len(items))
	}
	for i, it := range items {
		if it.Label == "println" {
			if it.SortText == "" || it.SortText[0] != '0' {
				t.Fatalf("小写 GX 写法应排在前面（sortText 以 0 开头），实际 %q", it.SortText)
			}
			return
		}
		if it.Label == "Println" {
			t.Fatalf("大写别名排在小写 GX 写法之前: index=%d", i)
		}
	}
}

// TestMemberSpelling 全大写缩写按规范保持原样，普通导出名首字母小写。
func TestMemberSpelling(t *testing.T) {
	cases := map[string]string{
		"Println": "println", "Sprintf": "sprintf", "URL": "URL",
		"StatusOK": "statusOK", "NewRequest": "newRequest", "Map": "map",
		"HTTP": "HTTP", "": "",
	}
	for in, want := range cases {
		if got := memberSpelling(in); got != want {
			t.Errorf("memberSpelling(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestCompletionEnumMembers 用户在 `color.` 触发补全必须列出枚举成员
// （red/green/blue 与 ColorRed 别名都要有）。此前转译产物是无效 Go `Color.`，
// 类型层 receiver 解析不到常量，列表只剩 String()→string 一个候选。
func TestCompletionEnumMembers(t *testing.T) {
	if runtime.GOROOT() == "" {
		t.Skip("无 GOROOT")
	}
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	src := "package main\n\npub enum color { red, green, blue }\n\nfunc main() {\n\tx := color.\n}\n"
	s.docs["file:///e.gx"] = &document{Text: src}
	res, rpcErr := s.completion([]byte(`{"textDocument":{"uri":"file:///e.gx"},"position":{"line":5,"character":10}}`))
	if rpcErr != nil {
		t.Fatal(rpcErr.Message)
	}
	list, ok := res.(CompletionList)
	if !ok {
		t.Fatalf("返回类型错误: %T", res)
	}
	gxSeen := map[string]bool{}
	for _, it := range list.Items {
		gxSeen[it.Label] = true
	}
	for _, want := range []string{"red", "green", "blue"} {
		if !gxSeen[want] {
			t.Fatalf("color. 补全应含小写成员 %s, got %v", want, labels(list.Items))
		}
	}
}

func labels(items []CompletionItem) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Label)
	}
	return out
}
