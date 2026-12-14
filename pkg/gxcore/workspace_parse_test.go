// workspace_parse_test.go —— P2-D 回归：Workspace 构建不得重复 Parse 单片源码。
package gxcore

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// TestWorkspaceSingleParsePerDoc 断言：N 份文档 + G 个包，Parse 次数 = N + G。
// 旧实现为 N（dotImports）+ G（packageNameOf）+ G（联合 NewQuery），且当文档
// 无 ImportPath 时分组循环再 +N 次 packageNameOf——最多 2N+2G。
// 新实现每份源码只 Parse 一次提取全部元数据（scanSingleFileMeta），联合 Query
// 每包一次（语义必需，不可省）。
func TestWorkspaceSingleParsePerDoc(t *testing.T) {
	docs := []WSDoc{
		{URI: "file:///a.gx", Src: "package main\nsig a = 1\npub func F(){}\n", ImportPath: "app"},
		{URI: "file:///b.gx", Src: "package main\nsig b = 2\npub func G(){}\n", ImportPath: "app"},
		{URI: "file:///c.gx", Src: "package util\nimport . \"fmt\"\npub func H(){}\n", ImportPath: "app/util"},
	}
	// 3 份文档（N=3）+ 2 个包（G=2）= 5 次 Parse。
	before := compiler.ParseCountForTest()
	w := NewWorkspace(docs)
	got := compiler.ParseCountForTest() - before
	if got != 5 {
		t.Fatalf("期望 N+G=5 次 Parse，得到 %d", got)
	}
	// 语义不回归：两个包都能建出 group，dot import 正确提取。
	if len(w.groups) != 2 {
		t.Fatalf("期望 2 个包 group，得到 %d", len(w.groups))
	}
	g := w.groups["app"]
	if g == nil || len(g.dotImports) != 0 {
		t.Fatalf("app 包不应有 dot import: %+v", g)
	}
	gu := w.groups["app/util"]
	if gu == nil || len(gu.dotImports) != 1 || gu.dotImports[0] != "fmt" {
		t.Fatalf("app/util 包 dot import 应为 [fmt]: %+v", gu)
	}
}

// TestWorkspaceNoImportPathGrouping 覆盖无 ImportPath（回退 package 名分组）场景，
// 确保 scanSingleFileMeta 提取的 pkg 正确用于分组。
func TestWorkspaceNoImportPathGrouping(t *testing.T) {
	docs := []WSDoc{
		{URI: "file:///a.gx", Src: "package main\npub func A(){}\n"},
		{URI: "file:///b.gx", Src: "package main\npub func B(){}\n"},
		{URI: "file:///c.gx", Src: "package util\npub func C(){}\n"},
	}
	w := NewWorkspace(docs)
	if len(w.groups) != 2 {
		t.Fatalf("期望按 package 名分成 2 组，得到 %d", len(w.groups))
	}
	if w.groups["main"] == nil || w.groups["util"] == nil {
		t.Fatalf("应有 main 与 util 两组: %v", keysOfGroups(w.groups))
	}
}

func keysOfGroups(m map[string]*wsGroup) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
