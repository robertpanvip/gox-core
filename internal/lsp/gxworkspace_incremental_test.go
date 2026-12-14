package lsp

// gxworkspace_incremental_test.go —— 性能调研阶段 3：LSP 热路径 gxWorkspace 增量。
//
// 报告第一节指出真正的产品热点不是 UpdateDocument，而是 LSP 的 gxWorkspace()：
// 每次 didChange 使 wsStamp 失效后，下一次跨文件查询都会 NewWorkspace(docs)
// 全量重建整个工作区。本测试锁定：文档集合不变、仅内容变化时，gxWorkspace
// 应复用已构建的 Workspace 并对变化文档走 UpdateDocument 增量（2 次 Parse），
// 而非全量（N 文档 + G 包）；集合变化（增删文档）才回退全量。
//
// 正确性用逐字段对拍保证：增量 gxWorkspace 的四查结果必须与"用最终文档集
// 全量 NewWorkspace"逐字节一致。语义权威仍收敛到 Project。

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
	"github.com/robertpanvip/gox-core/pkg/gxcore"
)

// gwiDocs 是两包两文档场景：models.User.Ping 被 app 通过别名调用。
func gwiDocs() []gxcore.WSDoc {
	return []gxcore.WSDoc{
		{URI: "file:///gwi_models.gx", Src: "package models\n\npub type User struct{}\n\npub func (u User) Ping() {}\n", ImportPath: "models"},
		{URI: "file:///gwi_app.gx", Src: "package app\n\nimport m \"models\"\n\nfunc run() {\n    var u m.User\n    u.Ping()\n}\n", ImportPath: "app"},
	}
}

// seedServer 用 docs 填充 Server 的文档表（不触发诊断，保证 Parse 计数纯净）。
func seedServer(docs []gxcore.WSDoc) *Server {
	s := NewServer(strings.NewReader(""), nil, nil)
	for _, d := range docs {
		s.docs[d.URI] = &document{Text: d.Src}
	}
	return s
}

// setDocText 模拟 didChange 落到文档后的状态：更新文本并使工作区缓存失效。
func setDocText(s *Server, uri, text string) {
	s.docs[uri].Text = text
	s.wsStamp++
}

// dumpWs 把工作区所有文档每个标识符起点的四查结果归一化，供逐字节对拍。
func dumpWs(w *gxcore.Workspace, docs []gxcore.WSDoc) string {
	var sb strings.Builder
	keys := make([]string, 0, len(docs))
	byURI := map[string]gxcore.WSDoc{}
	for _, d := range docs {
		keys = append(keys, d.URI)
		byURI[d.URI] = d
	}
	sort.Strings(keys)
	for _, uri := range keys {
		lines := strings.Split(byURI[uri].Src, "\n")
		for ln, line := range lines {
			for col := 0; col < len(line); col++ {
				if !isIdentByte(line[col]) || (col > 0 && isIdentByte(line[col-1])) {
					continue
				}
				def := w.Definition(uri, ln, col)
				hov := w.Hover(uri, ln, col)
				refs := w.References(uri, ln, col)
				rt := w.RenameTargetAt(uri, ln, col)
				fmt.Fprintf(&sb, "Q %s:%d:%d D=%+v H=%+v R=%+v RT=%+v\n", uri, ln, col, def, hov, refs, rt)
			}
		}
	}
	return sb.String()
}

// assertWsAgree 对拍：inc（LSP 增量得到）与 full（全量构建）四查逐字节一致。
func assertWsAgree(t *testing.T, inc, full *gxcore.Workspace, docs []gxcore.WSDoc) {
	t.Helper()
	got, want := dumpWs(inc, docs), dumpWs(full, docs)
	if got != want {
		gl, wl := strings.Split(got, "\n"), strings.Split(want, "\n")
		for i := 0; i < len(gl) && i < len(wl); i++ {
			if gl[i] != wl[i] {
				t.Fatalf("LSP 增量与全量不一致 @line %d:\n inc: %s\nfull: %s", i, gl[i], wl[i])
			}
		}
		t.Fatalf("LSP 增量与全量不一致（长度 %d vs %d）", len(gl), len(wl))
	}
}

// 场景 1：集合不变、改一个文档函数体 → 走增量，只 2 次 Parse（1 文档 + 1 包拼接），
// 而非全量 4 次（2 文档 + 2 包）。改实现前本断言会因全量重建而失败。
func TestGxWorkspaceContentChangeUsesIncremental(t *testing.T) {
	docs := gwiDocs()
	s := seedServer(docs)
	_ = s.gxWorkspace() // 首建全量

	newSrc := "package app\n\nimport m \"models\"\n\nfunc run() {\n    var u m.User\n    u.Ping()\n    _ = u\n}\n"
	setDocText(s, "file:///gwi_app.gx", newSrc)

	before := compiler.ParseCountForTest()
	_ = s.gxWorkspace()
	got := compiler.ParseCountForTest() - before
	if got != 2 {
		t.Fatalf("集合不变的内容变更应 2 次 Parse（1 文档 + 1 包拼接）, 得到 %d", got)
	}
}

// 场景 2：增量结果必须与全量构建逐字段一致（四查对拍）。
func TestGxWorkspaceIncrementalMatchesFull(t *testing.T) {
	docs := gwiDocs()
	final := make([]gxcore.WSDoc, len(docs))
	copy(final, docs)
	for i := range final {
		if final[i].URI == "file:///gwi_models.gx" {
			final[i].Src = "package models\n\npub type User struct{}\n\npub func (u User) Pong() {}\n"
		}
	}

	s := seedServer(docs)
	inc := s.gxWorkspace() // 首建全量（基线在旧文档上）
	setDocText(s, "file:///gwi_models.gx", final[0].Src)
	inc = s.gxWorkspace() // 增量更新

	full := gxcore.NewWorkspace(final)
	assertWsAgree(t, inc, full, final)
}

// 场景 2b：两次查询之间多个文档同时变化（didChange 连击），逐文档 UpdateDocument
// 会多次增量 + Project 多次重链。对拍锁定最终结果与一次性全量一致。
func TestGxWorkspaceMultiDocChangeMatchesFull(t *testing.T) {
	docs := gwiDocs()
	final := make([]gxcore.WSDoc, len(docs))
	copy(final, docs)
	// 两处都是"导出名集合不变"的变化，确保走增量路径（方法签名 + 函数体）。
	final[0].Src = "package models\n\npub type User struct{}\n\npub func (u User) Ping(x int) {}\n"
	final[1].Src = "package app\n\nimport m \"models\"\n\nfunc run() {\n    var u m.User\n    u.Ping(1)\n    _ = u\n}\n"

	s := seedServer(docs)
	_ = s.gxWorkspace() // 首建
	setDocText(s, final[0].URI, final[0].Src)
	setDocText(s, final[1].URI, final[1].Src)
	inc := s.gxWorkspace() // 逐文档增量

	full := gxcore.NewWorkspace(final)
	assertWsAgree(t, inc, full, final)
}

// 场景 3：文档集合变化（新增文档）→ 必须回退全量（NewWorkspace）。
func TestGxWorkspaceDocSetChangeFallsBackToFull(t *testing.T) {
	docs := gwiDocs()
	s := seedServer(docs)
	_ = s.gxWorkspace() // 首建：2 文档 + 2 包 = 4 次 Parse

	// 新增第三个文档，使集合变化。
	s.docs["file:///gwi_extra.gx"] = &document{Text: "package extra\npub func E(){}\n"}
	s.wsStamp++

	before := compiler.ParseCountForTest()
	_ = s.gxWorkspace()
	got := compiler.ParseCountForTest() - before
	// 全量：3 文档 + 3 包 = 6 次 Parse。
	if got != 6 {
		t.Fatalf("集合变化应回退全量 6 次 Parse（3 文档 + 3 包）, 得到 %d", got)
	}
}
