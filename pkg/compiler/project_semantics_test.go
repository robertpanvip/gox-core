package compiler

import (
	"testing"
)

// P1(评审第4轮)：Project 类型语义投影——kind/字段类型/方法归属/公开性/别名，
// 全部由 Project 单一实现，不含任何文件坐标。
func TestProjectTypeSemantics(t *testing.T) {
	models := "package models\n" +
		"type User struct { Name string; Age int }\n" +
		"pub func (u User) Greet() string { return u.Name }\n" +
		"func (u User) hidden() {}\n" +
		"type ID = int\n" +
		"type Named interface { pub Do(x int) bool }\n"
	mainSrc := "package main\nimport m \"app/models\"\nfunc f() {}\n"
	proj := NewProject()
	proj.AddPackage("app/models", "models", models)
	proj.AddPackage("app/main", "main", mainSrc)
	proj.Link()

	key, exists := proj.TypeKeyByPath("app/models", "User")
	if !exists {
		t.Fatal("User 类型应存在")
	}
	sem := proj.TypeSemanticsOf(key)
	if sem == nil {
		t.Fatal("TypeSemanticsOf(User) 不应为 nil")
	}
	if sem.Kind != "struct" {
		t.Fatalf("User.Kind = %q, want struct", sem.Kind)
	}
	if got := sem.Fields["Name"]; got != "string" {
		t.Fatalf("User.Name 字段类型 = %q, want string", got)
	}
	if got := sem.Fields["Age"]; got != "int" {
		t.Fatalf("User.Age 字段类型 = %q, want int", got)
	}
	greet := sem.Methods["Greet"]
	if greet == nil || greet.Sig != "()->string" {
		t.Fatalf("User.Greet sig = %v, want ()->string", greet)
	}
	if greet != nil && !greet.Pub {
		t.Fatal("User.Greet 应 pub")
	}
	hidden := sem.Methods["hidden"]
	if hidden == nil || hidden.Pub {
		t.Fatalf("User.hidden 应存在且非 pub, got %+v", hidden)
	}
	if hidden != nil && hidden.Recv != key {
		t.Fatalf("hidden.Recv = %+v, want %+v", hidden.Recv, key)
	}

	// 别名：type ID = int → kind=alias, AliasTo=int。
	idKey, _ := proj.TypeKeyByPath("app/models", "ID")
	idSem := proj.TypeSemanticsOf(idKey)
	if idSem == nil || idSem.Kind != "alias" || idSem.AliasTo != "int" {
		t.Fatalf("ID 语义 = %+v, want kind=alias AliasTo=int", idSem)
	}

	// 接口方法：type Named interface { Do(x int) bool }。
	namedKey, _ := proj.TypeKeyByPath("app/models", "Named")
	namedSem := proj.TypeSemanticsOf(namedKey)
	if namedSem == nil || namedSem.Kind != "interface" {
		t.Fatalf("Named 语义 = %+v, want interface", namedSem)
	}
	do := namedSem.Methods["Do"]
	if do == nil || !do.Iface {
		t.Fatalf("Named.Do 应为接口方法, got %+v", do)
	}

	// 不存在的类型 → nil。
	if proj.TypeSemanticsOf(TypeKey{Package: "app/models", Name: "Missing"}) != nil {
		t.Fatal("不存在类型应返回 nil")
	}
}
