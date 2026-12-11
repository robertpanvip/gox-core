package lsp

// 项目级诊断回归：打开 go.mod 项目内的 .gx 文件时，整个项目的转译产物
// 一起检查，诊断按文件回投发布到各自的 URI；跨包错误定位到依赖包源文件。

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/internal/buildcheck"
)

func writeProjectFile(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

// TestProjectDiagnostics_TypeErrorInDep 构造 main → util 跨包项目，
// util 里的类型错误应回投到 util/util.gx 的 URI。
func TestProjectDiagnostics_TypeErrorInDep(t *testing.T) {
	root := t.TempDir()
	writeProjectFile(t, root, "go.mod", "module demo\n\ngo 1.27\n")
	writeProjectFile(t, root, "main.gx", "package main\n\nimport \"demo/util\"\n\nfunc main() {\n\tprintln(util.Add(1, 2))\n}\n")
	// pubonly 默认开启：跨包调用的 Add 必须 pub 才能保持大写导出，
	// 否则降级为 add 会让 main.gx 的 util.Add 引用找不到。
	writeProjectFile(t, root, "util/util.gx", "package util\n\npub func Add(a, b int) int {\n\tvar s string = 123\n\treturn a + b + len(s)\n}\n")

	checker := buildcheck.New(8)
	checker.SetToolchain("go", "GOTOOLCHAIN=go1.27.4")
	s := NewServer(strings.NewReader(""), io.Discard, checker)

	mainPath := filepath.Join(root, "main.gx")
	mainURI := pathToURI(mainPath)

	var buf strings.Builder
	w := bufio.NewWriter(&buf)
	handled := s.deepCheckProject(context.Background(),
		diagJob{uri: mainURI, text: "x", seq: 1}, w)
	if !handled {
		t.Fatal("go.mod 项目内的 .gx 应走项目级检查")
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}

	published := decodePublished(t, buf.String())
	utilURI := pathToURI(filepath.Join(root, "util", "util.gx"))
	utilDiags, ok := published[strings.ToLower(utilURI)]
	if !ok {
		t.Fatalf("应发布 util/util.gx 的诊断，实际发布键: %v", keysOf(published))
	}
	found := false
	for _, d := range utilDiags {
		// Go 类型错消息已归一化为 GX 术语（"类型不匹配：不能把 ... 用作 ..."），
		// 不再断言英文原文 "cannot use"；断言归一化后的关键词与涉及的类型信息。
		if d.Severity == 1 && strings.Contains(d.Message, "类型不匹配") &&
			strings.Contains(d.Message, "int") && strings.Contains(d.Message, "string") {
			found = true
		}
	}
	if !found {
		t.Fatalf("util.gx 应含归一化后的类型不匹配诊断，实际: %+v", utilDiags)
	}
	if diags, ok := published[strings.ToLower(mainURI)]; ok && len(diags) > 0 {
		t.Fatalf("干净的 main.gx 不应有诊断: %+v", diags)
	}
}

// TestProjectDiagnostics_UnsavedBufferSkipped 编辑器里未保存的文件不发布
// 磁盘版诊断（对 buffer 是过期的），快路径已兜底。
func TestProjectDiagnostics_UnsavedBufferSkipped(t *testing.T) {
	root := t.TempDir()
	writeProjectFile(t, root, "go.mod", "module demo\n\ngo 1.27\n")
	diskMain := "package main\n\nfunc main() {\n\tprintln(\"v1\")\n}\n"
	writeProjectFile(t, root, "main.gx", diskMain)

	checker := buildcheck.New(8)
	checker.SetToolchain("go", "GOTOOLCHAIN=go1.27.4")
	s := NewServer(strings.NewReader(""), io.Discard, checker)

	mainURI := pathToURI(filepath.Join(root, "main.gx"))
	s.docsMu.Lock()
	s.docs[mainURI] = &document{Text: diskMain + "\t_ = 2\n"} // buffer 比磁盘新
	s.docsMu.Unlock()

	var buf strings.Builder
	w := bufio.NewWriter(&buf)
	if !s.deepCheckProject(context.Background(), diagJob{uri: mainURI, text: "x", seq: 1}, w) {
		t.Fatal("应走项目级检查")
	}
	_ = w.Flush()
	if _, published := decodePublished(t, buf.String())[strings.ToLower(mainURI)]; published {
		t.Fatal("buffer 与磁盘不一致的文件不应发布磁盘版诊断")
	}
}

// TestFindGXProject 向上找 go.mod；散文件返回 nil。
func TestFindGXProject(t *testing.T) {
	root := t.TempDir()
	writeProjectFile(t, root, "go.mod", "module demo\n\ngo 1.27\n")
	writeProjectFile(t, root, "util/x.gx", "package util\n\nfunc F() {}\n")

	proj := findGXProject(filepath.Join(root, "util"))
	if proj == nil {
		t.Fatal("应找到项目根")
	}
	if proj.modulePath != "demo" || proj.root != root {
		t.Fatalf("module/root 不符: %+v", proj)
	}
	if findGXProject(t.TempDir()) != nil {
		t.Fatal("无 go.mod 的目录应返回 nil")
	}
}

// ---- 测试辅助 ----

// decodePublished 按 LSP 帧格式（Content-Length）解析 publishDiagnostics。
// 注意不能按行切：writeMessage 不写尾随换行，前一条 JSON 与后一条帧头会拼行。
func decodePublished(t *testing.T, raw string) map[string][]Diagnostic {
	t.Helper()
	out := map[string][]Diagnostic{}
	re := regexp.MustCompile(`Content-Length: (\d+)\r\n\r\n`)
	for _, m := range re.FindAllStringSubmatchIndex(raw, -1) {
		n, err := strconv.Atoi(raw[m[2]:m[3]])
		if err != nil || m[1]+n > len(raw) {
			continue
		}
		var msg struct {
			Method string `json:"method"`
			Params struct {
				URI         string       `json:"uri"`
				Diagnostics []Diagnostic `json:"diagnostics"`
			} `json:"params"`
		}
		if json.Unmarshal([]byte(raw[m[1]:m[1]+n]), &msg) == nil && msg.Method == "textDocument/publishDiagnostics" {
			out[strings.ToLower(msg.Params.URI)] = msg.Params.Diagnostics
		}
	}
	return out
}

func keysOf(m map[string][]Diagnostic) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	return ks
}
