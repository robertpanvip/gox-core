package compiler

import (
	"testing"
)

// 本文件复现全仓库审查第一轮问题7：Project.Link 合并 fu.Res.File.Names 时未排除
// BImport，导致同包不同文件同名 import alias 被误判为包级重复声明；大写别名还会
// 被误加入包级 exports。

// TestAudit_LinkNoDuplicateForFileScopedAlias 同包两文件用同名 alias 指向不同包，
// Link 后不应产生针对该 alias 的 ReportDuplicateDecl。
func TestAudit_LinkNoDuplicateForFileScopedAlias(t *testing.T) {
	proj := NewProject()
	proj.AddPackage("app/models", "models", "package models\ntype User struct { A string }\n")
	proj.AddPackage("thirdparty/models", "models", "package models\ntype User struct { B string }\n")
	proj.AddFile("app", "a.gx", "package app\nimport m \"app/models\"\nfunc a() { _ = m.User{} }\n")
	proj.AddFile("app", "b.gx", "package app\nimport m \"thirdparty/models\"\nfunc b() { _ = m.User{} }\n")
	proj.Link()

	for _, r := range proj.Reports() {
		if r.Kind == ReportDuplicateDecl && r.Name == "m" {
			t.Fatalf("文件级 import alias m 不应被误判为包级重复声明: %v", r)
		}
	}
}

// TestAudit_LinkNoUpperAliasExport 大写 import alias 不应被合并进包级 exports
// （import 是文件级作用域，不属于包级符号）。
func TestAudit_LinkNoUpperAliasExport(t *testing.T) {
	proj := NewProject()
	proj.AddPackage("app/Model", "Model", "package Model\ntype User struct {}\n")
	proj.AddFile("app", "a.gx", "package app\nimport Model \"app/Model\"\nfunc a() { _ = Model.User{} }\n")
	proj.Link()

	// 通过项目 API 查包级导出：大写别名 Model 不应作为包级导出符号。
	p := proj.Package("app")
	if p == nil {
		t.Fatal("无 app 包")
	}
	if b := p.Export("Model"); b != nil && b.Kind == BImport {
		t.Fatalf("大写 import alias Model 不应进入包级 exports: %v", b)
	}
}
