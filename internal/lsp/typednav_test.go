package lsp

// §10.15：typeDefinition / implementation 收敛到 gxcore 的桌面 LSP 守门。

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
)

const (
	tnPkgSrc  = "package foo\n\npub type Thing int\n\npub func (t Thing) DoWork() {}\n"
	tnAppSrc  = "package app\n\nimport f \"mod.com/foo\"\n\nfunc run() {\n    var t f.Thing\n    t.DoWork()\n}\n"
	tnImplSrc = "package app\n\npub type Worker interface {\n    pub work()\n}\n\npub type A int\npub func (a A) work() {}\n\npub type B int\npub func (b B) work() {}\n"
)

func openTypedNavDocs(t *testing.T, docs map[string]string) (*Server, map[string]string) {
	t.Helper()
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	for uri, src := range docs {
		s.docs[uri] = &document{Text: src, SymbolsDirty: true}
	}
	return s, docs
}

// TestDesktopTypeDefinitionCrossPackage 光标在变量 t（f.Thing）→ typeDefinition 跳 Thing。
func TestDesktopTypeDefinitionCrossPackage(t *testing.T) {
	docs := map[string]string{
		"file:///tn_foo.gx": tnPkgSrc,
		"file:///tn_app.gx": tnAppSrc,
	}
	s, _ := openTypedNavDocs(t, docs)
	line := strings.Split(tnAppSrc, "\n")[5]
	p := TextDocumentPositionParams{
		TextDocument: TextDocumentIdentifier{URI: "file:///tn_app.gx"},
		Position:     Position{Line: 5, Character: strings.Index(line, "t f.Thing")},
	}
	b, _ := json.Marshal(p)
	res, rpcErr := s.typeDefinition(b)
	if rpcErr != nil {
		t.Fatal(rpcErr)
	}
	loc, ok := res.(Location)
	if !ok {
		t.Fatalf("typeDefinition 返回 %T，期望 Location", res)
	}
	if loc.URI != "file:///tn_foo.gx" || loc.Range.Start.Line != 2 {
		t.Fatalf("typeDefinition 应跳 foo.gx:2 Thing，得到 %+v", loc)
	}
}

// TestDesktopImplementationFromInterface 光标在接口名 → implementation 返回 A、B。
func TestDesktopImplementationFromInterface(t *testing.T) {
	docs := map[string]string{"file:///tn_impl.gx": tnImplSrc}
	s, _ := openTypedNavDocs(t, docs)
	line := strings.Split(tnImplSrc, "\n")[2]
	p := TextDocumentPositionParams{
		TextDocument: TextDocumentIdentifier{URI: "file:///tn_impl.gx"},
		Position:     Position{Line: 2, Character: strings.Index(line, "Worker")},
	}
	b, _ := json.Marshal(p)
	res, rpcErr := s.implementation(b)
	if rpcErr != nil {
		t.Fatal(rpcErr)
	}
	locs, ok := res.([]Location)
	if !ok {
		t.Fatalf("implementation 返回 %T，期望 []Location", res)
	}
	lines := map[int]bool{}
	for _, l := range locs {
		lines[l.Range.Start.Line] = true
	}
	// A 在 line6, B 在 line9。
	if !lines[6] || !lines[9] {
		t.Fatalf("implementation 应含 A(line6) 与 B(line9)，得到 %+v", locs)
	}
}
