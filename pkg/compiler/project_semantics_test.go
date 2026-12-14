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

// P1-1(评审第5轮)：TypeSemantics 缓存随增量修改失效并重建——改文件后旧投影不残留。
func TestTypeSemanticsCacheInvalidation(t *testing.T) {
	p := NewProject()
	p.AddPackage("app/p", "p", "package p\ntype T struct { A int }\n")
	// 第一次查询触发 Link 并建缓存。
	sem1 := p.TypeSemanticsOf(TypeKey{Package: "app/p", Name: "T"})
	if sem1 == nil || sem1.Fields["A"] != "int" {
		t.Fatalf("初始 T.A 应为 int, got %+v", sem1)
	}
	// 同一 key 重复查询内容一致；返回的是独立快照（深拷贝），互不共享 map。
	sem1b := p.TypeSemanticsOf(TypeKey{Package: "app/p", Name: "T"})
	if sem1b == sem1 || sem1b.Fields["A"] != "int" {
		t.Fatal("TypeSemanticsOf 应返回内容一致的独立快照（深拷贝）")
	}
	// 外部修改快照不得污染缓存。
	sem1.Fields["A"] = "POLLUTED"
	if got := p.FieldType(TypeKey{Package: "app/p", Name: "T"}, "A"); got != "int" {
		t.Fatalf("外部修改快照污染了 Project 缓存: FieldType=%q", got)
	}

	// 更新文件：字段类型 int -> string。UpdateFile 置 linked=false，
	// 下一次查询经 ensureLinked 重链并重建缓存。
	p.UpdateFile("app/p", "app/p#0", "package p\ntype T struct { A string }\n")
	sem2 := p.TypeSemanticsOf(TypeKey{Package: "app/p", Name: "T"})
	if sem2 == nil || sem2.Fields["A"] != "string" {
		t.Fatalf("更新后 T.A 应为 string, got %+v", sem2)
	}
	if sem2 == sem1 {
		t.Fatal("增量更新后 TypeSemanticsOf 不应返回旧投影对象（缓存未失效）")
	}

	// 删除类型后查询返回 nil，旧投影不再残留。
	p.UpdateFile("app/p", "app/p#0", "package p\ntype Other struct{}\n")
	if sem := p.TypeSemanticsOf(TypeKey{Package: "app/p", Name: "T"}); sem != nil {
		t.Fatalf("删除类型后 T 投影应消失, got %+v", sem)
	}
}

// P1-1：缓存对同一类型名的多包身份分别建键，互不串味。
func TestTypeSemanticsCachePerPackageKey(t *testing.T) {
	p := NewProject()
	p.AddPackage("app/a", "a", "package a\ntype T struct { X int }\n")
	p.AddPackage("app/b", "b", "package b\ntype T struct { Y string }\n")
	p.Link()
	sa := p.TypeSemanticsOf(TypeKey{Package: "app/a", Name: "T"})
	sb := p.TypeSemanticsOf(TypeKey{Package: "app/b", Name: "T"})
	if sa == nil || sb == nil || sa == sb {
		t.Fatalf("两个包的同名类型应有各自独立投影, sa=%+v sb=%+v", sa, sb)
	}
	if sa.Fields["X"] != "int" || sb.Fields["Y"] != "string" {
		t.Fatalf("按包隔离失败: a=%+v b=%+v", sa.Fields, sb.Fields)
	}
}

// P1-2(评审第5轮)：Kind 由 Parser 按语法结构判定，类型名含 struct/interface
// 子串不再误判。手工构造的 NType（无 TypeKind 标记）仍回退旧启发式。
func TestTypeKindStructuredNotSubstring(t *testing.T) {
	cases := []struct {
		name  string
		src   string
		wantK string
	}{
		{"interface 名含 struct", "type interfaceConfig int", "other"},
		{"struct 名含 interface", "type structuralData int", "other"},
		{"真 struct", "type User struct { Name string }", "struct"},
		{"真 interface", "type Runner interface { Run() }", "interface"},
		{"纯别名", "type ID = int", "alias"},
		{"底层类型定义", "type MyInt int", "other"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := Parse(c.src)
			var got *TypeView
			frontWalk(root, func(n *Node) bool {
				if n.Kind == NType {
					if tv, ok := n.View.(*TypeView); ok {
						got = tv
					}
				}
				return true
			})
			if got == nil {
				t.Fatalf("未找到 TypeView: %s", c.src)
			}
			if got.Kind != c.wantK {
				t.Fatalf("%q => Kind=%q, want %q", c.src, got.Kind, c.wantK)
			}
		})
	}
}

// P1-3(评审第5轮)：多名字字段 A, B int 应把每个名字映射到同一类型。
func TestMultiNameFieldProjection(t *testing.T) {
	p := NewProject()
	p.AddPackage("app/m", "m", "package m\ntype User struct {\n  Name, Nickname string\n  Age, Score int\n}\nfunc (u User) Get() string { return u.Name }\n")
	p.Link()
	sem := p.TypeSemanticsOf(TypeKey{Package: "app/m", Name: "User"})
	if sem == nil {
		t.Fatal("User 语义不应为 nil")
	}
	for field, want := range map[string]string{
		"Name": "string", "Nickname": "string", "Age": "int", "Score": "int",
	} {
		if got := sem.Fields[field]; got != want {
			t.Errorf("User.%s = %q, want %q (全部字段: %+v)", field, got, want, sem.Fields)
		}
	}
	if len(sem.Fields) != 4 {
		t.Fatalf("应有 4 个字段, got %d: %+v", len(sem.Fields), sem.Fields)
	}
}

// P1-4(评审第5轮)：重复方法声明 kept-first——语义投影保留首个，不被后到的
// 非空签名覆盖；与 Link 成员表"kept first"一致。
func TestDuplicateMethodKeptFirst(t *testing.T) {
	p := NewProject()
	// 同一包两个文件，各声明一次 User.Get，签名不同（string vs int）。
	p.AddFile("app/p", "app/p#0", "package p\ntype User struct{}\nfunc (u User) Get() string { return \"\" }\n")
	p.AddFile("app/p", "app/p#1", "package p\nfunc (u User) Get(x int) int { return x }\n")
	p.Link()
	sem := p.TypeSemanticsOf(TypeKey{Package: "app/p", Name: "User"})
	if sem == nil {
		t.Fatal("User 语义不应为 nil")
	}
	get := sem.Methods["Get"]
	if get == nil {
		t.Fatal("Get 方法应存在")
	}
	// 首个声明是无参 string 返回；kept-first 下签名应保持 "()->string"，
	// 而非被第二个 "(int)->int" 覆盖。
	if get.Sig != "()->string" {
		t.Fatalf("Get 应保留首个声明签名 ()->string, got %q", get.Sig)
	}
	// 方法语义的 Recv 身份应与类型一致。
	if get.Recv != (TypeKey{Package: "app/p", Name: "User"}) {
		t.Fatalf("Get.Recv = %+v", get.Recv)
	}
}

// P1(评审第6轮)：只读 query API 返回标量/值拷贝，不暴露内部 map。
func TestReadOnlySemanticQueries(t *testing.T) {
	p := NewProject()
	p.AddPackage("app/p", "p", "package p\ntype T struct { A string }\npub func (t T) Get() string { return t.A }\ntype Alias = int\n")
	p.Link()
	key := TypeKey{Package: "app/p", Name: "T"}
	if got := p.KindOf(key); got != "struct" {
		t.Errorf("KindOf = %q", got)
	}
	if got := p.FieldType(key, "A"); got != "string" {
		t.Errorf("FieldType = %q", got)
	}
	if m, ok := p.MethodOf(key, "Get"); !ok || m.Sig != "()->string" || !m.Pub {
		t.Errorf("MethodOf = %+v ok=%v", m, ok)
	}
	if _, ok := p.MethodOf(key, "Missing"); ok {
		t.Error("Missing 方法不应存在")
	}
	aliasKey := TypeKey{Package: "app/p", Name: "Alias"}
	if got := p.AliasTargetOf(aliasKey); got != "int" {
		t.Errorf("AliasTargetOf = %q", got)
	}
	if got := p.FieldType(TypeKey{Package: "app/p", Name: "Missing"}, "A"); got != "" {
		t.Errorf("不存在类型的字段应为空, got %q", got)
	}
}

// P1(评审第6轮)：ResolveAliasFinal 沿别名链展开，目标在声明文件的 import 上下文解析。
func TestResolveAliasFinal(t *testing.T) {
	p := NewProject()
	p.AddPackage("app/models", "models", "package models\ntype User struct { Name string }\n")
	// A 在 a.gx 声明，用 f 别名导入 app/models；B = A；C = f.User。
	p.AddFile("app/alias", "a.gx", "package alias\nimport f \"app/models\"\ntype A = f.User\ntype B = A\n")
	p.Link()

	if got := p.ResolveAliasFinal(TypeKey{Package: "app/alias", Name: "A"}); got != (TypeKey{Package: "app/models", Name: "User"}) {
		t.Errorf("展开 A = %+v, want app/models.User", got)
	}
	if got := p.ResolveAliasFinal(TypeKey{Package: "app/alias", Name: "B"}); got != (TypeKey{Package: "app/models", Name: "User"}) {
		t.Errorf("展开 B = %+v, want app/models.User", got)
	}
	// 非别名返回自身。
	nonAlias := TypeKey{Package: "app/models", Name: "User"}
	if got := p.ResolveAliasFinal(nonAlias); got != nonAlias {
		t.Errorf("非别名应返回自身, got %+v", got)
	}

	// 循环别名：不死循环，停在已访问节点。
	p2 := NewProject()
	p2.AddPackage("app/cyc", "cyc", "package cyc\ntype X = Y\ntype Y = X\n")
	p2.Link()
	got := p2.ResolveAliasFinal(TypeKey{Package: "app/cyc", Name: "X"})
	if got.Name != "X" && got.Name != "Y" {
		t.Errorf("循环别名应停在 X 或 Y, got %+v", got)
	}
}

// 评审第 7 轮 P1-①：别名目标的裸名不得走全局唯一类型索引兜底。
// app 包写 `type A = User`，但 app 既未声明也未导入 User，全项目只有
// other/models.User —— A 不应自动指向它。
func TestResolveAliasTargetNoGlobalFallback(t *testing.T) {
	p := NewProject()
	// 全项目唯一一个 User 声明在 other/models。
	p.AddPackage("other/models", "models", "package models\ntype User struct { Name string }\n")
	// app 声明裸名别名 A = User，未声明/导入 User。
	p.AddPackage("app", "app", "package app\ntype A = User\n")
	p.Link()

	// 直接调用严格 API：裸名 User 在 app 作用域不可见 → 解析失败。
	fu := p.FileUnit("app", "app#0")
	if fu == nil {
		t.Fatal("应能取到 app 声明文件")
	}
	if key, amb := p.ResolveAliasTarget(fu, "User"); amb || key != (TypeKey{}) {
		t.Fatalf("别名目标裸名 User 不应靠全局索引解析, got key=%+v amb=%v", key, amb)
	}
	// 别名链停在 A 自身，不跳到 other/models.User。
	aKey := TypeKey{Package: "app", Name: "A"}
	if got := p.ResolveAliasFinal(aKey); got != aKey {
		t.Fatalf("全局兜底别名应停在 A 自身, got %+v", got)
	}

	// 对比：普通源码表达式入口 TypeKeyOfFile 仍保留全局兜底（不受本次整改影响）。
	if key, amb := p.TypeKeyOfFile(fu, "User"); amb || key != (TypeKey{Package: "other/models", Name: "User"}) {
		t.Fatalf("普通表达式应仍可全局兜底到 other/models.User, got %+v amb=%v", key, amb)
	}
}

// 评审第 7 轮 P1-①：别名目标的限定名严格按声明文件 import alias 解析；
// 未导入的 alias 不得用包名/全局索引猜测。
func TestResolveAliasTargetQualifiedStrict(t *testing.T) {
	p := NewProject()
	p.AddPackage("app/models", "models", "package models\ntype User struct{}\n")
	p.AddPackage("thirdparty/models", "models", "package models\ntype User struct{}\n")
	// a.gx 只导入 app/models，别名 A = m.User 必须落到 app/models。
	p.AddFile("app", "a.gx", "package app\nimport m \"app/models\"\ntype A = m.User\n")
	// c.gx 未导入 m，别名 C = m.User 不应解析（即使项目里有多个 models 包）。
	p.AddFile("app", "c.gx", "package app\ntype C = m.User\n")
	p.Link()

	fc := p.FileUnit("app", "c.gx")
	if got := p.ResolveAliasFinal(TypeKey{Package: "app", Name: "A"}); got != (TypeKey{Package: "app/models", Name: "User"}) {
		t.Fatalf("A = m.User 应落到 app/models.User, got %+v", got)
	}
	if key, amb := p.ResolveAliasTarget(fc, "m.User"); amb || key != (TypeKey{}) {
		t.Fatalf("未导入 m 的别名目标不应解析, got %+v amb=%v", key, amb)
	}
	if got := p.ResolveAliasFinal(TypeKey{Package: "app", Name: "C"}); got != (TypeKey{Package: "app", Name: "C"}) {
		t.Fatalf("未导入 alias 的别名应停在自身, got %+v", got)
	}
}

// 评审第 7 轮 P1-②：同包两个文件用【相同 import alias】m 指向不同包，各自声明
// 别名类型 A、B。typeDeclFile 必须让 A/B 用【各自声明文件】的 import 上下文展开，
// 验证 ResolveAliasFinal(app.A)=app/models.User、ResolveAliasFinal(app.B)=
// thirdparty/models.User。这是 typeDeclFile 设计的核心用途，比普通 m.User 表达式
// 更能暴露「按包合并 import 视图」的错误。
func TestResolveAliasFinalCrossFileImportContext(t *testing.T) {
	p := NewProject()
	p.AddPackage("app/models", "models", "package models\ntype User struct { Src string }\n")
	p.AddPackage("thirdparty/models", "models", "package models\ntype User struct { Src string }\n")
	p.AddFile("app", "a.gx", "package app\nimport m \"app/models\"\ntype A = m.User\n")
	p.AddFile("app", "b.gx", "package app\nimport m \"thirdparty/models\"\ntype B = m.User\n")
	p.Link()

	// typeDeclFile 应把 A/B 分别定位到各自声明文件。
	fa := p.FileUnit("app", "a.gx")
	fb := p.FileUnit("app", "b.gx")
	if got := p.typeDeclFile[TypeKey{Package: "app", Name: "A"}]; got != fa {
		t.Fatalf("A 的声明文件应为 a.gx, got %v", got != nil)
	}
	if got := p.typeDeclFile[TypeKey{Package: "app", Name: "B"}]; got != fb {
		t.Fatalf("B 的声明文件应为 b.gx, got %v", got != nil)
	}

	aKey := TypeKey{Package: "app", Name: "A"}
	bKey := TypeKey{Package: "app", Name: "B"}
	if got := p.ResolveAliasFinal(aKey); got != (TypeKey{Package: "app/models", Name: "User"}) {
		t.Fatalf("A 应展开到 app/models.User, got %+v", got)
	}
	if got := p.ResolveAliasFinal(bKey); got != (TypeKey{Package: "thirdparty/models", Name: "User"}) {
		t.Fatalf("B 应展开到 thirdparty/models.User, got %+v", got)
	}

	// 别名链保持隔离：A、B 的 AliasTo 文本相同（m.User），但最终身份不同。
	if p.AliasTargetOf(aKey) != "m.User" || p.AliasTargetOf(bKey) != "m.User" {
		t.Fatalf("A/B 别名目标文本都应为 m.User")
	}
}

// 评审第 7 轮 P1：点导入 `import . "path"` 的裸名参与别名目标严格解析。
// `type A = User` 中 User 来自点导入的 app/models，必须解析到 app/models.User。
func TestResolveAliasTargetDotImport(t *testing.T) {
	p := NewProject()
	p.AddPackage("app/models", "models", "package models\ntype User struct { Src string }\n")
	// a.gx 点导入 app/models，别名 A 的裸名 User 应来自它。
	p.AddFile("app", "a.gx", "package app\nimport . \"app/models\"\ntype A = User\n")
	p.Link()

	fu := p.FileUnit("app", "a.gx")
	if fu == nil || len(fu.DotImports) != 1 || fu.DotImports[0].Path != "app/models" {
		t.Fatalf("a.gx 应记录 1 个点导入 app/models, got %+v", fu)
	}
	if got, amb := p.ResolveAliasTarget(fu, "User"); amb || got != (TypeKey{Package: "app/models", Name: "User"}) {
		t.Fatalf("点导入裸名 User 应解析到 app/models.User, got %+v amb=%v", got, amb)
	}
	if got := p.ResolveAliasFinal(TypeKey{Package: "app", Name: "A"}); got != (TypeKey{Package: "app/models", Name: "User"}) {
		t.Fatalf("别名 A 应展开到 app/models.User, got %+v", got)
	}
	// 普通表达式严格入口同样覆盖点导入裸名。
	if got, ok := p.ResolveTypeExprStrict(fu, "User"); !ok || got != (TypeKey{Package: "app/models", Name: "User"}) {
		t.Fatalf("ResolveTypeExprStrict 点导入裸名 = %+v ok=%v", got, ok)
	}
}

// 评审第 7 轮 P1：两个点导入包都导出同名类型时，裸名别名目标必须判歧义，
// 不静默取第一个。
func TestResolveAliasTargetDotImportAmbiguous(t *testing.T) {
	p := NewProject()
	p.AddPackage("app/models", "models", "package models\ntype User struct { Src string }\n")
	p.AddPackage("thirdparty/models", "models2", "package models2\ntype User struct { Src string }\n")
	// b.gx 点导入两个都导出 User 的包，别名 B = User 应判歧义、停在 B 自身。
	p.AddFile("app", "b.gx", "package app\nimport . \"app/models\"\nimport . \"thirdparty/models\"\ntype B = User\n")
	p.Link()

	fu := p.FileUnit("app", "b.gx")
	if fu == nil || len(fu.DotImports) != 2 {
		t.Fatalf("b.gx 应记录 2 个点导入, got %+v", fu)
	}
	if got, amb := p.ResolveAliasTarget(fu, "User"); !amb || got != (TypeKey{}) {
		t.Fatalf("两个点导入同名类型应判歧义, got %+v amb=%v", got, amb)
	}
	if got := p.ResolveAliasFinal(TypeKey{Package: "app", Name: "B"}); got != (TypeKey{Package: "app", Name: "B"}) {
		t.Fatalf("歧义别名应停在自身, got %+v", got)
	}
}

// 评审第 8 轮 P1-①：点导入跨包访问必须遵守 pub 可见性。小写非 pub 类型不可
// 借点导入进入别名目标；pub / 首字母大写类型可以（GX 可见性 = 大写 或 pub）。
func TestDotImportRespectsPubVisibility(t *testing.T) {
	p := NewProject()
	// internal 小写非 pub → 私有；userLower pub → 导出；Capital 大写 → 导出。
	p.AddPackage("app/models", "models",
		"package models\ntype internal struct{}\npub type userLower struct{}\ntype Capital struct{}\n")
	p.AddFile("app", "a.gx",
		"package app\nimport . \"app/models\"\n"+
			"type A = internal\ntype B = userLower\ntype C = Capital\n")
	p.Link()
	fu := p.FileUnit("app", "a.gx")

	// 私有类型 internal 不得解析——别名 A 停在自身。
	if k, amb := p.ResolveAliasTarget(fu, "internal"); amb || k != (TypeKey{}) {
		t.Fatalf("点导入私有类型 internal 不应解析, got %+v amb=%v", k, amb)
	}
	if got := p.ResolveAliasFinal(TypeKey{Package: "app", Name: "A"}); got != (TypeKey{Package: "app", Name: "A"}) {
		t.Fatalf("私有类型别名 A 应停在自身, got %+v", got)
	}
	// pub 小写类型 userLower 以源码名进入导出表（大写化仅用于 emit），点导入裸名可用。
	if got := p.ResolveAliasFinal(TypeKey{Package: "app", Name: "B"}); got != (TypeKey{Package: "app/models", Name: "userLower"}) {
		t.Fatalf("pub 小写类型 userLower 应可点导入, got %+v", got)
	}
	// 首字母大写类型 Capital 同样可点导入。
	if got := p.ResolveAliasFinal(TypeKey{Package: "app", Name: "C"}); got != (TypeKey{Package: "app/models", Name: "Capital"}) {
		t.Fatalf("大写类型 Capital 应可点导入, got %+v", got)
	}
}

// 评审第 8 轮 P1-②：点导入不得写入 fu.Imports / pkg.imports / bindImportAlias，
// 避免把 import . "app/models" 变成虚假的 models.User 限定名别名。
func TestDotImportDoesNotPolluteImports(t *testing.T) {
	p := NewProject()
	p.AddPackage("app/models", "models", "package models\npub type User struct{}\n")
	fu := p.AddFile("app", "a.gx",
		"package app\nimport . \"app/models\"\nfunc f() { _ = User{}; _ = models.User{} }\n")
	p.Link()

	// 点导入目标在 DotImports，不在 Imports（alias=末段 models 不应出现）。
	if len(fu.DotImports) != 1 || fu.DotImports[0].Path != "app/models" {
		t.Fatalf("应在 DotImports 记录点导入, got %+v", fu.DotImports)
	}
	if got := fu.Imports["models"]; got != nil {
		t.Fatalf("点导入不应产生普通 alias models → 包映射, got %v", got.Path)
	}
	// 点导入裸名本身可用（裸名 User 走 DotImports）。
	if k, amb := p.ResolveTypeExprStrictEx(fu, "User"); amb || k != (TypeKey{Package: "app/models", Name: "User"}) {
		t.Fatalf("点导入裸名 User 应解析, got %+v amb=%v", k, amb)
	}
	// 虚假的限定名 models.User 不应解析（没有 import models）。
	if _, ok := p.ResolveTypeExprStrict(fu, "models.User"); ok {
		t.Fatal("未 import models 时 models.User 不应解析成功（点导入污染）")
	}
}

// 评审第 8 轮 P1-②/④：点导入与普通 alias 同名——同一文件同时
// import . "app/models" 和 import models "other/pkg"，点导入不覆盖普通 alias。
func TestDotImportCoexistsWithSameNamedAlias(t *testing.T) {
	p := NewProject()
	p.AddPackage("app/models", "models", "package models\npub type User struct{}\n")
	p.AddPackage("other/pkg", "models", "package models\npub type User struct{}\n")
	fu := p.AddFile("app", "a.gx",
		"package app\nimport . \"app/models\"\nimport models \"other/pkg\"\n"+
			"func f() { _ = User{}; _ = models.User{} }\n")
	p.Link()

	if len(fu.DotImports) != 1 || fu.DotImports[0].Path != "app/models" {
		t.Fatalf("点导入应仅含 app/models, got %+v", fu.DotImports)
	}
	if got := fu.Imports["models"]; got == nil || got.Path != "other/pkg" {
		t.Fatalf("普通 alias models 应指向 other/pkg, got %v", got)
	}
	// 裸名 User → 点导入 app/models；限定名 models.User → other/pkg，两者不串。
	if k, _ := p.ResolveTypeExprStrictEx(fu, "User"); k != (TypeKey{Package: "app/models", Name: "User"}) {
		t.Fatalf("裸名 User 应走点导入 app/models, got %+v", k)
	}
	if k, _ := p.ResolveTypeExprStrictEx(fu, "models.User"); k != (TypeKey{Package: "other/pkg", Name: "User"}) {
		t.Fatalf("models.User 应走普通 alias other/pkg, got %+v", k)
	}
}

// 评审第 8 轮 P1-④：增量删除点导入后，DotImports 重建不残留。
func TestDotImportIncrementalRemoval(t *testing.T) {
	p := NewProject()
	p.AddPackage("app/models", "models", "package models\npub type User struct{}\n")
	p.AddFile("app", "a.gx", "package app\nimport . \"app/models\"\ntype A = User\n")
	p.Link()
	fu := p.FileUnit("app", "a.gx")
	if len(fu.DotImports) != 1 {
		t.Fatalf("Link 后应有 1 个点导入, got %d", len(fu.DotImports))
	}
	// UpdateFile 删除点导入后重新 Link。
	p.UpdateFile("app", "a.gx", "package app\ntype A = User\n")
	p.Link()
	fu = p.FileUnit("app", "a.gx")
	if len(fu.DotImports) != 0 {
		t.Fatalf("删除点导入后不应残留, got %+v", fu.DotImports)
	}
	if k, _ := p.ResolveAliasTarget(fu, "User"); k != (TypeKey{}) {
		t.Fatalf("无点导入时裸名 User 不应解析, got %+v", k)
	}
}

// 评审第 9 轮 P1：点导入的 Export 判断不校验符号种类——公开函数/变量不得被
// 误当成类型。以下三组覆盖：仅函数、仅变量、公开类型与同名非类型符号共存。
func TestTypeResolutionRejectsNonTypeSymbols(t *testing.T) {
	// A：只有公开函数 User，没有同名类型。
	t.Run("func only", func(t *testing.T) {
		p := NewProject()
		p.AddPackage("models", "models", "package models\npub func User() {}\n")
		p.AddFile("app", "a.gx", "package app\nimport . \"models\"\ntype A = User\n")
		p.Link()
		fu := p.FileUnit("app", "a.gx")
		if p.ExportedType(p.packages["models"], "User") {
			t.Fatal("公开函数 User 不是类型，ExportedType 应为 false")
		}
		if k, amb := p.ResolveAliasTarget(fu, "User"); amb || k != (TypeKey{}) {
			t.Fatalf("仅公开函数 User 不应解析为类型, got %+v amb=%v", k, amb)
		}
	})

	// B：只有公开变量 User，没有同名类型。
	t.Run("var only", func(t *testing.T) {
		p := NewProject()
		p.AddPackage("models", "models", "package models\npub var User int\n")
		p.AddFile("app", "a.gx", "package app\nimport . \"models\"\ntype A = User\n")
		p.Link()
		fu := p.FileUnit("app", "a.gx")
		if p.ExportedType(p.packages["models"], "User") {
			t.Fatal("公开变量 User 不是类型，ExportedType 应为 false")
		}
		if k, amb := p.ResolveAliasTarget(fu, "User"); amb || k != (TypeKey{}) {
			t.Fatalf("仅公开变量 User 不应解析为类型, got %+v amb=%v", k, amb)
		}
	})

	// C：公开类型 User 与同名公开函数共存。GX 允许不同种类顶层符号同名（顶层
	// 符号表先声明者胜，函数在前会遮蔽类型的 Export Binding）；类型解析必须
	// 基于 typeOwners + 类型声明节点可见性，不受遮蔽影响，仍解析为类型。
	t.Run("type with same-name func", func(t *testing.T) {
		p := NewProject()
		p.AddPackage("models", "models", "package models\npub func User() {}\npub type User struct{}\n")
		p.AddFile("app", "a.gx", "package app\nimport . \"models\"\ntype A = User\n")
		p.Link()
		fu := p.FileUnit("app", "a.gx")
		if exp := p.Export("models", "User"); exp == nil || exp.Kind != BFunc {
			t.Fatalf("前置条件：同名函数应遮蔽 Export, got kind=%v", exp)
		}
		if !p.ExportedType(p.packages["models"], "User") {
			t.Fatal("typeOwners 中确有 User 类型，ExportedType 应为 true（不被同名函数遮蔽）")
		}
		if k, amb := p.ResolveAliasTarget(fu, "User"); amb || k != (TypeKey{Package: "models", Name: "User"}) {
			t.Fatalf("同名函数共存时 User 仍应解析为类型, got %+v amb=%v", k, amb)
		}
	})
}

// 评审第 9 轮 P1：普通 import 限定名（m.X）与点导入可见性必须一致——私有小写
// 类型不可跨包访问；同名公开函数/变量不得被当作类型。
func TestQualifiedImportVisibilityConsistency(t *testing.T) {
	p := NewProject()
	p.AddPackage("models", "models",
		"package models\ntype internal struct{}\npub type User struct{}\npub func Helper() {}\n")
	p.AddFile("app", "a.gx",
		"package app\nimport m \"models\"\ntype A = m.internal\ntype B = m.User\ntype C = m.Helper\n")
	p.Link()
	fu := p.FileUnit("app", "a.gx")

	// 私有小写类型 m.internal 不可跨包访问——别名 A 停在自身。
	if k, amb := p.ResolveAliasTarget(fu, "m.internal"); amb || k != (TypeKey{}) {
		t.Fatalf("普通 import 私有类型 m.internal 不应解析, got %+v amb=%v", k, amb)
	}
	if got := p.ResolveAliasFinal(TypeKey{Package: "app", Name: "A"}); got != (TypeKey{Package: "app", Name: "A"}) {
		t.Fatalf("私有类型别名 A 应停在自身, got %+v", got)
	}
	// 公开函数 m.Helper 不得被当作类型。
	if k, amb := p.ResolveAliasTarget(fu, "m.Helper"); amb || k != (TypeKey{}) {
		t.Fatalf("公开函数 m.Helper 不应解析为类型, got %+v amb=%v", k, amb)
	}
	// 公开类型 m.User 正常解析。
	if k, amb := p.ResolveAliasTarget(fu, "m.User"); amb || k != (TypeKey{Package: "models", Name: "User"}) {
		t.Fatalf("公开类型 m.User 应正常解析, got %+v amb=%v", k, amb)
	}
}

// 评审第 10 轮：小写 pub type 是 GX 的合法导出形式（首字母大写或 pub 均可导出）。
// pub type internal 必须能通过点导入解析成功，防止索引重构时退化。
func TestLowercasePubTypeIsExported(t *testing.T) {
	p := NewProject()
	p.AddPackage("models", "models", "package models\npub type internal struct{}\n")
	p.AddFile("app", "a.gx", "package app\nimport . \"models\"\ntype A = internal\n")
	p.Link()
	fu := p.FileUnit("app", "a.gx")

	if !p.ExportedType(p.packages["models"], "internal") {
		t.Fatal("pub 小写类型 internal 应对外可见")
	}
	if k, amb := p.ResolveAliasTarget(fu, "internal"); amb || k != (TypeKey{Package: "models", Name: "internal"}) {
		t.Fatalf("小写 pub type 应能点导入解析, got %+v amb=%v", k, amb)
	}
	if got := p.ResolveAliasFinal(TypeKey{Package: "app", Name: "A"}); got != (TypeKey{Package: "models", Name: "internal"}) {
		t.Fatalf("别名 A 应展开到 models.internal, got %+v", got)
	}
}

// 评审第 10 轮 P2 API 一致性：ExportedType 是公开 API，未显式 Link 时也应
// 通过 ensureLinked() 读到正确可见性（与 TypeKeyOf 等公开 API 一致）。
func TestExportedTypeEnsuresLinked(t *testing.T) {
	p := NewProject()
	p.AddPackage("models", "models", "package models\npub type internal struct{}\ntype User struct{}\n")
	// 不调用 Link——ExportedType 应自行 ensureLinked。
	if !p.ExportedType(p.packages["models"], "internal") {
		t.Fatal("未 Link 时 ExportedType 应 ensureLinked 并返回 pub 小写类型可见")
	}
	if !p.ExportedType(p.packages["models"], "User") {
		t.Fatal("未 Link 时 ExportedType 应 ensureLinked 并返回大写类型可见")
	}
	if p.ExportedType(p.packages["models"], "NonExist") {
		t.Fatal("不存在的类型应返回 false")
	}
}

// 评审第 10 轮：增量修改 pub 后可见性随 Link 重建——去掉 pub 后小写类型不再可见。
func TestExportedTypeIncrementalPubChange(t *testing.T) {
	p := NewProject()
	p.AddPackage("models", "models", "package models\npub type internal struct{}\n")
	p.Link()
	if !p.ExportedType(p.packages["models"], "internal") {
		t.Fatal("初始 pub 小写类型应可见")
	}
	// 去掉 pub 后重新 Link：小写类型不再对外可见。
	p.UpdateFile("models", "models#0", "package models\ntype internal struct{}\n")
	p.Link()
	if p.ExportedType(p.packages["models"], "internal") {
		t.Fatal("去掉 pub 后小写类型应不可见（索引应随增量重建）")
	}
}

// 评审第 11 轮 P2：删除 ExportedType 中冗余 pkgDeclares 后，索引须仍是
// 「类型存在性 + 可见性」的唯一权威。同名类型跨文件 OR 合并：只要任一文件
// 用 pub/大写声明即对外可见；删除该 pub 文件后重新 Link 应即时降级为不可见。
func TestExportedTypeIndexEncodesExistenceAndVisibility(t *testing.T) {
	p := NewProject()
	// f0 私有小写、f1 pub 小写同名 item：OR 合并后应可见。
	p.AddFile("models", "models#0", "package models\ntype item int\n")
	p.AddFile("models", "models#1", "package models\npub type item int\n")
	p.Link()
	if !p.ExportedType(p.packages["models"], "item") {
		t.Fatal("同名多文件任一 pub 即应可见（OR 合并）")
	}
	// 删除 pub 所在文件，只剩私有小写：索引重建后应不可见。
	p.UpdateFile("models", "models#1", "package models\nvar item = 1\n")
	p.Link()
	if p.ExportedType(p.packages["models"], "item") {
		t.Fatal("pub 类型声明删除后索引应降级为不可见")
	}
	// 仅有公开函数、没有类型声明时不得误报为类型。
	p.UpdateFile("models", "models#0", "package models\npub func item() {}\n")
	p.Link()
	if p.ExportedType(p.packages["models"], "item") {
		t.Fatal("仅公开函数不应被索引当成可见类型")
	}
}

// 评审第 12 轮 P1：ExportedType 归属校验。pkg.exportedTypes 是 Package 自身字段，
// 删掉 pkgDeclares 后若不校验归属，跨 Project / 已移除旧指针 / 同路径不同实例
// 都可能误读到他人的可见性索引。三个场景逐一锁定。
func TestExportedTypeRejectsForeignPackageOwnership(t *testing.T) {
	const src = "package models\npub type User struct{}\n"

	// 场景一：其他 Project 的 Package（同路径同名）传入本 Project。
	pa := NewProject()
	pa.AddPackage("models", "models", src)
	pa.Link()
	pb := NewProject() // 空 Project，没有 models
	pb.Link()
	pkgA := pa.Package("models")
	if pkgA == nil || !pa.ExportedType(pkgA, "User") {
		t.Fatal("前置：pa.models.User 应可见")
	}
	if pb.ExportedType(pkgA, "User") {
		t.Fatal("跨 Project 传入 pa 的 Package，pb.ExportedType 应返回 false")
	}

	// 场景二：已从 Project 移除的旧 Package 指针（dropEmptyPackage 后映射不再指向它）。
	pc := NewProject()
	pc.AddPackage("models", "models", src)
	pc.Link()
	stale := pc.Package("models")
	if stale == nil || !pc.ExportedType(stale, "User") {
		t.Fatal("前置：移除前 stale.User 应可见")
	}
	pc.dropEmptyPackage(stale) // packages[Path] 不再指向 stale
	if pc.ExportedType(stale, "User") {
		t.Fatal("已从 Project 移除的旧 Package 指针不应读到可见性")
	}

	// 场景三：同路径但不同 Package 实例（未登记进本 Project）。
	pd := NewProject()
	pd.AddPackage("models", "models", src)
	pd.Link()
	rogue := &Package{Path: "models", Name: "models", project: pd,
		exportedTypes: map[string]bool{"User": true}}
	if pd.ExportedType(rogue, "User") {
		t.Fatal("同路径但未登记进 packages 的 Package 实例应返回 false")
	}
}

// 评审第 13 轮 P1-①：IsExportedName 是导出语义唯一权威（大写 OR pub），
// 且方法跨包可见性（MethodSemantics.Pub）必须与它同口径——大写方法即便没有
// pub 也应跨包可见，否则 Workspace 四查无法导航到大写方法。
func TestIsExportedNameAuthorityAndMethodPub(t *testing.T) {
	// 纯规则：大写 OR pub，空名 false。
	cases := []struct {
		name  string
		isPub bool
		want  bool
	}{
		{"User", false, true},  // 大写即导出
		{"Ping", false, true},  // 大写方法即导出
		{"user", false, false}, // 小写无 pub：私有
		{"user", true, true},   // 小写 pub：导出
		{"", true, false},      // 空名：不导出
	}
	for _, c := range cases {
		if got := IsExportedName(c.name, c.isPub); got != c.want {
			t.Errorf("IsExportedName(%q,%v)=%v, want %v", c.name, c.isPub, got, c.want)
		}
	}

	// 方法语义：大写方法（无 pub）Pub 必须为 true，与 IsExportedName 同口径。
	p := NewProject()
	p.AddPackage("models", "models", "package models\n\ntype User struct{}\n\nfunc (u User) Ping() {}\nfunc (u User) hidden() {}\n")
	p.Link()
	sem := p.TypeSemanticsOf(TypeKey{Package: "models", Name: "User"})
	if sem == nil {
		t.Fatal("models.User 语义投影应存在")
	}
	if m := sem.Methods["Ping"]; m == nil || !m.Pub {
		t.Fatalf("大写方法 Ping.Pub 应为 true（与 IsExportedName 同口径）, got %+v", m)
	}
	if m := sem.Methods["hidden"]; m == nil || m.Pub {
		t.Fatalf("小写私有方法 hidden.Pub 应为 false, got %+v", m)
	}
}

// 评审第 14 轮 P2：ResolveImportTarget 生命周期——增量更新后必须读新索引，
// 不残留旧 Package；Link 内部调用它时也不得重入（linking 保护）。
func TestResolveImportTargetIncrementalNoStale(t *testing.T) {
	p := NewProject()
	// 初始：example.com/models，package 声明名 models。
	p.AddPackage("example.com/models", "models", "package models\npub type User struct{}\n")
	p.AddFile("app", "a.gx", "package app\nimport m \"models\"\n")
	p.Link()

	pkg, amb := p.ResolveImportTarget("models")
	if amb || pkg == nil || pkg.Path != "example.com/models" {
		t.Fatalf("初始末段解析应到 example.com/models, got %v amb=%v", pkg, amb)
	}

	// 增量：追加第二个同名 package 声明名的包 → 末段变为歧义，不读旧的单值结果。
	p.AddPackage("other/models", "models", "package models\npub type User struct{}\n")
	p.Link()
	if pkg, amb = p.ResolveImportTarget("models"); !amb || pkg != nil {
		t.Fatalf("增量后末段多候选应歧义（不读旧索引）, got %v amb=%v", pkg, amb)
	}

	// 完整路径仍精确命中（不受歧义影响）。
	if pkg, amb = p.ResolveImportTarget("example.com/models"); amb || pkg == nil || pkg.Path != "example.com/models" {
		t.Fatalf("完整路径应始终精确命中, got %v amb=%v", pkg, amb)
	}
}
