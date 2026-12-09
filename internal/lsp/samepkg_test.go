package lsp

import (
	"io"
	"path/filepath"
	"strings"
	"testing"
)

// samepkg_test.go —— 同名包路径末段冲突端到端守门（docs/24 §10.18）。
// 真实 go.mod 项目里 a/util 与 b/util 都声明 package util，LSP 从文件路径
// 推断 ImportPath，gxcore 据此精确分组与解析，definition 不跳错包。

func TestDesktopSamePackageDefinition(t *testing.T) {
	root := t.TempDir()
	writeProjectFile(t, root, "go.mod", "module demo\n\ngo 1.27\n")
	writeProjectFile(t, root, "a/util/util.gx", "package util\n\npub func Help() {}\n")
	writeProjectFile(t, root, "b/util/util.gx", "package util\n\npub func Help() {}\n")
	appSrc := "package app\n\nimport au \"demo/a/util\"\nimport bu \"demo/b/util\"\n\nfunc run() {\n    au.Help()\n    bu.Help()\n}\n"
	writeProjectFile(t, root, "app.gx", appSrc)

	s := NewServer(strings.NewReader(""), io.Discard, nil)
	uriA := pathToURI(filepath.Join(root, "a/util/util.gx"))
	uriB := pathToURI(filepath.Join(root, "b/util/util.gx"))
	uriApp := pathToURI(filepath.Join(root, "app.gx"))
	s.docs[uriA] = &document{Text: "package util\n\npub func Help() {}\n", SymbolsDirty: true}
	s.docs[uriB] = &document{Text: "package util\n\npub func Help() {}\n", SymbolsDirty: true}
	s.docs[uriApp] = &document{Text: appSrc, SymbolsDirty: true}

	lines := strings.Split(appSrc, "\n")
	// au.Help() 在 line6，bu.Help() 在 line7。
	ca := strings.Index(lines[6], "Help")
	cb := strings.Index(lines[7], "Help")
	resA, errA := s.definition(posBody(uriApp, 6, ca))
	resB, errB := s.definition(posBody(uriApp, 7, cb))
	if errA != nil || errB != nil {
		t.Fatalf("RPC 错误: %v / %v", errA, errB)
	}
	locA := resA.(Location)
	locB := resB.(Location)
	if locA.URI != uriA {
		t.Fatalf("au.Help 应跳 a/util，得到 %s", locA.URI)
	}
	if locB.URI != uriB {
		t.Fatalf("bu.Help 应跳 b/util，得到 %s", locB.URI)
	}
}
