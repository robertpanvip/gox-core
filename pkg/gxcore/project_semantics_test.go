package gxcore

import "testing"

// P1-6：Project 与 wsTypeIndex 对同一批文档应得出一致的类型身份/成员语义。
// 这是「wsTypeIndex 的语义可由 Project 提供、锚点留 Workspace」边界的实证；
// 若两者漂移，说明 Workspace 仍在维护独立的类型语义，需要进一步收敛。
func TestProjectTypeSemanticsAgreeWithTypeIndex(t *testing.T) {
	docs := []WSDoc{
		{URI: "file:///m.gx", Src: "package models\npub type User struct { Name string; Age int }\n", ImportPath: "app/models"},
		{URI: "file:///a.gx", Src: "package main\nimport m \"app/models\"\nfunc f() { u := m.User{}; _ = u.Name }\n", ImportPath: "app/main"},
	}
	w := NewWorkspace(docs)
	proj := w.Project()
	if proj == nil {
		t.Fatal("Workspace 应持有 Project")
	}

	// 类型身份：Project 声明 app/models.User，wsTypeIndex 联合 AST 也应Declaration。
	if proj.Export("app/models", "User") == nil {
		t.Fatal("Project 应有 app/models.User 导出类型")
	}
	idx := w.types["app/models"]
	if idx == nil || idx.types["User"] == nil {
		t.Fatal("wsTypeIndex 应有 User 类型声明")
	}
	if idx.types["User"].kind != "struct" {
		t.Fatalf("wsTypeIndex User.kind = %q, want struct", idx.types["User"].kind)
	}
	// 成员语义一致：两边都应能定位 Name 字段。
	if proj.ResolveField("app/main", "m.User", "Name") == nil {
		t.Fatal("Project 应解析 app/models.User.Name（按 import 别名 m）")
	}
	if _, ok := idx.types["User"].fields["Name"]; !ok {
		t.Fatal("wsTypeIndex.User.fields 应有 Name")
	}
	// compiler 是唯一语义源：Project 与 wsTypeIndex 都从 compiler.TypeView/FieldView
	// 投影，二者对「User 是 struct、含 Name 字段」的结论一致（本测试锁定该一致性）。
}
