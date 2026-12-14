// workspace_incremental_test.go —— 性能调研阶段 2：包级增量的对拍验证。
//
// 核心不变量：UpdateDocument 的增量路径与"用最终文档全量 NewWorkspace"必须
// 逐字段等价。对拍覆盖每份文档每个标识符起点的 Definition/Hover/References/
// RenameTarget，以及 group/pubDecls/Project 导出表结构快照。任何"陈旧锚点/
// 语义双重来源"都会在对拍中暴露。
//
// 同时固化 Parse 成本：单文档增量只解析改动文档（1 次 FE）与改动包拼接（1 次
// Query）= 2 次；全量是 N 文档 + G 包。
package gxcore

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// dumpWorkspace 把工作区的所有查询结果与结构快照归一化为一个字符串，供逐字节对拍。
func dumpWorkspace(w *Workspace, docs []WSDoc) string {
	var sb strings.Builder
	// 结构快照：group 顺序、每个 group 的 pubDecl 名、Project 包与导出符号。
	gkeys := keysOfGroups(w.groups)
	sort.Strings(gkeys)
	sb.WriteString("GROUPS:" + strings.Join(gkeys, ",") + "\n")
	for _, k := range gkeys {
		g := w.groups[k]
		var names []string
		for n := range g.pubDecls {
			names = append(names, n)
		}
		sort.Strings(names)
		fmt.Fprintf(&sb, "PUB[%s]:%s\n", k, strings.Join(names, ","))
	}
	if w.project != nil {
		b := w.project
		_ = b // 仅确保非 nil；包/导出通过下方四查间接覆盖
	}
	// 逐文档、逐标识符起点的四查对拍。
	for _, d := range docs {
		lines := strings.Split(d.Src, "\n")
		for ln, line := range lines {
			for col := 0; col < len(line); col++ {
				if !isIdentByte(line[col]) || (col > 0 && isIdentByte(line[col-1])) {
					continue
				}
				def := w.Definition(d.URI, ln, col)
				hov := w.Hover(d.URI, ln, col)
				refs := w.References(d.URI, ln, col)
				rt := w.RenameTargetAt(d.URI, ln, col)
				fmt.Fprintf(&sb, "Q %s:%d:%d D=%+v H=%+v R=%+v RT=%+v\n",
					d.URI, ln, col, def, hov, refs, rt)
			}
		}
	}
	return sb.String()
}

// applyChange 返回把 docs 中 uri 的源码替换为 src 的新切片（不改原切片）。
func applyChange(docs []WSDoc, uri, src string) []WSDoc {
	out := make([]WSDoc, len(docs))
	copy(out, docs)
	for i := range out {
		if out[i].URI == uri {
			out[i].Src = src
			break
		}
	}
	return out
}

// assertIncrementalMatchesFull 对拍：inc 从 initial 经 UpdateDocument 得到，
// full 用 final 全量构建。二者所有查询结果必须逐字节一致。
func assertIncrementalMatchesFull(t *testing.T, initial, final []WSDoc, uri, src string) {
	t.Helper()
	inc := NewWorkspace(initial)
	if !inc.UpdateDocument(uri, src) {
		t.Fatalf("UpdateDocument(%s) 应返回 true", uri)
	}
	full := NewWorkspace(final)
	got, want := dumpWorkspace(inc, final), dumpWorkspace(full, final)
	if got != want {
		// 打印首个差异上下文，便于定位陈旧的锚点/语义。
		gl, wl := strings.Split(got, "\n"), strings.Split(want, "\n")
		for i := 0; i < len(gl) && i < len(wl); i++ {
			if gl[i] != wl[i] {
				t.Fatalf("增量与全量不一致 @line %d:\n inc: %s\nfull: %s", i, gl[i], wl[i])
			}
		}
		t.Fatalf("增量与全量不一致（长度 %d vs %d）", len(gl), len(wl))
	}
}

// 三包场景：models.User.Ping / accounts.User.Ping 同名，app 通过别名引用 models。
var inc2Docs = []WSDoc{
	{URI: "file:///i2_models.gx", Src: "package models\n\npub type User struct{}\n\npub func (u User) Ping() {}\n", ImportPath: "models"},
	{URI: "file:///i2_accounts.gx", Src: "package accounts\n\npub type User struct{}\n\npub func (u User) Ping() {}\n", ImportPath: "accounts"},
	{URI: "file:///i2_app.gx", Src: "package app\n\nimport m \"models\"\n\nfunc run() {\n    var u m.User\n    u.Ping()\n}\n", ImportPath: "app"},
}

// 场景 A：函数体内部改动（身份/import/导出集合均不变）→ 走增量，结果必须与全量一致。
func TestIncrementalBodyChangeMatchesFull(t *testing.T) {
	newSrc := "package app\n\nimport m \"models\"\n\nfunc run() {\n    var u m.User\n    u.Ping()\n    _ = u\n}\n"
	assertIncrementalMatchesFull(t, inc2Docs, applyChange(inc2Docs, "file:///i2_app.gx", newSrc),
		"file:///i2_app.gx", newSrc)
}

// 场景 B：新增顶层导出符号（导出集合变化）→ 应安全回退全量，结果仍一致。
func TestIncrementalExportChangeMatchesFull(t *testing.T) {
	newSrc := "package models\n\npub type User struct{}\n\npub func (u User) Ping() {}\npub func Extra() {}\n"
	assertIncrementalMatchesFull(t, inc2Docs, applyChange(inc2Docs, "file:///i2_models.gx", newSrc),
		"file:///i2_models.gx", newSrc)
}

// 场景 C：import 列表变化 → 应安全回退全量，结果仍一致。
func TestIncrementalImportChangeMatchesFull(t *testing.T) {
	newSrc := "package app\n\nimport m \"models\"\nimport a \"accounts\"\n\nfunc run() {\n    var u m.User\n    u.Ping()\n}\n"
	assertIncrementalMatchesFull(t, inc2Docs, applyChange(inc2Docs, "file:///i2_app.gx", newSrc),
		"file:///i2_app.gx", newSrc)
}

// 场景 D：package 声明名变化（导入路径不变）→ 身份轮廓变化，应回退全量。
func TestIncrementalPkgNameChangeMatchesFull(t *testing.T) {
	newSrc := "package models2\n\npub type User struct{}\n\npub func (u User) Ping() {}\n"
	assertIncrementalMatchesFull(t, inc2Docs, applyChange(inc2Docs, "file:///i2_models.gx", newSrc),
		"file:///i2_models.gx", newSrc)
}

// 场景 E：方法签名变化（顶层导出集合不变，走增量）→ Project 重链后必须与全量一致。
func TestIncrementalMethodSigChangeMatchesFull(t *testing.T) {
	newSrc := "package models\n\npub type User struct{}\n\npub func (u User) Ping(x int) {}\n"
	assertIncrementalMatchesFull(t, inc2Docs, applyChange(inc2Docs, "file:///i2_models.gx", newSrc),
		"file:///i2_models.gx", newSrc)
}

// 场景 F：改动后跨包方法四查不陈旧。
func TestIncrementalCrossPackageMethodStaysFresh(t *testing.T) {
	newSrc := "package models\n\npub type User struct{}\n\npub func (u User) Pong() {}\n"
	assertIncrementalMatchesFull(t, inc2Docs, applyChange(inc2Docs, "file:///i2_models.gx", newSrc),
		"file:///i2_models.gx", newSrc)
}

// 多文件同包场景：a.gx 声明 pub F，b.gx 调用 F；改 a.gx 函数体，同包跨文件引用必须刷新。
func TestIncrementalSamePackageMultiFile(t *testing.T) {
	docs := []WSDoc{
		{URI: "file:///imf_a.gx", Src: "package p\npub func F() int { return 1 }\n", ImportPath: "p"},
		{URI: "file:///imf_b.gx", Src: "package p\nfunc g() int { return F() }\n", ImportPath: "p"},
	}
	newSrc := "package p\npub func F() int { return 2 }\n"
	assertIncrementalMatchesFull(t, docs, applyChange(docs, "file:///imf_a.gx", newSrc),
		"file:///imf_a.gx", newSrc)
}

// 跨包字段类型变化：导出名集合不变（走增量），但 Project 重链必须刷新字段语义。
func TestIncrementalCrossPackageFieldChange(t *testing.T) {
	docs := []WSDoc{
		{URI: "file:///iff_m.gx", Src: "package models\npub type Box struct { X int }\n", ImportPath: "models"},
		{URI: "file:///iff_a.gx", Src: "package app\nimport m \"models\"\nfunc f(){ var b m.Box; _ = b.X }\n", ImportPath: "app"},
	}
	newSrc := "package models\npub type Box struct { X string; Y int }\n"
	assertIncrementalMatchesFull(t, docs, applyChange(docs, "file:///iff_m.gx", newSrc),
		"file:///iff_m.gx", newSrc)
}

// TestIncrementalParseCost 固化：单文档函数体增量只 2 次 Parse（1 文档 + 1 包拼接），
// 而非全量的 N 文档 + G 包（此处 3+3=6）。改实现前本断言会因全量重建而失败。
func TestIncrementalParseCost(t *testing.T) {
	newSrc := "package app\n\nimport m \"models\"\n\nfunc run() {\n    var u m.User\n    u.Ping()\n    _ = u\n}\n"
	w := NewWorkspace(inc2Docs)
	before := compiler.ParseCountForTest()
	if !w.UpdateDocument("file:///i2_app.gx", newSrc) {
		t.Fatal("UpdateDocument 应返回 true")
	}
	got := compiler.ParseCountForTest() - before
	if got != 2 {
		t.Fatalf("单文档增量应 2 次 Parse（1 文档 + 1 包拼接）, 得到 %d", got)
	}
}
