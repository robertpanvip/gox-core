package lsp

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
)

// editorapi_test.go —— P11 编辑器能力收敛端到端守门：
// completion / signatureHelp 走 gxcore 统一核心（用户包内符号），
// std 场景保持回退 typecheck + GOROOT（原测试已覆盖，零回归）。

func TestDesktopCoreCompletionTypeMethod(t *testing.T) {
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	src := "package foo\n\npub type Thing int\n\npub func (t Thing) DoWork() {}\n\nfunc run() {\n\tvar t Thing\n\tt.\n}\n"
	s.docs["file:///ec_type.gx"] = &document{Text: src, SymbolsDirty: true}
	line := 8
	col := strings.Index(strings.Split(src, "\n")[line], "t.") + 2
	res, rpcErr := s.completion(posBody("file:///ec_type.gx", line, col))
	if rpcErr != nil {
		t.Fatal(rpcErr.Message)
	}
	list := res.(CompletionList)
	if !hasLabel(list.Items, "DoWork") {
		t.Fatalf("t. 应补全 DoWork，得到 %d 项", len(list.Items))
	}
}

func TestDesktopCoreCompletionPackageAlias(t *testing.T) {
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	srcPkg := "package foo\n\npub func Greet() {}\n"
	srcApp := "package app\n\nimport f \"mod.com/foo\"\n\nfunc run() {\n\tf.\n}\n"
	s.docs["file:///ec_foo.gx"] = &document{Text: srcPkg, SymbolsDirty: true}
	s.docs["file:///ec_app.gx"] = &document{Text: srcApp, SymbolsDirty: true}
	line := 5
	col := strings.Index(strings.Split(srcApp, "\n")[line], "f.") + 2
	res, rpcErr := s.completion(posBody("file:///ec_app.gx", line, col))
	if rpcErr != nil {
		t.Fatal(rpcErr.Message)
	}
	list := res.(CompletionList)
	if !hasLabel(list.Items, "Greet") {
		t.Fatalf("f. 应补全被导入包 Greet，得到 %d 项", len(list.Items))
	}
}

func TestDesktopCoreSignature(t *testing.T) {
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	src := "package foo\n\npub func Add(a int, b string) int { return 0 }\n\nfunc run() {\n\tAdd(1, \"x\")\n}\n"
	s.docs["file:///ec_sig.gx"] = &document{Text: src, SymbolsDirty: true}
	line := 5
	col := strings.Index(strings.Split(src, "\n")[line], "\"x\"") // 第二实参位置
	res, rpcErr := s.signatureHelp(posBody("file:///ec_sig.gx", line, col))
	if rpcErr != nil {
		t.Fatal(rpcErr.Message)
	}
	h := res.(SignatureHelp)
	if len(h.Signatures) == 0 {
		t.Fatalf("签名不应为空: %+v", h)
	}
	if !strings.Contains(h.Signatures[0].Label, "Add") || !strings.Contains(h.Signatures[0].Label, "string") {
		t.Fatalf("签名标签不符: %q", h.Signatures[0].Label)
	}
	if h.ActiveParameter != 1 {
		t.Fatalf("活动参数应为 1: %+v", h)
	}
}

func posBody(uri string, line, col int) []byte {
	b, _ := json.Marshal(TextDocumentPositionParams{
		TextDocument: TextDocumentIdentifier{URI: uri},
		Position:     Position{Line: line, Character: col},
	})
	return b
}
