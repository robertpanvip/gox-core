package gxcore

import (
	"strings"
	"testing"
)

// 跨函数返回值 + 方法调用跨包 receiver 守门（docs/24 §10.14）。
// 类型来自 compiler.Bindings（已推断短变量/函数返回），方法映射由 gxcore.Workspace
// 的轻量类型图提供；不按方法名全局扫描。

const tlProducer = "package foo\n\npub type Thing int\n\npub func (t Thing) DoWork() {}\nfunc (t Thing) hidden() {}\n"
const tlInterfaceProducer = "package foo\n\npub type Worker interface {\n    pub work()\n}\n"

func tlConsumer(pkg, use string) string {
	return "package " + pkg + "\n\nimport f \"mod.com/foo\"\n\nfunc run() {\n    var t f.Thing\n    " + use + "\n}\n"
}

func tlCallLine(uri string) string { return "    t.DoWork()" }

// TestMethodDefinitionCrossPackage 类型标注 `var t f.Thing` 后 t.DoWork() 跨包跳定义。
func TestMethodDefinitionCrossPackage(t *testing.T) {
	srcApp := tlConsumer("app", "t.DoWork()")
	w := NewWorkspace([]WSDoc{
		{URI: "file:///tl_foo.gx", Src: tlProducer},
		{URI: "file:///tl_app.gx", Src: srcApp},
	})
	line := strings.Split(srcApp, "\n")[6]
	def := w.Definition("file:///tl_app.gx", 6, strings.Index(line, "DoWork"))
	if def == nil || def.Name != "DoWork" || def.Loc.URI != "file:///tl_foo.gx" {
		t.Fatalf("跨包方法定义 = %+v, want foo.gx DoWork", def)
	}
	if def.Role != RoleFunction {
		t.Fatalf("role = %d, want RoleFunction", def.Role)
	}
}

// TestMethodDefinitionViaFuncResult 跨函数返回值推断：t := makeThing() 后 t.DoWork()。
func TestMethodDefinitionViaFuncResult(t *testing.T) {
	srcApp := "package app\n\nimport f \"mod.com/foo\"\n\nfunc makeThing() f.Thing { return 1 }\n\nfunc run() {\n    t := makeThing()\n    t.DoWork()\n}\n"
	w := NewWorkspace([]WSDoc{
		{URI: "file:///tl_foo.gx", Src: tlProducer},
		{URI: "file:///tl_app.gx", Src: srcApp},
	})
	line := strings.Split(srcApp, "\n")[8]
	def := w.Definition("file:///tl_app.gx", 8, strings.Index(line, "DoWork"))
	if def == nil || def.Name != "DoWork" || def.Loc.URI != "file:///tl_foo.gx" {
		t.Fatalf("跨函数返回值推断后方法定义 = %+v", def)
	}
}

// TestMethodDefinitionInterface 接口变量方法调用解析到接口方法声明。
func TestMethodDefinitionInterface(t *testing.T) {
	srcApp := "package app\n\nimport f \"mod.com/foo\"\n\ntype local struct{}\n\nfunc (l local) work() {}\n\nfunc run() {\n    var w f.Worker\n    w.work()\n}\n"
	w := NewWorkspace([]WSDoc{
		{URI: "file:///tl_foo.gx", Src: tlInterfaceProducer},
		{URI: "file:///tl_app.gx", Src: srcApp},
	})
	line := strings.Split(srcApp, "\n")[10]
	def := w.Definition("file:///tl_app.gx", 10, strings.Index(line, "work"))
	if def == nil || def.Name != "work" || def.Loc.URI != "file:///tl_foo.gx" {
		t.Fatalf("接口方法定义 = %+v, want foo.gx work", def)
	}
}

// TestMethodHoverCrossPackage 方法调用 hover 给出跨包接收者类型。
func TestMethodHoverCrossPackage(t *testing.T) {
	srcApp := tlConsumer("app", "t.DoWork()")
	w := NewWorkspace([]WSDoc{
		{URI: "file:///tl_foo.gx", Src: tlProducer},
		{URI: "file:///tl_app.gx", Src: srcApp},
	})
	line := strings.Split(srcApp, "\n")[6]
	h := w.Hover("file:///tl_app.gx", 6, strings.Index(line, "DoWork"))
	if h == nil || h.Name != "DoWork" || !strings.Contains(h.TypeText, "foo.Thing") {
		t.Fatalf("方法 hover = %+v, want DoWork/foo.Thing", h)
	}
}

// TestMethodPrivateInvisible 私有方法对导入方不可见。
func TestMethodPrivateInvisible(t *testing.T) {
	srcApp := tlConsumer("app", "t.hidden()")
	w := NewWorkspace([]WSDoc{
		{URI: "file:///tl_foo.gx", Src: tlProducer},
		{URI: "file:///tl_app.gx", Src: srcApp},
	})
	line := strings.Split(srcApp, "\n")[6]
	if def := w.Definition("file:///tl_app.gx", 6, strings.Index(line, "hidden")); def != nil {
		t.Fatalf("私有方法不应跨包可见，得到 %+v", def)
	}
}

// TestMethodReferencesAndRenameCrossPackage 方法调用点 refs/rename 覆盖所有导入方。
func TestMethodReferencesAndRenameCrossPackage(t *testing.T) {
	srcA := tlConsumer("app", "t.DoWork()")
	srcB := tlConsumer("other", "t.DoWork()")
	w := NewWorkspace([]WSDoc{
		{URI: "file:///tl_foo.gx", Src: tlProducer},
		{URI: "file:///tl_a.gx", Src: srcA},
		{URI: "file:///tl_b.gx", Src: srcB},
	})
	lineA := strings.Split(srcA, "\n")[6]
	col := strings.Index(lineA, "DoWork")

	refs := w.References("file:///tl_a.gx", 6, col)
	seen := map[string]bool{}
	for _, r := range refs {
		seen[r.Start.URI] = true
	}
	if !seen["file:///tl_a.gx"] || !seen["file:///tl_b.gx"] {
		t.Fatalf("方法引用应覆盖两个调用方，得到 %+v", refs)
	}

	rt := w.RenameTargetAt("file:///tl_a.gx", 6, col)
	if rt == nil || rt.Name != "DoWork" {
		t.Fatalf("方法 rename 目标 = %+v", rt)
	}
	if rt.DeclRange.Start.URI != "file:///tl_foo.gx" {
		t.Fatalf("rename 声明应在 foo.gx，得到 %+v", rt.DeclRange)
	}
	seenEdit := map[string]bool{}
	for _, r := range rt.RefRanges {
		seenEdit[r.Start.URI] = true
	}
	if !seenEdit["file:///tl_a.gx"] || !seenEdit["file:///tl_b.gx"] {
		t.Fatalf("方法 rename 应覆盖两个调用方，得到 %+v", rt.RefRanges)
	}
}

// TestAnonymousBlankReceiverCrossPackage 匿名 (T) / blank (_ T) receiver 的方法
// 必须进入跨包类型索引。回归：旧 frontReceiverTypeName 靠 token 提取，对这两种
// 形态返回空串，方法被跳过，导入方 t.DoWork() 无法解析定义。
func TestAnonymousBlankReceiverCrossPackage(t *testing.T) {
	for _, recv := range []string{"Thing", "_ Thing"} {
		name := "anon"
		if recv[0] == '_' {
			name = "blank"
		}
		t.Run(name, func(t *testing.T) {
			producer := "package foo\n\npub type Thing int\n\npub func (" + recv + ") DoWork() {}\n"
			srcApp := tlConsumer("app", "t.DoWork()")
			w := NewWorkspace([]WSDoc{
				{URI: "file:///tl_foo.gx", Src: producer},
				{URI: "file:///tl_app.gx", Src: srcApp},
			})
			line := strings.Split(srcApp, "\n")[6]
			def := w.Definition("file:///tl_app.gx", 6, strings.Index(line, "DoWork"))
			if def == nil || def.Name != "DoWork" || def.Loc.URI != "file:///tl_foo.gx" {
				t.Fatalf("receiver=%q 的方法跨包定义 = %+v, want foo.gx DoWork", recv, def)
			}
		})
	}
}

// TestMethodReferencesAndRenameFromDecl 从方法声明侧查引用/rename 也覆盖导入方。
func TestMethodReferencesAndRenameFromDecl(t *testing.T) {
	srcA := tlConsumer("app", "t.DoWork()")
	w := NewWorkspace([]WSDoc{
		{URI: "file:///tl_foo.gx", Src: tlProducer},
		{URI: "file:///tl_a.gx", Src: srcA},
	})
	// 声明锚点：`pub func (t Thing) DoWork()` 的 DoWork 在 line4 col19。
	refs := w.References("file:///tl_foo.gx", 4, 19)
	var sawApp bool
	for _, r := range refs {
		if r.Start.URI == "file:///tl_a.gx" && r.Start.Line == 6 {
			sawApp = true
		}
	}
	if !sawApp {
		t.Fatalf("从方法声明查引用应含 app 调用点，得到 %+v", refs)
	}

	rt := w.RenameTargetAt("file:///tl_foo.gx", 4, 19)
	if rt == nil {
		t.Fatal("从方法声明 rename 不应为 nil")
	}
	var sawAppEdit bool
	for _, r := range rt.RefRanges {
		if r.Start.URI == "file:///tl_a.gx" {
			sawAppEdit = true
		}
	}
	if !sawAppEdit {
		t.Fatalf("从方法声明 rename 应含 app 调用点，得到 %+v", rt.RefRanges)
	}
}
