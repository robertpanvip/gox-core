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
	// AddPackage 用「app/p#0」「app/p#1」作唯一文件名，UpdateFile 精确命中首个。
	nf := proj.UpdateFile("app/p", "app/p#0", "package p\ntype T struct { V int }\nfunc Old() string { return \"x\" }\n")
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
	if !proj.RemoveFile("app/p", "app/p#0") {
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

// P0-1：跨包类型查询按 import 映射精确解析前缀，不被当前包同名类型截胡。
func TestResolveFieldQualifierByImport(t *testing.T) {
	// 当前包 main 自己也声明了 User{Local}，import 的 models 包声明 User{Name}。
	mainSrc := "package main\nimport \"app/models\"\ntype User struct { Local int }\nfunc f() {}\n"
	models := "package models\ntype User struct { Name string }\n"
	proj := NewProject()
	proj.AddPackage("app/models", "models", models)
	proj.AddPackage("app/main", "main", mainSrc)
	proj.Link()

	// 限定名必须走 import → models.User，取 Name 字段，不能返回当前包 User.Local。
	b, amb := proj.ResolveFieldEx("app/main", "models.User", "Name")
	if amb || b == nil || b.Kind != BField {
		t.Fatalf("ResolveFieldEx(models.User, Name) = %v, amb=%v, want models.Name", b, amb)
	}
	// 裸名 User 先查当前包自身声明 → Local。
	if b := proj.ResolveField("app/main", "User", "Local"); b == nil || b.Kind != BField {
		t.Fatalf("裸名 User 应命中当前包 Local 字段, got %v", b)
	}
	// 限定名前缀无法解析到声明该类型的包 → nil，不退化为裸名猜测。
	if b := proj.ResolveField("app/main", "unknown.User", "Local"); b != nil {
		t.Fatalf("无法解析的前缀不应返回当前包字段, got %v", b)
	}
}

// P0-1：两个包都声明 User，裸名查询无当前包声明时返回歧义而非默认取第一个。
func TestResolveFieldAmbiguousBareName(t *testing.T) {
	a := "package a\ntype User struct { A string }\n"
	b := "package b\ntype User struct { B string }\n"
	caller := "package main\nfunc f() {}\n"
	proj := NewProject()
	proj.AddPackage("app/a", "a", a)
	proj.AddPackage("app/b", "b", b)
	proj.AddPackage("app/main", "main", caller)
	proj.Link()

	// main 未声明 User，裸名全局两包命中 → 歧义。
	binding, amb := proj.ResolveFieldEx("app/main", "User", "A")
	if !amb {
		t.Fatalf("裸名 User 两包声明应返回 ambiguous=true, got binding=%v amb=%v", binding, amb)
	}
	if binding != nil {
		t.Fatalf("歧义时不应返回具体 Binding, got %v", binding)
	}
	// 源码级限定名必须严格按 import alias：main 未 import a，故 a.User 不得命中。
	if got := proj.ResolveField("app/main", "a.User", "A"); got != nil {
		t.Fatalf("未 import 的包名 a 不应解析到字段, got %v", got)
	}
	// 内部身份查询走 TypeKey 显式路径（完整导入路径），不受 import 约束。
	key, exists := proj.TypeKeyByPath("app/a", "User")
	if !exists || key.Package != "app/a" || key.Name != "User" {
		t.Fatalf("TypeKeyByPath(app/a, User) = %+v exists=%v, want app/a.User", key, exists)
	}
	if got := proj.ResolveFieldByKey(key, "A"); got == nil || got.Kind != BField {
		t.Fatalf("ResolveFieldByKey(app/a.User, A) 应精确命中, got %v", got)
	}
}

// P0-2：重复声明时 Lookup 与 Export 必须返回同一份 Binding（首个），不得被后续覆盖截胡。
func TestLookupExportConsistentOnDuplicate(t *testing.T) {
	publicDup := "package p\npub type User struct { A int }\n"
	// 第二个文件声明同名 pub User——重复声明，应保留首个。
	publicDup2 := "package p\npub type User struct { B string }\n"
	proj := NewProject()
	proj.AddPackage("app/p", "p", publicDup, publicDup2)
	proj.Link()

	lookup := proj.Lookup("app/p", "User")
	export := proj.Export("app/p", "User")
	if lookup == nil || export == nil {
		t.Fatalf("Lookup/Export 不应为 nil: lookup=%v export=%v", lookup, export)
	}
	if lookup != export {
		t.Fatalf("重复声明后 Lookup 与 Export 应返回同一 Binding, lookup=%p export=%p", lookup, export)
	}
	// 应有重复声明诊断。
	found := false
	for _, r := range proj.Reports() {
		if r.Kind == ReportDuplicateDecl && r.Name == "User" {
			found = true
		}
	}
	if !found {
		t.Fatal("重复声明 User 应产生 ReportDuplicateDecl 诊断")
	}
}

// P1-3：RemoveFile 删掉包内最后一个文件后应清理空包（packages/byName/order）。
func TestRemoveFileDropsEmptyPackage(t *testing.T) {
	proj := NewProject()
	proj.AddPackage("app/only", "only", "package only\nfunc F() {}\n")
	proj.Link()
	if proj.Package("app/only") == nil {
		t.Fatal("初始应有 app/only 包")
	}
	if !proj.RemoveFile("app/only", "app/only#0") {
		t.Fatal("RemoveFile 未命中")
	}
	if proj.Package("app/only") != nil {
		t.Fatal("删除最后一个文件后应清理空包")
	}
	if proj.PackageByName("only") != nil {
		t.Fatal("空包应从 byName 清理")
	}
	if proj.Export("app/only", "F") != nil {
		t.Fatal("空包不应再命中导出符号")
	}
}

// P1-3：UpdateFile 改 package 声明时同步 Package.Name 与 byName。
func TestUpdateFileRenamesPackage(t *testing.T) {
	proj := NewProject()
	proj.AddPackage("app/p", "oldname", "package oldname\nfunc F() {}\n")
	proj.Link()
	if proj.PackageByName("oldname") == nil {
		t.Fatal("初始 byName 应有 oldname")
	}
	proj.UpdateFile("app/p", "app/p#0", "package newname\nfunc F() {}\n")
	proj.Link()
	if proj.PackageByName("oldname") != nil {
		t.Fatal("改名后 byName 不应残留 oldname")
	}
	if proj.PackageByName("newname") == nil {
		t.Fatal("改名后 byName 应有 newname")
	}
	pkg := proj.Package("app/p")
	if pkg == nil || pkg.Name != "newname" {
		t.Fatalf("Package.Name 应更新为 newname, got %v", pkg)
	}
}

// P1-3：未 Link 状态下顶层查询自动重链，不返回过期语义。
func TestQueryAutoRelinksAfterUpdate(t *testing.T) {
	proj := NewProject()
	proj.AddPackage("app/p", "p", "package p\nfunc F() int { return 1 }\n")
	proj.Link()
	if got := proj.Lookup("app/p", "F").Type.String(); got != "int" {
		t.Fatalf("初始 F 类型 = %q", got)
	}
	// 更新但不手动 Link——顶层查询应自动重链后返回新语义。
	proj.UpdateFile("app/p", "app/p#0", "package p\nfunc F() string { return \"x\" }\n")
	if proj.IsLinked() {
		t.Fatal("UpdateFile 后应未链接")
	}
	if got := proj.Lookup("app/p", "F").Type.String(); got != "string" {
		t.Fatalf("自动重链后 F 类型应为 string, got %q", got)
	}
	if !proj.IsLinked() {
		t.Fatal("自动重链后 IsLinked 应为 true")
	}
}

// P0(评审第4轮)：同一 package 名由不同路径声明时 byName 必须表达歧义，
// PackageByName 返回 nil，PackageByNameEx 报告 ambiguous；完整路径仍可精确取包。
func TestPackageByNameAmbiguous(t *testing.T) {
	proj := NewProject()
	proj.AddPackage("app/models", "models", "package models\ntype A struct{}\n")
	proj.AddPackage("thirdparty/models", "models", "package models\ntype B struct{}\n")
	proj.Link()

	if got := proj.PackageByName("models"); got != nil {
		t.Fatalf("两包同名 models，PackageByName 应返回 nil（歧义）, got %v", got.Path)
	}
	pkg, amb := proj.PackageByNameEx("models")
	if !amb || pkg != nil {
		t.Fatalf("PackageByNameEx(models) 应 ambiguous=true pkg=nil, got pkg=%v amb=%v", pkg, amb)
	}
	// 完整路径始终精确。
	if proj.Package("app/models") == nil || proj.Package("thirdparty/models") == nil {
		t.Fatal("完整导入路径应能精确取到两个包")
	}
	if got, amb := proj.PackageByNameEx("absent"); got != nil || amb {
		t.Fatalf("未命中应 (nil,false), got %v %v", got, amb)
	}
}

// P0(评审第4轮)：AddPackage 显式 package 名覆盖源码推导名时，必须清除旧 byName 项。
func TestAddPackageClearsOldByName(t *testing.T) {
	proj := NewProject()
	// 源码包名为 srcname，显式指定 name=publicname。
	proj.AddPackage("app/p", "publicname", "package srcname\nfunc F() {}\n")
	proj.Link()
	if proj.PackageByName("srcname") != nil {
		t.Fatal("AddPackage 改名后不应残留旧包名 srcname")
	}
	if proj.PackageByName("publicname") == nil {
		t.Fatal("AddPackage 改名后应有新包名 publicname")
	}
}

// P0(评审第4轮)：未 import 的包名不能通过限定名解析类型；import alias（含默认别名）可。
func TestQualifiedNameRequiresImport(t *testing.T) {
	models := "package models\ntype User struct { Name string }\n"
	mainSrc := "package main\nimport m \"app/models\"\nfunc f() {}\n"
	proj := NewProject()
	proj.AddPackage("app/models", "models", models)
	proj.AddPackage("app/main", "main", mainSrc)
	proj.Link()

	// 显式别名 m 可用。
	if b := proj.ResolveField("app/main", "m.User", "Name"); b == nil {
		t.Fatal("import 别名 m 应解析 m.User.Name")
	}
	// 包名 models 未以该别名导入 → 不可用（旧实现会经 byName 兜底错误放行）。
	if b := proj.ResolveField("app/main", "models.User", "Name"); b != nil {
		t.Fatalf("未 import 的包名 models 不应解析, got %v", b)
	}
}

// P0(评审第4轮)：TypeKey 身份查询与源码级查询分离。
func TestTypeKeyIdentityAPI(t *testing.T) {
	proj := NewProject()
	proj.AddPackage("app/models", "models", "package models\ntype User struct { Name string }\nfunc (u User) Greet() {}\n")
	proj.AddPackage("app/main", "main", "package main\nimport m \"app/models\"\nfunc f() {}\n")
	proj.Link()

	// 源码级：TypeKeyOf 走 import alias。
	key, amb := proj.TypeKeyOf("app/main", "m.User")
	if amb || key != (TypeKey{Package: "app/models", Name: "User"}) {
		t.Fatalf("TypeKeyOf(m.User) = %+v amb=%v", key, amb)
	}
	// 裸名全局唯一命中（规则3）：语义上仍可解析到唯一 owner。
	if k, amb := proj.TypeKeyOf("app/main", "User"); amb || k != (TypeKey{Package: "app/models", Name: "User"}) {
		t.Fatalf("TypeKeyOf(裸名 User) = %+v amb=%v, want app/models.User", k, amb)
	}
	// 身份级：TypeKeyByPath 不受 import 约束。
	byPath, exists := proj.TypeKeyByPath("app/models", "User")
	if !exists || byPath != key {
		t.Fatalf("TypeKeyByPath = %+v exists=%v, want %+v", byPath, exists, key)
	}
	if b := proj.ResolveMethodByKey(byPath, "Greet"); b == nil || b.Kind != BFunc {
		t.Fatalf("ResolveMethodByKey(Greet) = %v", b)
	}
	if _, exists := proj.TypeKeyByPath("app/models", "Missing"); exists {
		t.Fatal("不存在的类型 exists 应为 false")
	}
}

// P0(评审第6轮)：import 是文件级作用域。同包两个文件用相同 alias m 指向不同
// 路径，必须各自隔离——不能因包级映射覆盖而让 a.gx/b.gx 都解析到同一包。
func TestImportAliasFileScope(t *testing.T) {
	proj := NewProject()
	// 两个被导入包都声明 User，但字段不同，便于判别解析到哪个。
	proj.AddPackage("app/models", "models", "package models\ntype User struct { FromModels string }\n")
	proj.AddPackage("thirdparty/models", "models", "package models\ntype User struct { FromThirdParty string }\n")
	// 同包 app 的两个文件，都用 alias m，但指向不同包。
	fa := proj.AddFile("app", "a.gx", "package app\nimport m \"app/models\"\nfunc a() { _ = m.User{} }\n")
	fb := proj.AddFile("app", "b.gx", "package app\nimport m \"thirdparty/models\"\nfunc b() { _ = m.User{} }\n")
	proj.Link()

	// 文件级 Imports 必须各自指向正确目标，互不覆盖。
	if got := fa.Imports["m"]; got == nil || got.Path != "app/models" {
		t.Fatalf("a.gx 的 m 应指向 app/models, got %v", got)
	}
	if got := fb.Imports["m"]; got == nil || got.Path != "thirdparty/models" {
		t.Fatalf("b.gx 的 m 应指向 thirdparty/models, got %v", got)
	}

	// resolver 里别名引用叶的绑定也应按文件隔离。
	checkAliasBind := func(fu *FileUnit, wantPath string) {
		t.Helper()
		found := false
		walk(fu.Root, func(n *Node) bool {
			if n.Kind == NIdent && n.Name == "m" && n.Bind != nil && n.Bind.Kind == BImport {
				if n.Bind.Pkg == nil || n.Bind.Pkg.Path != wantPath {
					t.Errorf("别名叶 m 应绑定 %s, got %v", wantPath, n.Bind.Pkg)
				}
				found = true
			}
			return true
		})
		if !found {
			t.Errorf("未找到别名 m 的 BImport 绑定 (%s)", wantPath)
		}
	}
	checkAliasBind(fa, "app/models")
	checkAliasBind(fb, "thirdparty/models")
}

// P0(评审第6轮)：带文件上下文的 API 按各自文件 import 作用域解析类型身份与字段。
func TestFileScopedResolutionAPI(t *testing.T) {
	proj := NewProject()
	proj.AddPackage("app/models", "models", "package models\ntype User struct { FromModels string }\n")
	proj.AddPackage("thirdparty/models", "models", "package models\ntype User struct { FromThirdParty string }\n")
	fa := proj.AddFile("app", "a.gx", "package app\nimport m \"app/models\"\nfunc a() {}\n")
	fb := proj.AddFile("app", "b.gx", "package app\nimport m \"thirdparty/models\"\nfunc b() {}\n")
	proj.Link()

	ka, amb := proj.TypeKeyOfFile(fa, "m.User")
	if amb || ka != (TypeKey{Package: "app/models", Name: "User"}) {
		t.Fatalf("a.gx m.User = %+v amb=%v, want app/models.User", ka, amb)
	}
	kb, amb := proj.TypeKeyOfFile(fb, "m.User")
	if amb || kb != (TypeKey{Package: "thirdparty/models", Name: "User"}) {
		t.Fatalf("b.gx m.User = %+v amb=%v, want thirdparty/models.User", kb, amb)
	}
	// ResolveTypeExpr 与 TypeKeyOfFile 同义。
	if ke, _ := proj.ResolveTypeExpr(fa, "m.User"); ke != ka {
		t.Fatalf("ResolveTypeExpr = %+v, want %+v", ke, ka)
	}
	// 字段解析按文件隔离：a 的 m.User.FromModels、b 的 m.User.FromThirdParty。
	if got := proj.ResolveFieldForFile(fa, "m.User", "FromModels"); got == nil {
		t.Fatal("a.gx 应解析 m.User.FromModels")
	}
	if got := proj.ResolveFieldForFile(fb, "m.User", "FromThirdParty"); got == nil {
		t.Fatal("b.gx 应解析 m.User.FromThirdParty")
	}
	// 交叉字段不应命中（证明没有串包）。
	if got := proj.ResolveFieldForFile(fa, "m.User", "FromThirdParty"); got != nil {
		t.Fatalf("a.gx 不应解析到 thirdparty 的字段, got %v", got)
	}
}

// 评审第 7 轮 P1-④：完整 ImportPath 永远最高优先级；路径末段兜底只按 package
// 声明名匹配，多候选歧义；绝不因「路径恰好等于末段」而静默覆盖真实 import 语义。
func TestImportPathFallbackTightened(t *testing.T) {
	// 场景 1：完整路径 app/models 与「路径恰为 models」的包同时存在，import
	// 写完整路径必须精确命中 app/models，不能被路径恰为 models 的包截胡。
	{
		p := NewProject()
		p.AddPackage("app/models", "models", "package models\ntype User struct { FromApp string }\n")
		// 路径恰好是 "models"，但 package 声明名也是 models —— 旧逻辑 p.packages["models"]
		// 会在完整路径不存在时命中它；完整路径存在时本就精确，这里验证精确优先。
		p.AddPackage("models", "models", "package models\ntype User struct { FromBare string }\n")
		fu := p.AddFile("app", "a.gx", "package app\nimport m \"app/models\"\nfunc a() { _ = m.User{} }\n")
		p.Link()
		if got := fu.Imports["m"]; got == nil || got.Path != "app/models" {
			t.Fatalf("完整路径应精确命中 app/models, got %v", got)
		}
	}

	// 场景 2：完整路径未登记，末段 "models" 命中【多个 package 声明名为 models 的
	// 包】→ 歧义，记录 ReportAmbiguousImport，不静默取第一个（fu.Imports 不命中）。
	{
		p := NewProject()
		p.AddPackage("app/models", "models", "package models\ntype User struct{}\n")
		p.AddPackage("thirdparty/models", "models", "package models\ntype User struct{}\n")
		fu := p.AddFile("app", "a.gx", "package app\nimport m \"unregistered/models\"\nfunc a() { _ = m.User{} }\n")
		p.Link()
		if got := fu.Imports["m"]; got != nil {
			t.Fatalf("末段多候选应判歧义、不静默选择, got %v", got)
		}
		found := false
		for _, r := range p.Reports() {
			if r.Kind == ReportAmbiguousImport && r.Name == "models" {
				found = true
			}
		}
		if !found {
			t.Fatalf("末段多候选应记录 ReportAmbiguousImport, reports=%v", p.Reports())
		}
	}

	// 场景 3：完整路径未登记，只存在路径恰为 "models" 但 package 声明名不同
	// （package x）的包 —— 末段按声明名匹配不应命中它，避免同名路径静默覆盖。
	{
		p := NewProject()
		p.AddPackage("models", "x", "package x\ntype User struct{}\n")
		fu := p.AddFile("app", "a.gx", "package app\nimport m \"other/models\"\nfunc a() { _ = m.User{} }\n")
		p.Link()
		if got := fu.Imports["m"]; got != nil {
			t.Fatalf("路径恰为末段但声明名不同的包不应被末段兜底命中, got %v", got)
		}
	}

	// 场景 4：合法兼容——完整路径未登记，唯一一个 package 声明名为 models 的包
	// 存在 → 末段兜底命中（保留旧调用兼容）。
	{
		p := NewProject()
		p.AddPackage("some/path", "models", "package models\ntype User struct{}\n")
		fu := p.AddFile("app", "a.gx", "package app\nimport m \"some/models\"\nfunc a() { _ = m.User{} }\n")
		p.Link()
		if got := fu.Imports["m"]; got == nil || got.Path != "some/path" {
			t.Fatalf("末段唯一命中应兼容解析到 some/path, got %v", got)
		}
	}
}

// 评审第 7 轮 P2：显式 import alias 是本地名字，不是目标包身份。完整路径与末段
// 兼容均未命中时，不得因「项目里恰有一个 package 名等于 alias」就误绑。
func TestImportAliasNotUsedAsTargetIdentity(t *testing.T) {
	p := NewProject()
	// 项目里有一个 package 名恰好叫 m 的包（路径 "some/unrelated"）。
	p.AddPackage("some/unrelated", "m", "package m\ntype User struct{}\n")
	// import m "unregistered/models"：完整路径未登记，末段 models 无 package 名
	// 命中，唯一剩下的旧兜底是 alias=m → package m —— 本轮已移除，应不绑定。
	fu := p.AddFile("app", "a.gx", "package app\nimport m \"unregistered/models\"\nfunc a() { _ = m.User{} }\n")
	p.Link()
	if got := fu.Imports["m"]; got != nil {
		t.Fatalf("显式 alias m 不应因同名 package 而误绑到目标包, got %v", got)
	}
	// 作为对照：完整路径命中仍然有效。
	fu2 := p.AddFile("app", "b.gx", "package app\nimport m \"some/unrelated\"\nfunc b() { _ = m.User{} }\n")
	p.Link()
	if got := fu2.Imports["m"]; got == nil || got.Path != "some/unrelated" {
		t.Fatalf("完整路径应精确命中, got %v", got)
	}
}
