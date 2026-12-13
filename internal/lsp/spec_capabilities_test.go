package lsp_test

// 编辑器能力逐项验收：真实 gox-lsp 进程 + stdio 协议帧，覆盖规范里
// 「补全 / 跳转 / 悬停类型」承诺的场景。
//
// 与 spec_examples_test.go（转译层）互补：这里验的是 IDE 里真正按
// Ctrl+Space / Ctrl+Click / 悬停时拿到的结果。

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

type capCase struct {
	name  string
	kind  string // completion | hover | definition
	src   string
	line  int // 0 基
	col   int // 光标位置（0 基，指向字符之后）
	want  string
	want2 string // definition 的第二段期望（行号等），可选
}

var capCases = []capCase{
	// ---- 补全：外部包成员 / 前缀 / 字段 / import 路径 ----
	{"§4: fmt. 点后空补全", "completion", specSrc(
		`package main`, `import "fmt"`, `func main() {`, `    fmt.`, `}`,
	), 3, 8, "Println", ""},
	{"§4: fmt.P 已敲前缀补全", "completion", specSrc(
		`package main`, `import "fmt"`, `func main() {`, `    fmt.P`, `}`,
	), 3, 9, "Println", ""},
	{"§4: fmt.println 小写写法补全", "completion", specSrc(
		`package main`, `import "fmt"`, `func main() {`, `    fmt.s`, `}`,
	), 3, 9, "Sprintf", ""},
	{"§4: strings.Builder 类型补全", "completion", specSrc(
		`package main`, `import "strings"`, `func main() {`, `    var b strings.`, `}`,
	), 3, 18, "Builder", ""},
	{"§4: http.NewRequest 补全", "completion", specSrc(
		`package main`, `import "net/http"`, `func main() {`, `    http.`, `}`,
	), 3, 9, "NewRequest", ""},
	{"§4: 字段补全 r.URL", "completion", specSrc(
		`package main`, `import "net/http"`,
		`func main() {`, `    r, _ := http.NewRequest("GET", "http://x", nil)`, `    r.`, `}`,
	), 4, 6, "URL", ""},
	{"§12: import 路径补全", "completion", specSrc(
		`package main`, `import "str`, `func main() {}`,
	), 1, 11, "strconv", ""},
	{"§1: 本地 pub 符号补全", "completion", specSrc(
		`package main`, `pub func Greet() {}`, `func main() {`, `    Gree`, `}`,
	), 3, 8, "Greet", ""},
	{"§2: enum 生成常量补全", "completion", specSrc(
		`package main`, `pub enum color { red, green, blue }`, `func main() {`, `    Colo`, `}`,
	), 3, 8, "ColorRed", ""},
	{"§9: struct 字段补全", "completion", specSrc(
		`package main`, `type P struct { Name string; Age int }`, `func main() {`, `    p := P{}`, `    p.`, `}`,
	), 4, 6, "Name", "p_Name"}, // want2: pubonly 转译缓存生效时为 p_Name（GX 书写名 / Go 产物名二者皆可）
	{"§5: 集合链式方法补全", "completion", specSrc(
		`package main`, `func main() {`, `    xs := []int{1, 2}`, `    xs.`, `}`,
	), 3, 7, "Map", ""},

	// ---- 跳转：外部 std 符号走 GOROOT，本地符号回 .gx 定义行 ----
	{"§4: fmt.Println 跳转到 GOROOT", "definition", specSrc(
		`package main`, `import "fmt"`, `func main() {`, `    fmt.Println("x")`, `}`,
	), 3, 12, "/fmt/print.go", ""},
	{"§4: http.StatusOK 跳转", "definition", specSrc(
		`package main`, `import "net/http"`, `func main() {`, `    println(http.StatusOK)`, `}`,
	), 3, 22, "/net/http/status.go", ""},
	{"§1: 本地 pub 函数跳转", "definition", specSrc(
		`package main`, `pub func Greet() {}`, `func main() {`, `    Greet()`, `}`,
	), 3, 7, "specN.gx", "1"},

	// ---- 悬停类型：标准库签名 / 本地符号 ----
	{"§4: fmt.Println 签名悬停", "hover", specSrc(
		`package main`, `import "fmt"`, `func main() {`, `    fmt.Println("x")`, `}`,
	), 3, 12, "Println", "func(a ...any) (n int, err error)"},
	{"§4: strconv.Itoa 签名悬停", "hover", specSrc(
		`package main`, `import "strconv"`, `func main() {`, `    println(strconv.Itoa(1))`, `}`,
	), 3, 22, "Itoa", "func(i int) string"},
	{"§1: 本地 pub 符号悬停", "hover", specSrc(
		`package main`, `pub func Greet() {}`, `func main() {`, `    Greet()`, `}`,
	), 3, 7, "Greet", ""},
}

func capResult(t *testing.T, resp map[string]any) map[string]any {
	t.Helper()
	if resp["error"] != nil {
		t.Fatalf("LSP 返回错误: %v", resp["error"])
	}
	m, ok := resp["result"].(map[string]any)
	if !ok {
		// definition 无目标时服务端正统返回 null；交给具体断言给出可读失败信息。
		return map[string]any{}
	}
	return m
}

func TestSpecEditorCapabilities(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	p := startLSP(t)

	initRes, err := p.request(ctx, "initialize", map[string]any{
		"processId": nil, "rootUri": nil, "capabilities": map[string]any{},
	})
	if err != nil {
		t.Fatalf("initialize 失败: %v", err)
	}
	capResult(t, initRes)
	if err := p.notify("initialized", map[string]any{}); err != nil {
		t.Fatal(err)
	}

	for i, tc := range capCases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			uri := fmt.Sprintf("file:///acceptance/spec%d.gx", i)
			// 各用例是互不相关的示例片段：独立 package 隔离成单文档工作区，
			// 避免同包同名声明（如 3 份 Greet）在工作区拼接后互相污染。
			text := strings.Replace(tc.src, "package main", fmt.Sprintf("package cap%d", i), 1)
			want := strings.ReplaceAll(tc.want, "specN", fmt.Sprintf("spec%d", i))
			if err := p.notify("textDocument/didOpen", map[string]any{
				"textDocument": map[string]any{
					"uri": uri, "languageId": "gox", "version": 1, "text": text,
				},
			}); err != nil {
				t.Fatal(err)
			}
			params := map[string]any{
				"textDocument": map[string]any{"uri": uri},
				"position":     map[string]any{"line": tc.line, "character": tc.col},
			}

			switch tc.kind {
			case "completion":
				resp, err := p.request(ctx, "textDocument/completion", params)
				if err != nil {
					t.Fatalf("completion 请求失败: %v", err)
				}
				result := capResult(t, resp)
				items, ok := result["items"].([]any)
				if !ok {
					t.Fatalf("completion items 形状错误: %v", result)
				}
				labels := make([]string, 0, len(items))
				found := false
				for _, raw := range items {
					it, ok := raw.(map[string]any)
					if !ok {
						continue
					}
					label, _ := it["label"].(string)
					labels = append(labels, label)
					if label == want || (tc.want2 != "" && label == tc.want2) {
						found = true
					}
				}
				if !found {
					t.Fatalf("补全候选缺 %q，实际 %d 项: %v", want, len(items), labels)
				}

			case "definition":
				resp, err := p.request(ctx, "textDocument/definition", params)
				if err != nil {
					t.Fatalf("definition 请求失败: %v", err)
				}
				result := capResult(t, resp)
				gotURI, _ := result["uri"].(string)
				if !strings.Contains(gotURI, want) {
					t.Fatalf("跳转目标错误: 期望 URI 含 %q，实际 %q（结果 %v）", want, gotURI, result)
				}
				if tc.want2 != "" {
					rng, _ := result["range"].(map[string]any)
					start, _ := rng["start"].(map[string]any)
					line, _ := start["line"].(float64)
					if fmt.Sprint(int(line)) != tc.want2 {
						t.Fatalf("跳转行号错误: 期望 %s，实际 %d", tc.want2, int(line))
					}
				}

			case "hover":
				resp, err := p.request(ctx, "textDocument/hover", params)
				if err != nil {
					t.Fatalf("hover 请求失败: %v", err)
				}
				result := capResult(t, resp)
				contents, _ := result["contents"].(map[string]any)
				value, _ := contents["value"].(string)
				if !strings.Contains(value, want) {
					t.Fatalf("悬停缺 %q: %q", want, value)
				}
				if tc.want2 != "" && !strings.Contains(value, tc.want2) {
					t.Fatalf("悬停类型签名缺 %q: %q", tc.want2, value)
				}

			default:
				t.Fatalf("未知能力类型 %s", tc.kind)
			}
			p.drain() // didOpen 触发的诊断通知不属于本用例
		})
	}
}
