package lsp

// didchange_dedup_test.go —— 性能调研阶段 1：LSP didChange 无变化去重。
//
// 编辑器常对同一文本重发 didChange（格式化、自动保存、光标移动附带的全量同步）。
// 旧实现每次都 wsStamp++，使下一次跨文件查询触发整个 Workspace 全量重建。
// 同文本的 didChange 语义幂等，必须完全短路：不递增 wsStamp、不重发诊断、
// 不调度 deep 检查。用 wsStamp 与 writer 输出作为"是否发生无效工作"的探针。

import (
	"bufio"
	"encoding/json"
	"strings"
	"testing"
)

// sendDidChange 直接驱动 handleNotification，返回本次写出的诊断通知文本与完成后的 wsStamp。
func sendDidChange(s *Server, uri, text string) (string, uint64) {
	body, _ := json.Marshal(map[string]any{
		"textDocument":   map[string]any{"uri": uri, "version": 2},
		"contentChanges": []map[string]any{{"text": text}},
	})
	var buf strings.Builder
	w := bufio.NewWriter(&buf)
	s.handleNotification(&RequestMessage{
		JSONRPC: "2.0", Method: "textDocument/didChange", Params: json.RawMessage(body),
	}, json.RawMessage(body), w)
	_ = w.Flush()
	return buf.String(), s.wsStamp
}

func TestDidChangeSameTextShortCircuits(t *testing.T) {
	s := NewServer(strings.NewReader(""), nil, nil)
	uri := "file:///dedup.gx"
	src := "package main\npub func F(){}\n"
	s.docs[uri] = &document{Text: src}

	before := s.wsStamp
	out, _ := sendDidChange(s, uri, src)
	if s.wsStamp != before {
		t.Fatalf("同文本 didChange 不应递增 wsStamp: before=%d after=%d", before, s.wsStamp)
	}
	if out != "" {
		t.Fatalf("同文本 didChange 不应产出诊断通知, got %q", out)
	}
}

func TestDidChangeChangedTextStillInvalidates(t *testing.T) {
	s := NewServer(strings.NewReader(""), nil, nil)
	uri := "file:///dedup2.gx"
	src := "package main\npub func F(){}\n"
	s.docs[uri] = &document{Text: src}

	_, stamp := sendDidChange(s, uri, "package main\npub func F(){ return 1 }\n")
	if stamp != 1 {
		t.Fatalf("文本变化的 didChange 应递增 wsStamp 一次, got %d", stamp)
	}
	if s.docs[uri].Text != "package main\npub func F(){ return 1 }\n" {
		t.Fatal("文本变化的 didChange 应更新文档内容")
	}
}
