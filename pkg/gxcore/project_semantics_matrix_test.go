package gxcore

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// 评审第 4 轮 P2：语义一致性对拍矩阵。Project 是类型语义唯一权威；
// wsTypeIndex/编辑器图只是其投影镜像 + 锚点。逐场景锁定二者一致，且锁定
// 语义事实确实来自 Project（而非 Workspace 自己重新推导）。

// 辅助：从 Workspace 拿某 group identity 的 Project 语义投影。
func semOf(t *testing.T, w *Workspace, identity, typeName string) *compiler.TypeSemantics {
	t.Helper()
	key := compiler.TypeKey{Package: identity, Name: typeName}
	sem := w.Project().TypeSemanticsOf(key)
	if sem == nil {
		t.Fatalf("Project 缺 %s.%s 语义投影", identity, typeName)
	}
	return sem
}

// 场景1+3+4：两个不同路径的包声明同名类型；同名 package 声明；跨包字段与方法。
func TestMatrixSameTypeNameCrossPackage(t *testing.T) {
	docs := []WSDoc{
		{URI: "file:///a.gx", Src: "package models\npub type User struct { Name string }\npub func (u User) Greet() string { return u.Name }\n", ImportPath: "app/models"},
		{URI: "file:///b.gx", Src: "package models\npub type User struct { ID int }\npub func (u User) Greet() int { return u.ID }\n", ImportPath: "thirdparty/models"},
		{URI: "file:///m.gx", Src: "package main\nimport a \"app/models\"\nimport b \"thirdparty/models\"\nfunc f() { _ = a.User{}; _ = b.User{} }\n", ImportPath: "app/main"},
	}
	w := NewWorkspace(docs)
	p := w.Project()

	// 两个包都声明 User，身份不同。
	sa := semOf(t, w, "app/models", "User")
	sb := semOf(t, w, "thirdparty/models", "User")
	if sa.Fields["Name"] != "string" || sb.Fields["ID"] != "int" {
		t.Fatalf("同名类型跨包字段应各自独立: a.Name=%q b.ID=%q", sa.Fields["Name"], sb.Fields["ID"])
	}
	// 跨包字段/方法按显式 import alias 精确解析。
	if got := p.ResolveField("app/main", "a.User", "Name"); got == nil {
		t.Fatal("应解析 a.User.Name")
	}
	if got := p.ResolveField("app/main", "b.User", "ID"); got == nil {
		t.Fatal("应解析 b.User.ID")
	}
	if got := p.ResolveMethod("app/main", "a.User", "Greet"); got == nil || got.Kind != compiler.BFunc {
		t.Fatalf("a.User.Greet 应解析到方法绑定, got %v", got)
	}
	if got := p.ResolveMethod("app/main", "b.User", "Greet"); got == nil || got.Kind != compiler.BFunc {
		t.Fatalf("b.User.Greet 应解析到方法绑定, got %v", got)
	}
	// 方法签名（语义唯一来源）应各自独立：a.Greet()->string, b.Greet()->int。
	if sig := sa.Methods["Greet"].Sig; sig != "()->string" {
		t.Fatalf("a.User.Greet sig = %q, want ()->string", sig)
	}
	if sig := sb.Methods["Greet"].Sig; sig != "()->int" {
		t.Fatalf("b.User.Greet sig = %q, want ()->int", sig)
	}
	// 同名 package 声明（都叫 models）→ PackageByName 歧义，完整路径精确。
	if _, amb := p.PackageByNameEx("models"); !amb {
		t.Fatal("两个 models 包应报告歧义")
	}
	// wsTypeIndex 镜像：两个 group 的 User.kind 都来自 Project。
	for id, want := range map[string]string{"app/models": "struct", "thirdparty/models": "struct"} {
		idx := w.types[id]
		if idx == nil || idx.types["User"] == nil || idx.types["User"].kind != want {
			t.Fatalf("%s wsTypeIndex.User.kind 应与 Project 一致 (%q)", id, want)
		}
	}
}

// 场景2：显式 import alias 解析限定名；未导入的包名不得解析。
func TestMatrixExplicitImportAlias(t *testing.T) {
	docs := []WSDoc{
		{URI: "file:///m.gx", Src: "package models\npub type User struct { Name string }\n", ImportPath: "app/models"},
		{URI: "file:///a.gx", Src: "package main\nimport m \"app/models\"\nfunc f() {}\n", ImportPath: "app/main"},
	}
	w := NewWorkspace(docs)
	p := w.Project()
	if p.ResolveField("app/main", "m.User", "Name") == nil {
		t.Fatal("import 别名 m 应解析 m.User.Name")
	}
	if p.ResolveField("app/main", "models.User", "Name") != nil {
		t.Fatal("未以 models 别名导入，包名 models.User 不应解析")
	}
	key, amb := p.TypeKeyOf("app/main", "m.User")
	if amb || key != (compiler.TypeKey{Package: "app/models", Name: "User"}) {
		t.Fatalf("TypeKeyOf(m.User) = %+v amb=%v", key, amb)
	}
}

// 场景5：类型别名与循环别名——语义投影给出 aliasTo，别名展开不死循环。
func TestMatrixAliasAndCircularAlias(t *testing.T) {
	docs := []WSDoc{
		{URI: "file:///al.gx", Src: "package aliaspkg\npub type ID = int\npub type Name = string\n", ImportPath: "app/alias"},
		{URI: "file:///cy.gx", Src: "package cyc\ntype A = B\ntype B = A\n", ImportPath: "app/cyc"},
	}
	w := NewWorkspace(docs)
	idSem := semOf(t, w, "app/alias", "ID")
	if idSem.Kind != "alias" || idSem.AliasTo != "int" {
		t.Fatalf("ID 别名语义 = %+v, want alias->int", idSem)
	}
	nameSem := semOf(t, w, "app/alias", "Name")
	if nameSem.Kind != "alias" || nameSem.AliasTo != "string" {
		t.Fatalf("Name 别名语义 = %+v, want alias->string", nameSem)
	}
	// 循环别名：两边都能投影；wsTypeIndex 镜像 kind=alias，aliasTo 非空。
	a := semOf(t, w, "app/cyc", "A")
	b := semOf(t, w, "app/cyc", "B")
	if a.Kind != "alias" || b.Kind != "alias" || a.AliasTo == "" || b.AliasTo == "" {
		t.Fatalf("循环别名应都为 alias 且有目标: A=%+v B=%+v", a, b)
	}
	// 别名展开查询不死循环（带 seen 访问集合）。
	if got := w.expandNamedType("", "A", w.groups["app/cyc"], map[string]bool{}); got == "" {
		t.Fatal("循环别名展开不应返回空")
	}
	// wsTypeIndex 镜像 aliasTo 与 Project 一致。
	if idx := w.types["app/cyc"]; idx == nil || idx.types["A"].aliasTo != a.AliasTo {
		t.Fatalf("wsTypeIndex.A.aliasTo 应等于 Project: %q vs %q", idx.types["A"].aliasTo, a.AliasTo)
	}
}

// 场景6：私有与公开方法——pub 归属由 Project 给出，wsTypeIndex 镜像一致。
func TestMatrixPublicPrivateMethods(t *testing.T) {
	docs := []WSDoc{
		{URI: "file:///s.gx", Src: "package svc\npub type Svc struct{}\npub func (s Svc) Public() {}\nfunc (s Svc) private() {}\n", ImportPath: "app/svc"},
	}
	w := NewWorkspace(docs)
	sem := semOf(t, w, "app/svc", "Svc")
	if sem.Methods["Public"] == nil || !sem.Methods["Public"].Pub {
		t.Fatal("Public 方法应 pub")
	}
	if sem.Methods["private"] == nil || sem.Methods["private"].Pub {
		t.Fatal("private 方法应非 pub")
	}
	idx := w.types["app/svc"]
	// 具名方法进 idx.methods[Svc]。
	if idx == nil || idx.methods["Svc"] == nil {
		t.Fatal("wsTypeIndex 应有 Svc 方法表")
	}
	if idx.methods["Svc"]["Public"] == nil || !idx.methods["Svc"]["Public"].pub {
		t.Fatal("wsTypeIndex.Public.pub 应与 Project 一致（true）")
	}
	if idx.methods["Svc"]["private"] == nil || idx.methods["Svc"]["private"].pub {
		t.Fatal("wsTypeIndex.private.pub 应与 Project 一致（false）")
	}
}

// 场景7+8：删除文件、更新 package 声明后，Project 语义随之变化且索引同步。
func TestMatrixIncrementalSemantics(t *testing.T) {
	p := compiler.NewProject()
	p.AddPackage("app/p", "p", "package p\npub type T struct { A int }\n")
	p.Link()
	if sem := p.TypeSemanticsOf(compiler.TypeKey{Package: "app/p", Name: "T"}); sem == nil || sem.Fields["A"] != "int" {
		t.Fatalf("初始 T.A 应为 int, got %+v", sem)
	}

	// 更新文件：字段类型 int -> string，无需手动 Link（顶层查询自动重链）。
	p.UpdateFile("app/p", "app/p#0", "package p\npub type T struct { A string }\n")
	if sem := p.TypeSemanticsOf(compiler.TypeKey{Package: "app/p", Name: "T"}); sem == nil || sem.Fields["A"] != "string" {
		t.Fatalf("更新后 T.A 应为 string, got %+v", sem)
	}

	// 更新 package 声明名：语义身份（路径）不变，byName 同步。
	p.UpdateFile("app/p", "app/p#0", "package renamed\npub type T struct { A bool }\n")
	if sem := p.TypeSemanticsOf(compiler.TypeKey{Package: "app/p", Name: "T"}); sem == nil || sem.Fields["A"] != "bool" {
		t.Fatalf("改名后 T.A 应为 bool, got %+v", sem)
	}
	if p.PackageByName("p") != nil || p.PackageByName("renamed") == nil {
		t.Fatal("package 改名后 byName 应同步")
	}

	// 删除文件：包清空后语义消失。
	p.RemoveFile("app/p", "app/p#0")
	if sem := p.TypeSemanticsOf(compiler.TypeKey{Package: "app/p", Name: "T"}); sem != nil {
		t.Fatalf("删除文件后 T 语义应消失, got %+v", sem)
	}
}

// 场景：wsTypeIndex 的每个语义字段都等于 Project 投影（对称性，防止局部再次漂移）。
func TestMatrixTypeIndexIsProjectMirror(t *testing.T) {
	docs := []WSDoc{
		{URI: "file:///m.gx", Src: "package models\npub type User struct { Name string; Age int }\npub func (u User) Greet() string { return u.Name }\nfunc (u User) hidden() {}\ntype ID = int\n", ImportPath: "app/models"},
	}
	w := NewWorkspace(docs)
	p := w.Project()
	for identity, idx := range w.types {
		for name, td := range idx.types {
			sem := p.TypeSemanticsOf(compiler.TypeKey{Package: identity, Name: name})
			if sem == nil {
				t.Errorf("%s.%s 在 Project 中缺语义", identity, name)
				continue
			}
			if td.kind != sem.Kind {
				t.Errorf("%s.%s kind: idx=%q proj=%q", identity, name, td.kind, sem.Kind)
			}
			if td.aliasTo != sem.AliasTo {
				t.Errorf("%s.%s aliasTo: idx=%q proj=%q", identity, name, td.aliasTo, sem.AliasTo)
			}
			for f, ft := range sem.Fields {
				if td.fields[f] != ft {
					t.Errorf("%s.%s.%s: idx=%q proj=%q", identity, name, f, td.fields[f], ft)
				}
			}
			for mn, ms := range sem.Methods {
				// 统一取值：接口方法在 td.methods，具名方法在 idx.methods[recvName]。
				// 评审第 5 轮：旧实现对具名方法只查存在性、未比较 sig/pub，属断言漏洞。
				mi := td.methods[mn]
				if mi == nil && idx.methods[name] != nil {
					mi = idx.methods[name][mn]
				}
				if mi == nil {
					t.Errorf("%s.%s.%s 方法在 Project 有但索引无（接口表与具名表均未命中）", identity, name, mn)
					continue
				}
				if mi.sig != ms.Sig || mi.pub != ms.Pub {
					t.Errorf("%s.%s.%s: idx sig=%q pub=%v proj sig=%q pub=%v",
						identity, name, mn, mi.sig, mi.pub, ms.Sig, ms.Pub)
				}
			}
		}
	}
}
