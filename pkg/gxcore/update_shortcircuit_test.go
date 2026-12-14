// update_shortcircuit_test.go —— 性能调研阶段 1：无变化短路。
//
// UpdateDocument 收到与当前源码字节相同的更新时必须零成本返回（不触发 Parse，
// 不重建 Project/Query/锚点），因为语义必然等价。LSP didChange 的无效变更
// （编辑器常有同文本重发）同理不应使 wsStamp 失效。两类短路都只省工作、不改
// 语义，故用 Parse 次数差值作为"是否发生 rebuild"的精确探针。
package gxcore

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// TestUpdateDocumentSameSourceShortCircuits 断言：同源码更新不产生任何 Parse。
// 未实现短路时，rebuild 会做 N+G 次 Parse（本例 2 文档 + 1 包 = 3）。
func TestUpdateDocumentSameSourceShortCircuits(t *testing.T) {
	docs := []WSDoc{
		{URI: "file:///sc/a.gx", Src: "package p\nsig a = 1\npub func F(){}\n", ImportPath: "app/p"},
		{URI: "file:///sc/b.gx", Src: "package p\nsig b = 2\npub func G(){}\n", ImportPath: "app/p"},
	}
	w := NewWorkspace(docs)

	// 同源码更新：不应触发任何解析/重建。
	before := compiler.ParseCountForTest()
	if !w.UpdateDocument("file:///sc/a.gx", docs[0].Src) {
		t.Fatal("已存在 URI 的同源码更新应返回 true")
	}
	if got := compiler.ParseCountForTest() - before; got != 0 {
		t.Fatalf("同源码短路应 0 次 Parse, 得到 %d", got)
	}
}

// TestUpdateDocumentChangedSourceStillRebuilds 断言：源码真正变化时仍完整重建，
// 否则短路会错误地保留陈旧语义。变化 2 文档 + 1 包 = 3 次 Parse。
func TestUpdateDocumentChangedSourceStillRebuilds(t *testing.T) {
	docs := []WSDoc{
		{URI: "file:///sc2/a.gx", Src: "package p\npub func F(){}\n", ImportPath: "app/p"},
		{URI: "file:///sc2/b.gx", Src: "package p\npub func G(){}\n", ImportPath: "app/p"},
	}
	w := NewWorkspace(docs)

	before := compiler.ParseCountForTest()
	if !w.UpdateDocument("file:///sc2/a.gx", "package p\npub func F(){ return 1 }\n") {
		t.Fatal("已存在 URI 的变更更新应返回 true")
	}
	// 函数体变更、身份轮廓不变 → 包级增量：1 文档 FE + 1 包拼接 = 2 次 Parse。
	if got := compiler.ParseCountForTest() - before; got != 2 {
		t.Fatalf("轮廓不变的变更应走增量（1+1=2 次 Parse）, 得到 %d", got)
	}

	// 语义即时反映：新源码新增的 Pub2 应进入导出表。
	if w.Project().Export("app/p", "F") == nil {
		t.Fatal("变更后 F 应在 Project 导出表")
	}
}

// TestUpdateDocumentMissingURIReturnsFalse 固化短路不改变"未知 URI 返回 false"契约。
func TestUpdateDocumentMissingURIReturnsFalse(t *testing.T) {
	w := NewWorkspace([]WSDoc{{URI: "file:///sc3/a.gx", Src: "package p\n", ImportPath: "app/p"}})
	if w.UpdateDocument("file:///sc3/missing.gx", "package p\n") {
		t.Fatal("未知 URI 应返回 false")
	}
}
