package gxcore

import (
	"strings"
	"testing"
)

// 跨包 selector 测试对标 gopls definition/import.txt：
//   - 别名 import（myfoo "mod.com/foo"）后 myfoo.doFoo() 跳到被导入包的 pub 声明
//   - 跨包 references / rename 覆盖所有导入方
//   - 私有符号对导入方不可见；局部同名字段选择不误判为跨包

const cpProducer = "package foo\n\n// DoFoo doc\npub func doFoo() {}\npub type Thing int\nfunc hidden() {}\n"

func cpConsumer(use string) string {
	return "package app\n\nimport myfoo \"mod.com/foo\"\n\nfunc run() {\n    " + use + "\n}\n"
}

func newCPWorkspace(use string) (*Workspace, string, string) {
	return NewWorkspace([]WSDoc{
		{URI: "file:///foo.gx", Src: cpProducer},
		{URI: "file:///app.gx", Src: cpConsumer(use)},
	}), "file:///foo.gx", "file:///app.gx"
}

func spCol(line, token string) int { return strings.Index(line, token) }

// TestCrossPackageDefinition 别名 import 的 selector 跨包跳定义。
func TestCrossPackageDefinition(t *testing.T) {
	w, _, uriApp := newCPWorkspace("myfoo.doFoo()")
	line := strings.Split(cpConsumer("myfoo.doFoo()"), "\n")[5]
	def := w.Definition(uriApp, 5, spCol(line, "doFoo"))
	if def == nil {
		t.Fatal("myfoo.doFoo() 应跨包解析到 pub func doFoo，得到 nil")
	}
	if def.Name != "doFoo" || def.Loc.URI != "file:///foo.gx" || def.Loc.Line != 3 {
		t.Fatalf("跨包定义 = %+v, want foo.gx:3 doFoo", def)
	}
	if def.Role != RoleFunction {
		t.Fatalf("role = %d, want RoleFunction", def.Role)
	}
}

// TestCrossPackageDefinitionDefaultName 默认包名（无别名）也能解析。
func TestCrossPackageDefinitionDefaultName(t *testing.T) {
	w := NewWorkspace([]WSDoc{
		{URI: "file:///foo.gx", Src: cpProducer},
		{URI: "file:///app.gx", Src: "package app\n\nimport \"mod.com/foo\"\n\nfunc run() {\n    foo.doFoo()\n}\n"},
	})
	line := "    foo.doFoo()"
	def := w.Definition("file:///app.gx", 5, spCol(line, "doFoo"))
	if def == nil || def.Name != "doFoo" || def.Loc.URI != "file:///foo.gx" {
		t.Fatalf("默认包名 selector 应跨包解析，得到 %+v", def)
	}
}

// TestCrossPackagePrivateInvisible 私有符号（无 pub）对导入方不可见。
func TestCrossPackagePrivateInvisible(t *testing.T) {
	w, _, uriApp := newCPWorkspace("myfoo.hidden()")
	line := strings.Split(cpConsumer("myfoo.hidden()"), "\n")[5]
	if def := w.Definition(uriApp, 5, spCol(line, "hidden")); def != nil {
		t.Fatalf("私有符号 hidden 不应跨包可见，得到 %+v", def)
	}
}

// TestCrossPackageTypeSelector 跨包类型 selector（myfoo.Thing）也能跳转。
func TestCrossPackageTypeSelector(t *testing.T) {
	// 类型标注形态单独建（use 放进函数体不合适）。
	w := NewWorkspace([]WSDoc{
		{URI: "file:///foo.gx", Src: cpProducer},
		{URI: "file:///app.gx", Src: "package app\n\nimport myfoo \"mod.com/foo\"\n\nvar _ myfoo.Thing\n"},
	})
	line := "var _ myfoo.Thing"
	def := w.Definition("file:///app.gx", 4, spCol(line, "Thing"))
	if def == nil || def.Name != "Thing" || def.Loc.URI != "file:///foo.gx" {
		t.Fatalf("跨包类型 selector 应解析到 Thing，得到 %+v", def)
	}
	if def.Role != RoleType {
		t.Fatalf("role = %d, want RoleType", def.Role)
	}
}

// TestCrossPackageReferences 跨包查引用：消费方的 myfoo.doFoo() 被找到。
func TestCrossPackageReferences(t *testing.T) {
	w, _, uriApp := newCPWorkspace("myfoo.doFoo()")
	line := strings.Split(cpConsumer("myfoo.doFoo()"), "\n")[5]
	refs := w.References(uriApp, 5, spCol(line, "doFoo"))
	if len(refs) == 0 {
		t.Fatal("跨包 selector 应查到引用")
	}
	var sawApp bool
	for _, r := range refs {
		if r.Start.URI == uriApp && r.Start.Line == 5 {
			sawApp = true
		}
	}
	if !sawApp {
		t.Fatalf("引用应含 app.gx:5，得到 %+v", refs)
	}
}

// TestCrossPackageRename 跨包 rename：被导入方 pub 声明 + 导入方 selector 一起改。
func TestCrossPackageRename(t *testing.T) {
	w, _, uriApp := newCPWorkspace("myfoo.doFoo()")
	line := strings.Split(cpConsumer("myfoo.doFoo()"), "\n")[5]
	rt := w.RenameTargetAt(uriApp, 5, spCol(line, "doFoo"))
	if rt == nil || rt.Name != "doFoo" {
		t.Fatalf("跨包 rename 目标 = %+v", rt)
	}
	if rt.DeclRange.Start.URI != "file:///foo.gx" {
		t.Fatalf("rename 声明应在 foo.gx，得到 %+v", rt.DeclRange)
	}
	var sawApp bool
	for _, r := range rt.RefRanges {
		if r.Start.URI == uriApp {
			sawApp = true
		}
	}
	if !sawApp {
		t.Fatalf("rename 应含 app.gx 的 selector 引用，得到 %+v", rt.RefRanges)
	}
}

// TestCrossPackageLocalFieldNotMistaken 局部对象的同名字段选择不误判为跨包 selector。
func TestCrossPackageLocalFieldNotMistaken(t *testing.T) {
	w := NewWorkspace([]WSDoc{
		{URI: "file:///foo.gx", Src: cpProducer},
		{URI: "file:///app.gx", Src: "package app\n\nfunc run() {\n    var obj = 1\n    _ = obj.doFoo\n}\n"},
	})
	// obj 未 import，左侧别名解析不到 BkImport → 不跨包。
	line := "    _ = obj.doFoo"
	if def := w.Definition("file:///app.gx", 4, spCol(line, "doFoo")); def != nil {
		t.Fatalf("局部字段选择不应误判为跨包，得到 %+v", def)
	}
}

// TestCrossPackageMultipleConsumers 多个导入方：references/rename 覆盖全部。
func TestCrossPackageMultipleConsumers(t *testing.T) {
	w := NewWorkspace([]WSDoc{
		{URI: "file:///foo.gx", Src: cpProducer},
		{URI: "file:///a.gx", Src: "package a\n\nimport f \"mod.com/foo\"\n\nfunc a() { f.doFoo() }\n"},
		{URI: "file:///b.gx", Src: "package b\n\nimport f \"mod.com/foo\"\n\nfunc b() { f.doFoo() }\n"},
	})
	line := "func a() { f.doFoo() }"
	rt := w.RenameTargetAt("file:///a.gx", 4, spCol(line, "doFoo"))
	if rt == nil {
		t.Fatal("多导入方 rename 目标不应为 nil")
	}
	seen := map[string]bool{}
	for _, r := range rt.RefRanges {
		seen[r.Start.URI] = true
	}
	if !seen["file:///a.gx"] || !seen["file:///b.gx"] {
		t.Fatalf("rename 应覆盖 a.gx 与 b.gx 两个导入方，得到 %+v", rt.RefRanges)
	}
}

// TestPubTypeDeclParsed 守门：pub type X 必须建成带 NPubModifier 的 TYPE_DECL
// （曾有 parser bug：pub type 被当成表达式，导致跨包类型导出失效）。
func TestPubTypeDeclParsed(t *testing.T) {
	a := Parse("package foo\n\npub type Thing int\n")
	found := false
	for i := range a.Nodes {
		n := &a.Nodes[i]
		if n.Kind != NTypeDecl || n.Name != "Thing" || !n.IsDeclaration {
			continue
		}
		found = true
		hasPub := false
		for j := range a.Nodes {
			if a.Nodes[j].Parent == i && a.Nodes[j].Kind == NPubModifier {
				hasPub = true
			}
		}
		if !hasPub {
			t.Fatal("pub type Thing 的 TYPE_DECL 缺少 NPubModifier 子节点")
		}
	}
	if !found {
		t.Fatal("pub type Thing 未被解析为 TYPE_DECL 声明")
	}
}

// TestCrossPackageReferencesFromDecl 从被导入包的 pub 声明发起查引用，应拿到
// 导入方 group 的 selector 引用（gopls: references on declaration）。
func TestCrossPackageReferencesFromDecl(t *testing.T) {
	w := NewWorkspace([]WSDoc{
		{URI: "file:///foo.gx", Src: cpProducer},
		{URI: "file:///app.gx", Src: cpConsumer("myfoo.doFoo()")},
	})
	// producer 中 "pub func doFoo" 的 doFoo 在 line3 col9（"pub func " 长 9）。
	refs := w.References("file:///foo.gx", 3, 9)
	var sawApp bool
	for _, r := range refs {
		if r.Start.URI == "file:///app.gx" && r.Start.Line == 5 {
			sawApp = true
		}
	}
	if !sawApp {
		t.Fatalf("从声明查引用应含 app.gx:5 的 selector，得到 %+v", refs)
	}
}

// TestCrossPackageRenameFromDecl 从被导入包声明发起 rename，也应改导入方 selector。
func TestCrossPackageRenameFromDecl(t *testing.T) {
	w := NewWorkspace([]WSDoc{
		{URI: "file:///foo.gx", Src: cpProducer},
		{URI: "file:///app.gx", Src: cpConsumer("myfoo.doFoo()")},
	})
	rt := w.RenameTargetAt("file:///foo.gx", 3, 9)
	if rt == nil || rt.Name != "doFoo" {
		t.Fatalf("从声明 rename 目标 = %+v", rt)
	}
	var sawApp bool
	for _, r := range rt.RefRanges {
		if r.Start.URI == "file:///app.gx" {
			sawApp = true
		}
	}
	if !sawApp {
		t.Fatalf("从声明 rename 应含 app.gx selector，得到 %+v", rt.RefRanges)
	}
}
