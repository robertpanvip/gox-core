package gxcore

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// 评审第 5 轮 P2 追加场景。全部以 Project 语义为权威，wsTypeIndex 为镜像核对。

// 场景：多名字字段（Name, Nickname string）在 Workspace 镜像中逐个可见，
// 且字段类型 = Project 投影；链式成员所需 field 表完整。
func TestMatrixMultiNameFieldsInWorkspace(t *testing.T) {
	docs := []WSDoc{
		{URI: "file:///m.gx", Src: "package m\npub type User struct { Name, Nickname string; Age, Score int }\n", ImportPath: "app/m"},
	}
	w := NewWorkspace(docs)
	p := w.Project()
	idx := w.types["app/m"]
	if idx == nil || idx.types["User"] == nil {
		t.Fatal("Workspace 应索引 User")
	}
	sem := p.TypeSemanticsOf(compiler.TypeKey{Package: "app/m", Name: "User"})
	for f, want := range map[string]string{"Name": "string", "Nickname": "string", "Age": "int", "Score": "int"} {
		if sem.Fields[f] != want {
			t.Errorf("Project User.%s = %q want %q", f, sem.Fields[f], want)
		}
		if idx.types["User"].fields[f] != want {
			t.Errorf("Workspace User.%s = %q want %q", f, idx.types["User"].fields[f], want)
		}
	}
}

// 场景：type X int（新类型，other）与 type X = int（别名）区别——kind 与 aliasTo。
func TestMatrixDefinedTypeVsAlias(t *testing.T) {
	docs := []WSDoc{
		{URI: "file:///d.gx", Src: "package d\ntype MyInt int\ntype AliasInt = int\ntype interfaceConfig int\ntype structuralData int\n", ImportPath: "app/d"},
	}
	w := NewWorkspace(docs)
	p := w.Project()
	cases := []struct {
		name string
		kind string
		alias string
	}{
		{"MyInt", "other", ""},
		{"AliasInt", "alias", "int"},
		{"interfaceConfig", "other", ""}, // 名字含 interface 但为底层类型定义
		{"structuralData", "other", ""},  // 名字含 struct 但为底层类型定义
	}
	for _, c := range cases {
		sem := p.TypeSemanticsOf(compiler.TypeKey{Package: "app/d", Name: c.name})
		if sem == nil {
			t.Fatalf("%s 语义缺失", c.name)
		}
		if sem.Kind != c.kind || sem.AliasTo != c.alias {
			t.Errorf("%s: kind=%q aliasTo=%q, want kind=%q aliasTo=%q", c.name, sem.Kind, sem.AliasTo, c.kind, c.alias)
		}
		// Workspace 镜像一致。
		td := w.types["app/d"].types[c.name]
		if td == nil || td.kind != c.kind || td.aliasTo != c.alias {
			t.Errorf("Workspace %s: %+v, want kind=%q aliasTo=%q", c.name, td, c.kind, c.alias)
		}
	}
}

// 场景：同一类型由两个文件分别贡献字段和方法——语义合并完整。
func TestMatrixTwoFilesContributeOneType(t *testing.T) {
	p := compiler.NewProject()
	p.AddFile("app/p", "app/p#0", "package p\ntype User struct { Name string }\n")
	p.AddFile("app/p", "app/p#1", "package p\nfunc (u User) Greet() string { return u.Name }\n")
	p.Link()
	sem := p.TypeSemanticsOf(compiler.TypeKey{Package: "app/p", Name: "User"})
	if sem == nil {
		t.Fatal("User 语义缺失")
	}
	if sem.Fields["Name"] != "string" {
		t.Errorf("跨文件字段 Name 缺失: %+v", sem.Fields)
	}
	if gm := sem.Methods["Greet"]; gm == nil || gm.Sig != "()->string" {
		t.Errorf("跨文件方法 Greet 缺失或签名错: %+v", gm)
	}
}

// 场景：同一类型重复方法声明（跨文件）——TypeSemantics kept-first，确定性。
func TestMatrixDuplicateMethodSemantics(t *testing.T) {
	p := compiler.NewProject()
	p.AddFile("app/p", "app/p#0", "package p\ntype User struct{}\nfunc (u User) Get() string { return \"\" }\n")
	p.AddFile("app/p", "app/p#1", "package p\nfunc (u User) Get(x int) int { return x }\n")
	p.Link()
	sem := p.TypeSemanticsOf(compiler.TypeKey{Package: "app/p", Name: "User"})
	if sem == nil || sem.Methods["Get"] == nil || sem.Methods["Get"].Sig != "()->string" {
		t.Fatalf("重复方法应保留首个签名 ()->string, got %+v", sem)
	}
}

// 场景：Project 修改文件后，Workspace 之外的旧语义投影不残留（缓存失效已由
// compiler 测试覆盖；此处验证 Project 层面语义随更新即时变化）。
func TestMatrixSemanticsChangeAfterUpdate(t *testing.T) {
	p := compiler.NewProject()
	p.AddPackage("app/p", "p", "package p\ntype User struct { Name string }\n")
	p.Link()
	if sem := p.TypeSemanticsOf(compiler.TypeKey{Package: "app/p", Name: "User"}); sem == nil || sem.Fields["Name"] != "string" {
		t.Fatalf("初始字段错: %+v", sem)
	}
	p.UpdateFile("app/p", "app/p#0", "package p\ntype User struct { Name string; Age int }\n")
	sem := p.TypeSemanticsOf(compiler.TypeKey{Package: "app/p", Name: "User"})
	if sem == nil || sem.Fields["Age"] != "int" {
		t.Fatalf("更新后应含 Age int: %+v", sem)
	}
}

// 场景：嵌入字段与接口嵌入不应误建字段语义，也不崩溃；Project 与 Workspace
// 对嵌入字段一致地不把它放进命名字段表（嵌入展开另有路径处理）。
func TestMatrixEmbeddedFieldsNoCrash(t *testing.T) {
	docs := []WSDoc{
		{URI: "file:///e.gx", Src: "package e\npub type Base struct { ID int }\npub type Runner interface { Run() }\npub type User struct { Base; *Runner; Name string }\n", ImportPath: "app/e"},
	}
	w := NewWorkspace(docs)
	p := w.Project()
	sem := p.TypeSemanticsOf(compiler.TypeKey{Package: "app/e", Name: "User"})
	if sem == nil {
		t.Fatal("User 语义不应为 nil")
	}
	// 命名字段只有 Name；嵌入的 Base/*Runner 无独立名字，不应进入 Fields。
	if sem.Fields["Name"] != "string" {
		t.Errorf("Name 字段应存在: %+v", sem.Fields)
	}
	for _, embedded := range []string{"Base", "Runner"} {
		if _, ok := sem.Fields[embedded]; ok {
			t.Errorf("嵌入字段 %s 不应作为命名字段进入 Fields: %+v", embedded, sem.Fields)
		}
	}
	// Workspace 镜像同样不崩且一致。
	td := w.types["app/e"].types["User"]
	if td == nil {
		t.Fatal("Workspace 应索引 User")
	}
	if td.fields["Name"] != "string" {
		t.Errorf("Workspace Name 字段错: %+v", td.fields)
	}
}
