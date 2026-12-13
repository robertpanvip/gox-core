package lsp_test

// 真正的端到端验收：启动编译出来的 gox-lsp.exe，用 stdio + Content-Length
// 帧跟它对话，完整复现 IDE 里的初始化、补全、诊断链路。
//
// 之前反复出问题的几处（initialized 卡死、fmt. 零候选、反引号中间态 8 条错误）
// 都是「进程级」行为，纯函数单测覆盖不到；这层测试把它们钉死在协议边界上。

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

type rpcFrame struct {
	msg map[string]any
	err error
}

type lspProcess struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	frames  chan rpcFrame
	pending []map[string]any
	nextID  int
	stderr  bytes.Buffer
}

func startLSP(t *testing.T) *lspProcess {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("无法定位测试文件")
	}
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", ".."))
	bin := "gox-lsp"
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	exe := filepath.Join(t.TempDir(), bin)

	build := exec.Command("go", "build", "-o", exe, "./cmd/gox-lsp")
	build.Dir = repoRoot
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("构建 gox-lsp 失败: %v\n%s", err, out)
	}

	cmd := exec.Command(exe)
	cmd.Dir = repoRoot
	// 验收进程不需要流量 trace，避免 CI 里污染临时目录
	cmd.Env = append(os.Environ(), "GOX_LSP_TRACE=off")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	p := &lspProcess{cmd: cmd, stdin: stdin, frames: make(chan rpcFrame, 64)}
	cmd.Stderr = &p.stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go p.readLoop(stdout)
	t.Cleanup(func() {
		_ = stdin.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	})
	return p
}

func (p *lspProcess) readLoop(r io.Reader) {
	defer close(p.frames)
	br := bufio.NewReader(r)
	for {
		length := -1
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				p.frames <- rpcFrame{err: err}
				return
			}
			line = strings.TrimSpace(line)
			if line == "" {
				break
			}
			if strings.HasPrefix(strings.ToLower(line), "content-length:") {
				n, err := strconv.Atoi(strings.TrimSpace(line[len("content-length:"):]))
				if err != nil {
					p.frames <- rpcFrame{err: err}
					return
				}
				length = n
			}
		}
		if length < 0 {
			p.frames <- rpcFrame{err: fmt.Errorf("LSP 帧缺少 Content-Length")}
			return
		}
		body := make([]byte, length)
		if _, err := io.ReadFull(br, body); err != nil {
			p.frames <- rpcFrame{err: err}
			return
		}
		var msg map[string]any
		if err := json.Unmarshal(body, &msg); err != nil {
			p.frames <- rpcFrame{err: err}
			return
		}
		p.frames <- rpcFrame{msg: msg}
	}
}

func (p *lspProcess) send(method string, params any, id *int) error {
	m := map[string]any{"jsonrpc": "2.0", "method": method, "params": params}
	if id != nil {
		m["id"] = *id
	}
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(p.stdin, "Content-Length: %d\r\n\r\n%s", len(b), b)
	return err
}

// readFrame 只从进程输出读新帧；pending 里的通知由 drain/后续等待显式消费。
// 注意：不能在 request 循环里调用一个「先查 pending」的函数，否则刚暂存的消息
// 会被立刻重新取出，形成死循环。
func (p *lspProcess) readFrame(ctx context.Context) (map[string]any, error) {
	select {
	case f, ok := <-p.frames:
		if !ok {
			return nil, fmt.Errorf("LSP 进程已关闭 stdout: %s", p.stderr.String())
		}
		if f.err != nil {
			return nil, f.err
		}
		return f.msg, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// request 发请求并等到同 id 的响应，期间到达的通知暂存到 pending。
func (p *lspProcess) request(ctx context.Context, method string, params any) (map[string]any, error) {
	p.nextID++
	id := p.nextID
	if err := p.send(method, params, &id); err != nil {
		return nil, err
	}
	for {
		msg, err := p.readFrame(ctx)
		if err != nil {
			return nil, err
		}
		if got, ok := msg["id"].(float64); ok && int(got) == id {
			return msg, nil
		}
		p.pending = append(p.pending, msg)
	}
}

func (p *lspProcess) notify(method string, params any) error {
	return p.send(method, params, nil)
}

// drain 丢弃暂存通知，避免把上一次 didChange 的诊断当成这一次的。
func (p *lspProcess) drain() {
	p.pending = nil
}

func (p *lspProcess) waitNotification(ctx context.Context, method string) (map[string]any, error) {
	for {
		msg, err := p.readFrame(ctx)
		if err != nil {
			return nil, err
		}
		if msg["method"] == method {
			return msg, nil
		}
		p.pending = append(p.pending, msg)
	}
}

const e2eURI = "file:///acceptance/main.gx"

func didChangeParams(version int, text string) map[string]any {
	return map[string]any{
		"textDocument":   map[string]any{"uri": e2eURI, "version": version},
		"contentChanges": []any{map[string]any{"text": text}},
	}
}

// TestLSPProcessAcceptance 是 IDE 体验的直接代理：进程起得来、initialized 不卡、
// fmt. 出候选、反引号中间态只剩一条精确诊断、补齐后诊断清空。
func TestLSPProcessAcceptance(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	p := startLSP(t)

	initRes, err := p.request(ctx, "initialize", map[string]any{
		"processId": nil, "rootUri": nil, "capabilities": map[string]any{},
	})
	if err != nil {
		t.Fatalf("initialize 超时/失败（IDE 会卡在初始化中）: %v", err)
	}
	if initRes["error"] != nil {
		t.Fatalf("initialize 返回错误: %v", initRes["error"])
	}
	caps, ok := initRes["result"].(map[string]any)["capabilities"].(map[string]any)
	if !ok {
		t.Fatalf("initialize 能力缺失: %v", initRes)
	}
	if caps["semanticTokensProvider"] == nil {
		t.Fatal("initialize 未声明 semanticTokensProvider")
	}
	if err := p.notify("initialized", map[string]any{}); err != nil {
		t.Fatal(err)
	}

	// 与 IDE 里敲到 `fmt.` 完全一致的缓冲区
	src := "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.\n}\n"
	if err := p.notify("textDocument/didOpen", map[string]any{
		"textDocument": map[string]any{
			"uri": e2eURI, "languageId": "gox", "version": 1, "text": src,
		},
	}); err != nil {
		t.Fatal(err)
	}

	comp, err := p.request(ctx, "textDocument/completion", map[string]any{
		"textDocument": map[string]any{"uri": e2eURI},
		"position":     map[string]any{"line": 5, "character": 5},
	})
	if err != nil {
		t.Fatalf("completion 请求失败: %v", err)
	}
	items := comp["result"].(map[string]any)["items"].([]any)
	found := false
	for _, raw := range items {
		if item, ok := raw.(map[string]any); ok && item["label"] == "Println" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("真实 LSP 进程在 fmt. 处应返回 Println，实际 %d 项候选", len(items))
	}
	p.drain() // didOpen 的诊断已读完，后面只认本次 didChange 的

	// 正在输入反引号：只有 1 条精确词法诊断，不能像以前炸出 8 条级联错误
	broken := "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.println(`hello\n}\n"
	if err := p.notify("textDocument/didChange", didChangeParams(2, broken)); err != nil {
		t.Fatal(err)
	}
	diags := waitDiagnostics(t, ctx, p)
	if len(diags) == 0 {
		t.Fatal("未闭合字面量应发布诊断")
	}
	for _, raw := range diags {
		d := raw.(map[string]any)
		code, _ := d["code"].(string)
		if code != "unterminated-string" && code != "unterminated-comment" {
			t.Fatalf("中间态混入级联诊断: %v", d["message"])
		}
	}
	p.drain()

	// 补齐反引号：诊断立刻清空
	fixed := "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.println(`hello`)\n}\n"
	if err := p.notify("textDocument/didChange", didChangeParams(3, fixed)); err != nil {
		t.Fatal(err)
	}
	if diags := waitDiagnostics(t, ctx, p); len(diags) != 0 {
		t.Fatalf("闭合后诊断应清空，实际 %d 条: %v", len(diags), diags)
	}

	if _, err := p.request(ctx, "shutdown", nil); err != nil {
		t.Fatalf("shutdown 失败: %v", err)
	}
	if err := p.notify("exit", nil); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- p.cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("exit 后进程未退出")
	}
}

func waitDiagnostics(t *testing.T, ctx context.Context, p *lspProcess) []any {
	t.Helper()
	msg, err := p.waitNotification(ctx, "textDocument/publishDiagnostics")
	if err != nil {
		t.Fatalf("等待诊断超时: %v", err)
	}
	params, ok := msg["params"].(map[string]any)
	if !ok || params["uri"] != e2eURI {
		t.Fatalf("诊断通知 URI 错误: %v", msg)
	}
	// 服务端空诊断序列化为 JSON null（Go nil slice），等价于零条。
	if params["diagnostics"] == nil {
		return []any{}
	}
	diags, ok := params["diagnostics"].([]any)
	if !ok {
		t.Fatalf("diagnostics 形状错误: %v", params)
	}
	return diags
}
