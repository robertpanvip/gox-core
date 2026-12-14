package compiler

import "testing"

// P0-1：增量更新 API（RemoveFile / UpdateFile）与跨包查询入口（ResolveField /
// ResolveMethod）、歧义报告（Reports）专项测试。

func TestProjectIncrementalUpdate(t *testing.T) {
	a := "package p\ntype T struct { V int }\nfunc Old() int { return 1 }\n"
	b := "package p\nfunc Use() int { return Old() }\n"
	proj := NewProject()
	proj.AddPackage("app/p", "p", a, b)
	pkg := proj.Package("app/p")
	if len(pkg.Files) != 2 {
		t.Fatalf("初始文件数 = %d, want 2", len(pkg.Files))
	}

	// UpdateFile：把 Old 改成返回 string，只重建该文件。
	nf := proj.UpdateFile("app/p", "app/p", "package p\ntype T struct { V int }\nfunc Old() string { return \"x\" }\n")
	// AddPackage 用相同路径作文件名，UpdateFile 命中首个。
	if nf == nil {
		t.Fatal("UpdateFile 未命中")
	}
	if proj.linked {
		t.Fatal("UpdateFile 后项目应标记为未链接")
	}
	proj.Link()
	if got := proj.Lookup("app/p", "Old").Type.String(); got != "string" {
		t.Errorf("更新后 Old 返回类型 = %q, want string", got)
	}

	// RemoveFile：移除首个文件（含类型 T），RemoveFile 应成功并标记未链接。
	if !proj.RemoveFile("app/p", "app/p") {
		t.Fatal("RemoveFile 未命中")
	}
	if len(proj.Package("app/p").Files) != 1 {
		t.Fatalf("移除后文件数 = %d, want 1", len(proj.Package("app/p").Files))
	}
}

func TestProjectResolveFieldMethod(t *testing.T) {
	models := "package models\ntype User struct { Name string }\nfunc (u User) Greet() string { return u.Name }\n"
	mainSrc := "package main\nimport \"app/models\"\nfunc f() {}\n"
	proj := NewProject()
	proj.AddPackage("app/models", "models", models)
	proj.AddPackage("app/main", "main", mainSrc)
	proj.Link()

	if b := proj.ResolveField("app/main", "models.User", "Name"); b == nil || b.Kind != BField {
		t.Fatalf("ResolveField(models.User, Name) = %v, want field binding", b)
	}
	if b := proj.ResolveMethod("app/main", "User", "Greet"); b == nil || b.Kind != BFunc {
		t.Fatalf("ResolveMethod(User, Greet) = %v, want func binding", b)
	}
	if b := proj.ResolveField("app/main", "models.User", "Missing"); b != nil {
		t.Fatalf("ResolveField(Missing) = %v, want nil", b)
	}
}

func TestProjectReportsAmbiguity(t *testing.T) {
	// 同包两个文件声明同名函数 → 应记录重复声明报告，但不崩溃、仍取第一个。
	a := "package p\nfunc Dup() int { return 1 }\n"
	b := "package p\nfunc Dup() int { return 2 }\n"
	proj := NewProject()
	proj.AddPackage("app/p", "p", a, b)
	proj.Link()

	reports := proj.Reports()
	found := false
	for _, r := range reports {
		if r.Kind == ReportDuplicateDecl && r.Name == "Dup" {
			found = true
		}
	}
	if !found {
		t.Fatalf("未记录重复声明 Dup 报告: %v", reports)
	}
	// 语义仍可用：取第一个声明。
	if proj.Lookup("app/p", "Dup") == nil {
		t.Fatal("重复声明后 Lookup 应仍可用")
	}
	// Reports 返回副本：修改不影响内部。
	reports[0].Name = "MUTATED"
	if proj.Reports()[0].Name == "MUTATED" {
		t.Fatal("Reports 应返回快照副本")
	}
}

// P0-2：Project.AddFile/UpdateFile 每份源码恰好一次 Parse（ParseContext 统一），
// FileUnit 的 FE/Root/Res 指向同一棵树与同一个 Resolver。
func TestProjectSingleParsePerFile(t *testing.T) {
	srcA := "package p\ntype T struct { V int }\n"
	srcB := "package p\nfunc F() int { return 1 }\n"
	before := ParseCountForTest()
	proj := NewProject()
	proj.AddFile("app/p", "a.gx", srcA)
	proj.AddFile("app/p", "b.gx", srcB)
	got := ParseCountForTest() - before
	if got != 2 {
		t.Fatalf("AddFile 两份源码应恰好 2 次 Parse，得到 %d", got)
	}
	pkg := proj.Package("app/p")
	fu := pkg.Files[0]
	if fu.FE == nil || fu.FE.Root != fu.Root || fu.FE.Resolver != fu.Res {
		t.Fatal("FileUnit 的 FE/Root/Res 未共享同一解析上下文")
	}
	if fu.FE.Source != srcA {
		t.Fatalf("FE.Source = %q, want %q", fu.FE.Source, srcA)
	}

	// UpdateFile 也恰好一次 Parse。
	before = ParseCountForTest()
	proj.UpdateFile("app/p", "a.gx", "package p\ntype T struct { W int }\n")
	got = ParseCountForTest() - before
	if got != 1 {
		t.Fatalf("UpdateFile 应恰好 1 次 Parse，得到 %d", got)
	}
	if proj.Package("app/p").Files[0].FE.Root != proj.Package("app/p").Files[0].Root {
		t.Fatal("UpdateFile 后 FE/Root 未共享")
	}
}
