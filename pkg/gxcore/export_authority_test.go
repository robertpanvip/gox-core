package gxcore

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// export_authority_test.go —— 评审第 13 轮：Project 导出语义与 Workspace 声明
// 索引的一致性回归。三处职责边界逐一锁定：
//
//  1. 大写导出（无 pub）：Project 用 isExportedName（大写 OR pub）判定导出，
//     Workspace.buildPubDecls 必须同口径收锚点，否则跨包导航全失败；
//  2. 重复导出声明：Project.Link kept-first，Workspace 也必须保留第一个；
//  3. import 路径兜底：Workspace 不能自己猜包，必须消费 Project 的权威解析
//     （完整路径精确 + 按 package 声明名末段 + 歧义判定）。

// S1：大写导出声明（无 pub）必须能跨包导航。
// models 的 User/Ping 都是大写但没写 pub；Project 视为导出，Workspace 四查
// 必须同样能落到这些声明——不能因 buildPubDecls 只认 pub 而导航失败。
func TestUppercaseExportCrossPackageNavigation(t *testing.T) {
	const m = "package models\n\ntype User struct{}\n\nfunc (u User) Ping() {}\n"
	const c = "package app\n\nimport m \"models\"\n\nfunc run() {\n    var u m.User\n    u.Ping()\n}\n"
	w := NewWorkspace([]WSDoc{
		{URI: incModelsURI, Src: m, ImportPath: "models"},
		{URI: incAppURI, Src: c, ImportPath: "app"},
	})

	// 前置：Project 认可大写导出。
	if w.Project().Export("models", "User") == nil {
		t.Fatal("前置：Project.Export(models,User) 应非 nil（大写即导出）")
	}
	if w.Project().Export("models", "Ping") == nil {
		t.Fatal("前置：Project.Export(models,Ping) 应非 nil（大写即导出）")
	}

	cl := strings.Split(c, "\n")
	typeCol := strings.Index(cl[5], "User")
	callTok := strings.Index(cl[6], "Ping")

	// 类型名锚点：Definition/References/Rename 都应落 models 声明。
	if def := w.Definition(incAppURI, 5, typeCol); def == nil || def.Loc.URI != incModelsURI ||
		def.Loc.Line != 2 || def.Name != "User" {
		t.Fatalf("大写导出 m.User Definition 应落 models:2, got %+v", def)
	}
	if refs := w.References(incAppURI, 5, typeCol); !rangeAt(refs, incAppURI, 5, typeCol) {
		t.Fatalf("大写导出 m.User References 应含引用点, got %+v", refs)
	}
	if rt := w.RenameTargetAt(incAppURI, 5, typeCol); rt == nil || rt.DeclRange.Start.URI != incModelsURI {
		t.Fatalf("大写导出 m.User Rename 应落 models 声明, got %+v", rt)
	}

	// 方法调用锚点：四查全跑满，落到 models 的 Ping 声明。
	assertFourQueriesAtMethodCall(t, w, incModelsURI, "models", 6, callTok)
}

// S2：重复导出声明 kept-first。两个 pub func User 同名，Project.Link 保留
// 第一个（line2），Workspace.pubDecls 也须保留第一个，不能覆盖成第二个。
func TestDuplicateExportKeptFirst(t *testing.T) {
	const m = "package models\n\npub func User() {}\npub func User() {}\n"
	const c = "package app\n\nimport m \"models\"\n\nfunc run() {\n    m.User()\n}\n"
	w := NewWorkspace([]WSDoc{
		{URI: "file:///m.gx", Src: m, ImportPath: "models"},
		{URI: "file:///c.gx", Src: c, ImportPath: "app"},
	})

	if w.Project().Export("models", "User") == nil {
		t.Fatal("前置：Project.Export(models,User) 应非 nil")
	}

	cl := strings.Split(c, "\n")
	callTok := strings.Index(cl[5], "User")
	def := w.Definition("file:///c.gx", 5, callTok+1)
	if def == nil || def.Loc.URI != "file:///m.gx" || def.Loc.Line != 2 {
		t.Fatalf("重复声明 Definition 应 kept-first 落 m.gx:2（第一个 User），got %+v", def)
	}
}

// S3：import 路径兜底必须与 Project 一致。包以完整路径 example.com/models
// 登记（package 声明名为 models），消费方写 import m "models"。Project 通过
// 末段 + package 声明名解析到该包；Workspace.groupForImportPath 必须消费
// Project 结果，不能再用自己的 groups[末段] 猜（那是 nil）。
func TestImportFallbackConsultsProject(t *testing.T) {
	const m = "package models\n\npub type User struct{}\n\npub func (u User) Ping() {}\n"
	const c = "package app\n\nimport m \"models\"\n\nfunc run() {\n    var u m.User\n    u.Ping()\n}\n"
	w := NewWorkspace([]WSDoc{
		{URI: "file:///m.gx", Src: m, ImportPath: "example.com/models"},
		{URI: "file:///c.gx", Src: c, ImportPath: "app"},
	})

	// Project 权威：末段 "models" 按 package 声明名解析到 example.com/models。
	pkg, amb := w.Project().ResolveImportTarget("models")
	if amb || pkg == nil || pkg.Path != "example.com/models" {
		t.Fatalf("Project.ResolveImportTarget(models) 应解析到 example.com/models, got pkg=%v amb=%v", pkg, amb)
	}
	// Workspace 必须复用同一结果：groupForImportPath 落到同一 group。
	g := w.groupForImportPath("models")
	if g == nil || g.identity != "example.com/models" {
		t.Fatalf("groupForImportPath(models) 应消费 Project 落到 example.com/models, got %+v", g)
	}

	cl := strings.Split(c, "\n")
	typeCol := strings.Index(cl[5], "User")
	if def := w.Definition("file:///c.gx", 5, typeCol); def == nil || def.Loc.URI != "file:///m.gx" {
		t.Fatalf("末段兜底 m.User Definition 应落目标包声明, got %+v", def)
	}
}

// S3-歧义：末段命中多个 package 声明名时，Project 报歧义，Workspace 不得
// 静默选一个 group（旧 fallback 会猜到 groups[末段]，相当于忽略歧义）。
func TestImportFallbackAmbiguousNoGuess(t *testing.T) {
	w := NewWorkspace([]WSDoc{
		{URI: "file:///a.gx", Src: "package models\npub type A int\n", ImportPath: "a/models"},
		{URI: "file:///b.gx", Src: "package models\npub type B int\n", ImportPath: "b/models"},
	})
	pkg, amb := w.Project().ResolveImportTarget("models")
	if !amb || pkg != nil {
		t.Fatalf("末段 models 命中两个 package 声明名应歧义, got pkg=%v amb=%v", pkg, amb)
	}
	if g := w.groupForImportPath("models"); g != nil {
		t.Fatalf("歧义 import Workspace 不应猜到任一 group, got %+v", g)
	}
}

// 保证 compiler 包被引用（ResolveImportTarget 返回 *compiler.Package）。
var _ *compiler.Package
