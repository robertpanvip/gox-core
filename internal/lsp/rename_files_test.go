package lsp

import (
	"bufio"
	"bytes"
	"io"
	"strings"
	"testing"
)

// workspace/willRenameFiles + didRenameFiles 红测试：
// gox 文件包语义各自独立，重命名不产生跨文件引用编辑——价值点在服务器状态
// 正确跟随（文档迁移 + 诊断换发），供 gox-ide/编辑器直接调用。

func TestWillRenameFilesDesktop(t *testing.T) {
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	s.docs["file:///old.gx"] = &document{Text: "package main\n\nfunc main() {}\n"}
	res, e := s.willRenameFiles([]byte(`{"files":[{"oldUri":"file:///old.gx","newUri":"file:///new.gx"}]}`))
	if e != nil {
		t.Fatal(e.Message)
	}
	if _, ok := res.(WorkspaceEdit); !ok {
		t.Fatalf("类型: %T", res)
	}
}

func TestDidRenameFilesDesktop(t *testing.T) {
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	s.docs["file:///a.gx"] = &document{Text: "package main\n\nfunc a() {}\n"}
	var buf bytes.Buffer
	bw := bufio.NewWriter(&buf)
	s.handleNotification(&RequestMessage{Method: "workspace/didRenameFiles"},
		[]byte(`{"files":[{"oldUri":"file:///a.gx","newUri":"file:///b.gx"}]}`), bw)
	bw.Flush()
	if _, ok := s.docs["file:///a.gx"]; ok {
		t.Fatal("旧 URI 应移除")
	}
	d := s.docs["file:///b.gx"]
	if d == nil || !strings.Contains(d.Text, "func a()") {
		t.Fatalf("文档未迁移: %+v", d)
	}
	if !strings.Contains(buf.String(), "file:///b.gx") {
		t.Fatalf("未按新 URI 换发诊断: %.200s", buf.String())
	}
}

// TestDidRenameFilesInvalidatesWorkspace 锁定：文件改名改变文档集合（URI），
// 必须递增 wsStamp 使 gxWorkspace 缓存失效。阶段 3 引入快照复用后，若改名
// 不失效缓存，gxWorkspace 会因 wsCached==wsStamp 命中旧 Workspace —— 旧 URI
// 仍可查询、新 URI 查不到。改实现前本测试应失败。
func TestDidRenameFilesInvalidatesWorkspace(t *testing.T) {
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	const oldURI = "file:///rf_old.gx"
	const newURI = "file:///rf_new.gx"
	s.docs[oldURI] = &document{Text: "package rf\npub func F(){}\n"}

	// 首建工作区，旧 URI 可查 F 的跳转。
	w1 := s.gxWorkspace()
	if w1.Definition(oldURI, 1, 9) == nil {
		t.Fatal("改名前旧 URI 的 F 应可跳转")
	}
	stampBefore := s.wsStamp

	var buf bytes.Buffer
	bw := bufio.NewWriter(&buf)
	s.handleNotification(&RequestMessage{Method: "workspace/didRenameFiles"},
		[]byte(`{"files":[{"oldUri":"file:///rf_old.gx","newUri":"file:///rf_new.gx"}]}`), bw)
	bw.Flush()

	if s.wsStamp <= stampBefore {
		t.Fatalf("文件改名应递增 wsStamp 使工作区缓存失效: before=%d after=%d", stampBefore, s.wsStamp)
	}
	w2 := s.gxWorkspace()
	if w2.Definition(oldURI, 1, 9) != nil {
		t.Fatal("改名后旧 URI 不应再命中工作区")
	}
	if w2.Definition(newURI, 1, 9) == nil {
		t.Fatal("改名后新 URI 应可查询到 F 的跳转")
	}
}
