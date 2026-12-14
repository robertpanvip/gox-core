package gxcore

// workspace_batch_test.go —— 评审 P2：多文档变化时的批量更新。
//
// 逐个 UpdateDocument 会在每份文档变化时各执行一次 Project.Link（全项目成本），
// 一次缓存失效内 N 份文档变化 = N 次 Link。批量入口 UpdateDocuments 应把
// 所有变化一次性提交：文档 FE 各自解析（不可避免），但 Project 只 Link 一次，
// 所有受影响包各重建一次，authority 只换一次。
//
// 用 LinkCountForTest 断言次数（Parse 次数无法区分 1 次与 N 次 Link，因为
// Link 是零 Parse 的纯内存操作）。正确性用逐字段对拍锁定。

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// batchDocs 是三包三文档场景，三份文档都在函数体层面变化（轮廓不变）。
func batchDocs() []WSDoc {
	return []WSDoc{
		{URI: "file:///b_m.gx", Src: "package models\n\npub type User struct{}\n\npub func (u User) Ping() {}\n", ImportPath: "models"},
		{URI: "file:///b_a.gx", Src: "package app\n\nimport m \"models\"\n\nfunc run() {\n    var u m.User\n    u.Ping()\n}\n", ImportPath: "app"},
		{URI: "file:///b_c.gx", Src: "package cli\n\nfunc main2() {}\n", ImportPath: "cli"},
	}
}

// 场景 1（评审 P2 核心断言）：三份文档变化，批量更新只 Link 一次。
func TestUpdateDocumentsLinksOnce(t *testing.T) {
	w := NewWorkspace(batchDocs())
	changes := []DocChange{
		{URI: "file:///b_m.gx", Src: "package models\n\npub type User struct{}\n\npub func (u User) Ping(x int) {}\n"},
		{URI: "file:///b_a.gx", Src: "package app\n\nimport m \"models\"\n\nfunc run() {\n    var u m.User\n    u.Ping(1)\n}\n"},
		{URI: "file:///b_c.gx", Src: "package cli\n\nfunc main2() { return }\n"},
	}
	before := compiler.LinkCountForTest()
	if !w.UpdateDocuments(changes) {
		t.Fatal("UpdateDocuments 应返回 true")
	}
	got := compiler.LinkCountForTest() - before
	if got != 1 {
		t.Fatalf("批量更新三份文档应只 Link 一次, 得到 %d", got)
	}
}

// 对照：逐个 UpdateDocument 三份文档会 Link 三次（证明上面的断言有效）。
func TestSequentialUpdateDocumentsLinkThreeTimes(t *testing.T) {
	w := NewWorkspace(batchDocs())
	changes := []DocChange{
		{URI: "file:///b_m.gx", Src: "package models\n\npub type User struct{}\n\npub func (u User) Ping(x int) {}\n"},
		{URI: "file:///b_a.gx", Src: "package app\n\nimport m \"models\"\n\nfunc run() {\n    var u m.User\n    u.Ping(1)\n}\n"},
		{URI: "file:///b_c.gx", Src: "package cli\n\nfunc main2() { return }\n"},
	}
	before := compiler.LinkCountForTest()
	for _, c := range changes {
		w.UpdateDocument(c.URI, c.Src)
	}
	got := compiler.LinkCountForTest() - before
	if got != 3 {
		t.Fatalf("逐个更新三份文档应 Link 三次, 得到 %d", got)
	}
}

// 场景 2：批量增量结果与全量构建逐字段一致。
func TestUpdateDocumentsMatchesFull(t *testing.T) {
	docs := batchDocs()
	final := make([]WSDoc, len(docs))
	copy(final, docs)
	final[0].Src = "package models\n\npub type User struct{}\n\npub func (u User) Pong() {}\n"
	final[1].Src = "package app\n\nimport m \"models\"\n\nfunc run() {\n    var u m.User\n    u.Pong()\n}\n"
	changes := []DocChange{
		{URI: final[0].URI, Src: final[0].Src},
		{URI: final[1].URI, Src: final[1].Src},
	}

	inc := NewWorkspace(docs)
	inc.UpdateDocuments(changes)
	full := NewWorkspace(final)
	got, want := dumpWorkspace(inc, final), dumpWorkspace(full, final)
	if got != want {
		gl, wl := strings.Split(got, "\n"), strings.Split(want, "\n")
		for i := 0; i < len(gl) && i < len(wl); i++ {
			if gl[i] != wl[i] {
				t.Fatalf("批量与全量不一致 @line %d:\n inc: %s\nfull: %s", i, gl[i], wl[i])
			}
		}
		t.Fatalf("批量与全量不一致（长度 %d vs %d）", len(gl), len(wl))
	}
}

// 场景 3：批量中只要有一份文档轮廓变化（新增导出），整批回退全量，结果仍一致。
func TestUpdateDocumentsFallbackMatchesFull(t *testing.T) {
	docs := batchDocs()
	final := make([]WSDoc, len(docs))
	copy(final, docs)
	// b_m 新增导出（轮廓变化 → 回退全量），b_c 函数体变化。
	final[0].Src = "package models\n\npub type User struct{}\n\npub func (u User) Ping() {}\npub func Extra() {}\n"
	final[2].Src = "package cli\n\nfunc main2() { return }\n"
	changes := []DocChange{
		{URI: final[0].URI, Src: final[0].Src},
		{URI: final[2].URI, Src: final[2].Src},
	}

	inc := NewWorkspace(docs)
	inc.UpdateDocuments(changes)
	full := NewWorkspace(final)
	got, want := dumpWorkspace(inc, final), dumpWorkspace(full, final)
	if got != want {
		gl, wl := strings.Split(got, "\n"), strings.Split(want, "\n")
		for i := 0; i < len(gl) && i < len(wl); i++ {
			if gl[i] != wl[i] {
				t.Fatalf("批量回退与全量不一致 @line %d:\n inc: %s\nfull: %s", i, gl[i], wl[i])
			}
		}
		t.Fatalf("批量回退与全量不一致（长度 %d vs %d）", len(gl), len(wl))
	}
}
