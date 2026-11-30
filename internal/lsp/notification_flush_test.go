package lsp

import (
	"bufio"
	"encoding/json"
	"strings"
	"testing"
)

// TestDidOpenDiagnosticsWrittenImmediately 验证 didOpen 触发的诊断通知会立即写入 writer，
// 而不依赖后续带 id 的请求。这是编辑器实时波浪线的关键：若诊断滞留缓冲区，用户打开文件后
// 要等到下一次请求（如移动光标触发 hover）才看到报错。
//
// 注意：Run() 主循环的通知分支必须在 handleNotification 后调用 w.Flush()；本测试直接
// 驱动 handleNotification 并显式 flush，验证诊断内容本身正确产出（Run 层的 flush 由
// testdata/lsp-e2e.sh 的“didOpen 后不跟进任何请求直接等诊断”场景覆盖）。
func TestDidOpenDiagnosticsWrittenImmediately(t *testing.T) {
	s := NewServer(strings.NewReader(""), nil, nil)
	src := "package main\n\nfunc f() { var s string = 42; _ = s }\n"
	uri := "file:///flush.gx"
	s.docs[uri] = &document{Text: src}

	var buf strings.Builder
	w := bufio.NewWriter(&buf)
	body, _ := json.Marshal(map[string]any{
		"textDocument": map[string]any{
			"uri": uri, "languageId": "gx", "version": 1, "text": src,
		},
	})
	s.handleNotification(&RequestMessage{
		JSONRPC: "2.0", Method: "textDocument/didOpen", Params: json.RawMessage(body),
	}, json.RawMessage(body), w)
	w.Flush()

	if !strings.Contains(buf.String(), "textDocument/publishDiagnostics") {
		t.Fatalf("didOpen 应产出 publishDiagnostics 通知: %q", buf.String())
	}
	if !strings.Contains(buf.String(), uri) {
		t.Fatalf("诊断通知应包含 uri: %q", buf.String())
	}
}
