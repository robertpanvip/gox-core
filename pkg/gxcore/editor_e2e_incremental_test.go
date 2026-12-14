package gxcore

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// editor_e2e_incremental_test.go —— 评审第 11 轮：补齐验收矩阵。
//
// 本文件聚焦三件事：
//  1. 四查在【方法调用】锚点真正跑满 Definition/Hover/References/Rename；
//  2. 同名类型跨包时四查统一走 Project 同一身份入口（models.User ≠ accounts.User）；
//  3. 同一 Workspace 内 UpdateDocument 做 pub 变化 / import 变化 / 删除类型的
//     真增量，并验证旧引用/旧锚点/旧类型缓存无残留。

const (
	incModelsURI  = "file:///inc_models.gx"
	incAccountsURI = "file:///inc_accounts.gx"
	incAppURI     = "file:///inc_app.gx"
)

const incModelsSrc = "package models\n\npub type User struct{}\n\npub func (u User) Ping() {}\n"
const incAccountsSrc = "package accounts\n\npub type User struct{}\n\npub func (u User) Ping() {}\n"
const incAppSrc = "package app\n\nimport m \"models\"\nimport a \"accounts\"\n\nfunc run() {\n    var u m.User\n    u.Ping()\n}\n"

// assertFourQueriesAtMethodCall 在方法调用锚点 u.Ping() 验证四查落到期望的
// 声明 URI；Hover 的接收者身份前缀也必须指向 wantPkg。callTok 为 token 起点。
func assertFourQueriesAtMethodCall(t *testing.T, w *Workspace, wantDeclURI, wantPkg string, callLine, callTok int) {
	t.Helper()
	// Definition：方法声明精确落点。
	def := w.Definition(incAppURI, callLine, callTok+1)
	if def == nil || def.Name != "Ping" || def.Loc.URI != wantDeclURI || def.Loc.Line != 4 {
		t.Fatalf("Definition(Ping) 应落 %s:4, got %+v", wantDeclURI, def)
	}
	// Hover：接收者类型身份前缀必须与 Definition 同包。
	h := w.Hover(incAppURI, callLine, callTok+1)
	if h == nil || h.Name != "Ping" || !strings.Contains(h.TypeText, wantPkg+".User") {
		t.Fatalf("Hover 接收者应为 %s.User, got %+v", wantPkg, h)
	}
	// References：精确含调用点。
	refs := w.References(incAppURI, callLine, callTok+1)
	if !rangeAt(refs, incAppURI, callLine, callTok) {
		t.Fatalf("References 应含调用点 %s:%d:%d, got %+v", incAppURI, callLine, callTok, refs)
	}
	// Rename：声明落点 + 引用落点都与 Definition 同包一致。
	rt := w.RenameTargetAt(incAppURI, callLine, callTok+1)
	if rt == nil || rt.Name != "Ping" || rt.DeclRange.Start.URI != wantDeclURI ||
		!rangeAt(rt.RefRanges, incAppURI, callLine, callTok) {
		t.Fatalf("Rename 声明/引用应精确落 %s, got %+v", wantDeclURI, rt)
	}
}

func newIncWorkspace() *Workspace {
	return NewWorkspace([]WSDoc{
		{URI: incModelsURI, Src: incModelsSrc, ImportPath: "models"},
		{URI: incAccountsURI, Src: incAccountsSrc, ImportPath: "accounts"},
		{URI: incAppURI, Src: incAppSrc, ImportPath: "app"},
	})
}

// 同名类型场景：models.User 与 accounts.User 并存，app 用 m.User。四查必须
// 全部锁定 models.User，绝不因 Workspace 按名字索引而跳到 accounts.User。
func TestE2ESameNameTypesUnifyTypeKey(t *testing.T) {
	w := newIncWorkspace()
	l := strings.Split(incAppSrc, "\n")
	callTok := strings.Index(l[7], "Ping")
	typeCol := strings.Index(l[6], "User")

	assertFourQueriesAtMethodCall(t, w, incModelsURI, "models", 7, callTok)

	// 类型引用锚点：Definition/TypeDefinition/References/Rename 也都锁定 models。
	def := w.Definition(incAppURI, 6, typeCol)
	if def == nil || def.Loc.URI != incModelsURI || def.Name != "User" {
		t.Fatalf("同名类型 Definition 应落 models.User, got %+v", def)
	}
	if td := w.TypeDefinition(incAppURI, 6, typeCol); td == nil || td.Loc.URI != incModelsURI {
		t.Fatalf("同名类型 TypeDefinition 应落 models.User, got %+v", td)
	}
	if rt := w.RenameTargetAt(incAppURI, 6, typeCol); rt == nil || rt.DeclRange.Start.URI != incModelsURI {
		t.Fatalf("同名类型 Rename 应落 models.User, got %+v", rt)
	}
	if refs := w.References(incAppURI, 6, typeCol); !rangeAt(refs, incAppURI, 6, typeCol) {
		t.Fatalf("同名类型 References 应含 m.User 引用, got %+v", refs)
	}

	// 四查共用同一 Project 身份入口：ResolveTypeExprStrictEx(m.User) 必须得
	// 到 models.User，且该身份在 wsTypeIndex 有锚点——这正是 projectTypeKey 的
	// 采纳条件，保证 Definition/Hover/References/Rename 不会各自另起一套解析。
	fu := w.Project().FileUnit("app", incAppURI)
	if fu == nil {
		t.Fatal("app FileUnit 应存在")
	}
	key, amb := w.Project().ResolveTypeExprStrictEx(fu, "m.User")
	if amb || key != (compiler.TypeKey{Package: "models", Name: "User"}) {
		t.Fatalf("m.User 应严格解析为 models.User, got key=%+v amb=%v", key, amb)
	}
	if idx := w.types["models"]; idx == nil || idx.types["User"] == nil {
		t.Fatal("models.User 应在 wsTypeIndex 有声明锚点")
	}
}

// 修改 import 目标：m 从 models 改指 accounts，同一 Workspace 内四查即时
// 切到 accounts.User；旧包 models 的声明不再被任何查询命中（无旧引用残留）。
func TestE2EIncrementalImportTargetChange(t *testing.T) {
	w := newIncWorkspace()
	l := strings.Split(incAppSrc, "\n")
	callTok := strings.Index(l[7], "Ping")

	// 变更前：四查指向 models。
	assertFourQueriesAtMethodCall(t, w, incModelsURI, "models", 7, callTok)

	// 变更前：从 models.User 声明侧能查到 app 的 m.User 引用（建立基线，
	// 证明下面的"清理"断言不是空集上的恒真）。
	modelUserDeclCol := strings.Index("pub type User struct{}", "User")
	if before := countURIRefs(w.References(incModelsURI, 2, modelUserDeclCol), incAppURI); before == 0 {
		t.Fatalf("改 import 前 models.User 声明侧应有 app 引用, got 0")
	}

	changed := strings.Replace(incAppSrc, `import m "models"`, `import m "accounts"`, 1)
	if !w.UpdateDocument(incAppURI, changed) {
		t.Fatal("UpdateDocument 应成功改 import")
	}
	l2 := strings.Split(changed, "\n")
	callTok2 := strings.Index(l2[7], "Ping")

	// 变更后：四查指向 accounts，且 Hover 接收者身份也切到 accounts.User。
	assertFourQueriesAtMethodCall(t, w, incAccountsURI, "accounts", 7, callTok2)

	// 旧包 models.User 不再被 m.User 命中：identity 解析应改指 accounts。
	fu := w.Project().FileUnit("app", incAppURI)
	key, _ := w.Project().ResolveTypeExprStrictEx(fu, "m.User")
	if key.Package != "accounts" {
		t.Fatalf("改 import 后 m.User 应解析为 accounts.User, got %+v", key)
	}

	// P3：旧 models.User 的旧引用与旧 Rename 目标确实清理（从声明侧验证）。
	if after := countURIRefs(w.References(incModelsURI, 2, modelUserDeclCol), incAppURI); after != 0 {
		t.Fatalf("改 import 后 models.User 声明侧不应残留 app 旧引用, got %d", after)
	}
	if rt := w.RenameTargetAt(incModelsURI, 2, modelUserDeclCol); rt != nil &&
		countURIRefs(rt.RefRanges, incAppURI) != 0 {
		t.Fatalf("改 import 后 models.User 的 Rename 不应残留 app 旧目标, got %+v", rt.RefRanges)
	}
}

// 删除类型：从 models 删除 User 及其方法，同一 Workspace 内四查不再残留旧
// 声明/旧引用/旧类型缓存——连 PubDecl 锚点与 wsTypeIndex 项都随 rebuild 清理。
func TestE2EIncrementalDeleteTypeNoStale(t *testing.T) {
	w := newIncWorkspace()
	l := strings.Split(incAppSrc, "\n")
	callTok := strings.Index(l[7], "Ping")
	assertFourQueriesAtMethodCall(t, w, incModelsURI, "models", 7, callTok)

	// 删除 models.User 与 Ping，保留包声明。
	deleted := "package models\n"
	if !w.UpdateDocument(incModelsURI, deleted) {
		t.Fatal("UpdateDocument 应成功删除类型")
	}

	if def := w.Definition(incAppURI, 7, callTok+1); def != nil {
		t.Fatalf("删除类型后 Definition 不应残留旧方法声明, got %+v", def)
	}
	if h := w.Hover(incAppURI, 7, callTok+1); h != nil {
		t.Fatalf("删除类型后 Hover 不应残留旧类型信息, got %+v", h)
	}
	if refs := w.References(incAppURI, 7, callTok+1); len(refs) != 0 {
		t.Fatalf("删除类型后 References 不应残留旧引用, got %+v", refs)
	}
	if rt := w.RenameTargetAt(incAppURI, 7, callTok+1); rt != nil {
		t.Fatalf("删除类型后 Rename 不应残留旧目标, got %+v", rt)
	}
	// 索引层确认旧锚点已清理。
	if idx := w.types["models"]; idx != nil && idx.types["User"] != nil {
		t.Fatalf("删除类型后 wsTypeIndex 不应残留 User 项, got %+v", idx.types["User"])
	}
}
