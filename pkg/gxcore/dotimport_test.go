package gxcore

import (
	"strings"
	"testing"
)

// 点导入（import . "mod.com/foo"）裸名跳转/引用/重命名守门。
// compiler.Bindings 有意不为 . / _ 导入建绑定，因此这里由 gxcore.Workspace
// 按 import 声明建立 . 导入 → 被导入包 pubDecls 的映射，不按名字全局扫描。

const diProducer = "package foo\n\n// DoFoo doc\npub func doFoo() {}\npub type Thing int\nfunc hidden() {}\n"

func diConsumer(imports string, use string) string {
	return "package app\n\n" + imports + "\n\nfunc run() {\n    " + use + "\n}\n"
}

func newDIWorkspace(imports, use string) (*Workspace, string, string) {
	return NewWorkspace([]WSDoc{
		{URI: "file:///foo.gx", Src: diProducer},
		{URI: "file:///app.gx", Src: diConsumer(imports, use)},
	}), "file:///foo.gx", "file:///app.gx"
}

// TestDotImportDefinition 单条点导入的裸名跳转到被导入包 pub 声明。
func TestDotImportDefinition(t *testing.T) {
	w, _, uriApp := newDIWorkspace("import . \"mod.com/foo\"", "doFoo()")
	def := w.Definition(uriApp, 5, 4)
	if def == nil || def.Name != "doFoo" || def.Loc.URI != "file:///foo.gx" || def.Loc.Line != 3 {
		t.Fatalf("点导入裸名定义 = %+v, want foo.gx:3 doFoo", def)
	}
	if def.Role != RoleFunction {
		t.Fatalf("role = %d, want RoleFunction", def.Role)
	}
}

func TestDotImportDefinitionGrouped(t *testing.T) {
	imports := "import (\n    . \"mod.com/foo\"\n)"
	w := NewWorkspace([]WSDoc{
		{URI: "file:///foo.gx", Src: diProducer},
		{URI: "file:///app.gx", Src: diConsumer(imports, "doFoo()")},
	})
	// grouped import 使 doFoo 移到 line 7。
	def := w.Definition("file:///app.gx", 7, 4)
	if def == nil || def.Loc.URI != "file:///foo.gx" {
		t.Fatalf("import ( . ... ) 点导入应解析，得到 %+v", def)
	}
}

func TestDotImportPrivateInvisible(t *testing.T) {
	w := NewWorkspace([]WSDoc{
		{URI: "file:///foo.gx", Src: diProducer},
		{URI: "file:///app.gx", Src: diConsumer("import . \"mod.com/foo\"", "hidden()")},
	})
	if def := w.Definition("file:///app.gx", 5, 4); def != nil {
		t.Fatalf("点导入不应暴露私有符号 hidden，得到 %+v", def)
	}
}

func TestDotImportType(t *testing.T) {
	w := NewWorkspace([]WSDoc{
		{URI: "file:///foo.gx", Src: diProducer},
		{URI: "file:///app.gx", Src: "package app\n\nimport . \"mod.com/foo\"\n\nvar _ Thing\n"},
	})
	line := "var _ Thing"
	def := w.Definition("file:///app.gx", 4, strings.Index(line, "Thing"))
	if def == nil || def.Name != "Thing" || def.Role != RoleType {
		t.Fatalf("点导入类型裸名应解析到 Thing(type)，得到 %+v", def)
	}
}

func TestDotImportReferencesAndRenameFromUsage(t *testing.T) {
	w := NewWorkspace([]WSDoc{
		{URI: "file:///foo.gx", Src: diProducer},
		{URI: "file:///app.gx", Src: diConsumer("import . \"mod.com/foo\"", "doFoo()")},
	})
	refs := w.References("file:///app.gx", 5, 4)
	if len(refs) == 0 || refs[0].Start.URI != "file:///app.gx" || refs[0].Start.Line != 5 {
		t.Fatalf("点导入裸名引用 = %+v", refs)
	}

	rt := w.RenameTargetAt("file:///app.gx", 5, 4)
	if rt == nil || rt.Name != "doFoo" {
		t.Fatalf("点导入 rename 目标 = %+v", rt)
	}
	if rt.DeclRange.Start.URI != "file:///foo.gx" {
		t.Fatalf("rename 声明应在 foo.gx，得到 %+v", rt.DeclRange)
	}
	var sawApp bool
	for _, r := range rt.RefRanges {
		if r.Start.URI == "file:///app.gx" && r.Start.Line == 5 {
			sawApp = true
		}
	}
	if !sawApp {
		t.Fatalf("rename 应含 app.gx 裸名引用，得到 %+v", rt.RefRanges)
	}
}

func TestDotImportReferencesAndRenameFromDecl(t *testing.T) {
	w := NewWorkspace([]WSDoc{
		{URI: "file:///foo.gx", Src: diProducer},
		{URI: "file:///app.gx", Src: diConsumer("import . \"mod.com/foo\"", "doFoo()")},
	})
	// 从被导入包声明发起：应补上点导入方的裸名引用。
	refs := w.References("file:///foo.gx", 3, 9)
	var sawApp bool
	for _, r := range refs {
		if r.Start.URI == "file:///app.gx" && r.Start.Line == 5 {
			sawApp = true
		}
	}
	if !sawApp {
		t.Fatalf("从声明查引用应含 app.gx 点导入裸名，得到 %+v", refs)
	}

	rt := w.RenameTargetAt("file:///foo.gx", 3, 9)
	if rt == nil {
		t.Fatal("从声明 rename 不应为 nil")
	}
	var sawAppRename bool
	for _, r := range rt.RefRanges {
		if r.Start.URI == "file:///app.gx" && r.Start.Line == 5 {
			sawAppRename = true
		}
	}
	if !sawAppRename {
		t.Fatalf("从声明 rename 应含 app.gx 裸名引用，得到 %+v", rt.RefRanges)
	}
}

func TestDotImportLocalShadowWins(t *testing.T) {
	w := NewWorkspace([]WSDoc{
		{URI: "file:///foo.gx", Src: diProducer},
		{URI: "file:///app.gx", Src: diConsumer("import . \"mod.com/foo\"", "doFoo := 1\n    _ = doFoo")},
	})
	// line 6: `_ = doFoo` 的 doFoo 解析到本地短变量声明，不跨包。
	def := w.Definition("file:///app.gx", 6, 8)
	if def == nil || def.Loc.URI != "file:///app.gx" {
		t.Fatalf("局部遮蔽应优先，得到 %+v", def)
	}
	// 从被导入包声明查引用，不应把遮蔽的局部变量算作跨包引用。
	refs := w.References("file:///foo.gx", 3, 9)
	for _, r := range refs {
		if r.Start.URI == "file:///app.gx" && r.Start.Line == 6 {
			t.Fatalf("遮蔽局部变量不应算作点导入引用，得到 %+v", refs)
		}
	}
}

func TestDotImportAmbiguous(t *testing.T) {
	w := NewWorkspace([]WSDoc{
		{URI: "file:///foo.gx", Src: diProducer},
		{URI: "file:///bar.gx", Src: "package bar\n\npub func doFoo() {}\n"},
		{URI: "file:///app.gx", Src: "package app\n\nimport . \"mod.com/foo\"\nimport . \"mod.com/bar\"\n\nfunc run() {\n    doFoo()\n}\n"},
	})
	if def := w.Definition("file:///app.gx", 6, 4); def != nil {
		t.Fatalf("两个点导入导出同名符号应视为歧义、不跳转，得到 %+v", def)
	}
}

func TestParseDotImportSpec(t *testing.T) {
	// 守门：单点 import . "path" 必须在 AST 中留下 IMPORT_SPEC。
	a := Parse("package app\n\nimport . \"mod.com/foo\"\n")
	found := false
	for i := range a.Nodes {
		n := &a.Nodes[i]
		if n.Kind == NImportSpec && n.Name == "mod.com/foo" {
			found = true
		}
	}
	if !found {
		t.Fatal("import . \"mod.com/foo\" 未解析为 IMPORT_SPEC")
	}
}

func TestDotImportRename(t *testing.T) {
	w := NewWorkspace([]WSDoc{
		{URI: "file:///foo.gx", Src: diProducer},
		{URI: "file:///app.gx", Src: diConsumer("import . \"mod.com/foo\"", "doFoo()")},
	})
	rt := w.RenameTargetAt("file:///app.gx", 5, 4)
	if rt == nil || rt.Name != "doFoo" {
		t.Fatalf("点导入裸名 rename = %+v", rt)
	}
	if rt.DeclRange.Start.URI != "file:///foo.gx" || rt.DeclRange.Start.Line != 3 {
		t.Fatalf("rename 声明位置 = %+v, want foo.gx:3", rt.DeclRange)
	}
	var sawUse bool
	for _, r := range rt.RefRanges {
		if r.Start.URI == "file:///app.gx" && r.Start.Line == 5 {
			sawUse = true
		}
	}
	if !sawUse {
		t.Fatalf("rename 应含 app.gx 裸名引用，得到 %+v", rt.RefRanges)
	}
}

func TestDotImportDotSelectorNotMistaken(t *testing.T) {
	// `obj.doFoo` 的右侧不应被当成点导入裸名（即使 doFoo 同时被点导入）。
	w := NewWorkspace([]WSDoc{
		{URI: "file:///foo.gx", Src: diProducer},
		{URI: "file:///app.gx", Src: "package app\n\nimport . \"mod.com/foo\"\n\nfunc run() {\n    var obj = 1\n    _ = obj.doFoo\n}\n"},
	})
	if def := w.Definition("file:///app.gx", 6, 12); def != nil {
		t.Fatalf("selector 右侧不应被点导入解析误伤，得到 %+v", def)
	}
}
