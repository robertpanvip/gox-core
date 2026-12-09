package gxcore

import (
	"strings"
	"testing"
)

// samepkg_typelink_test.go —— 同名包路径末段冲突在「类型图链路」的守门（docs/24 §10.18）。
// samepkg_test.go 只覆盖了 selector/pub func；本文件覆盖 typeKey/methodKey 身份：
//   - 传 ImportPath 后，typeKey.pkg 必须以 identity 为基准（否则本包私有方法被误判跨包）；
//   - 两个同名包各自类型/方法的 typeDefinition、methodDefinition 不串包；
//   - methodInfoAt 必须限定当前 group，避免各 group 拼接源码 anchor 从 0 计而碰撞。

// 本包内定义类型 Thing 并调用其私有方法 hidden。
const spLocalMethod = "package thing\n\ntype Thing int\n\nfunc (t Thing) hidden() {}\n\nfunc run() {\n    var t Thing\n    t.hidden()\n}\n"

// TestSamePkgLocalPrivateMethodVisible 传 ImportPath 后，本包私有方法仍应可见。
// 回归 bug：resolveMethodCall 用 key.pkg(identity) != g.pkg(声明名) 判断跨包，
// 导致本包私有方法被当作跨包私有而过滤。
func TestSamePkgLocalPrivateMethodVisible(t *testing.T) {
	w := NewWorkspace([]WSDoc{
		{URI: "file:///sp_local.gx", Src: spLocalMethod, ImportPath: "mod.com/a/thing"},
	})
	lines := strings.Split(spLocalMethod, "\n")
	col := strings.Index(lines[8], "hidden")
	def := w.Definition("file:///sp_local.gx", 8, col)
	if def == nil || def.Name != "hidden" {
		t.Fatalf("本包私有方法应可见，Definition = %+v", def)
	}
	if def.Loc.Line != 4 {
		t.Fatalf("应跳到 hidden 声明 line4，得到 line%d", def.Loc.Line)
	}
}

const spThingA = "package thing\n\npub type Thing int\n\npub func (t Thing) DoWork() {}\n"
const spThingB = "package thing\n\npub type Thing int\n\npub func (t Thing) DoWork() {}\n"

// 消费方：line0 package,1 空,2 import a,3 import b,4 空,5 func run,
// 6 var x a.Thing,7 x.DoWork(),8 var y b.Thing,9 y.DoWork(),10 }
const spConsumer = "package app\n\nimport a \"mod.com/a/thing\"\nimport b \"mod.com/b/thing\"\n\nfunc run() {\n    var x a.Thing\n    x.DoWork()\n    var y b.Thing\n    y.DoWork()\n}\n"

func samePkgTypeWorkspace(t *testing.T) *Workspace {
	t.Helper()
	return NewWorkspace([]WSDoc{
		{URI: "file:///sp_a.gx", Src: spThingA, ImportPath: "mod.com/a/thing"},
		{URI: "file:///sp_b.gx", Src: spThingB, ImportPath: "mod.com/b/thing"},
		{URI: "file:///sp_app.gx", Src: spConsumer},
	})
}

// TestSamePkgMethodDefinitionNotMixed 两个同名 Thing 的方法调用各自跳到正确包。
func TestSamePkgMethodDefinitionNotMixed(t *testing.T) {
	w := samePkgTypeWorkspace(t)
	lines := strings.Split(spConsumer, "\n")
	defA := w.Definition("file:///sp_app.gx", 7, strings.Index(lines[7], "DoWork"))
	defB := w.Definition("file:///sp_app.gx", 9, strings.Index(lines[9], "DoWork"))
	if defA == nil || defB == nil {
		t.Fatalf("两个方法调用都应解析，A=%+v B=%+v", defA, defB)
	}
	if defA.Loc.URI != "file:///sp_a.gx" {
		t.Fatalf("a.Thing.DoWork 应跳 sp_a.gx，得到 %s", defA.Loc.URI)
	}
	if defB.Loc.URI != "file:///sp_b.gx" {
		t.Fatalf("b.Thing.DoWork 应跳 sp_b.gx，得到 %s", defB.Loc.URI)
	}
}

// TestSamePkgTypeDefinitionNotMixed 两个同名 Thing 的类型标注各自跳到正确包。
func TestSamePkgTypeDefinitionNotMixed(t *testing.T) {
	w := samePkgTypeWorkspace(t)
	lines := strings.Split(spConsumer, "\n")
	defA := w.TypeDefinition("file:///sp_app.gx", 6, strings.Index(lines[6], "a.Thing")+2)
	defB := w.TypeDefinition("file:///sp_app.gx", 8, strings.Index(lines[8], "b.Thing")+2)
	if defA == nil || defB == nil {
		t.Fatalf("两个类型引用都应解析，A=%+v B=%+v", defA, defB)
	}
	if defA.Loc.URI != "file:///sp_a.gx" {
		t.Fatalf("a.Thing 应跳 sp_a.gx，得到 %s", defA.Loc.URI)
	}
	if defB.Loc.URI != "file:///sp_b.gx" {
		t.Fatalf("b.Thing 应跳 sp_b.gx，得到 %s", defB.Loc.URI)
	}
}

// TestSamePkgMethodRefsFromDeclNotMixed 从 a/thing 的 DoWork 声明查引用，
// 只应命中 a.Thing 的调用点，不串到 b/thing。两个包源码完全一致 → anchor 相同，
// 若 methodInfoAt 不按 group 限定会命中错误的 methodInfo。
func TestSamePkgMethodRefsFromDeclNotMixed(t *testing.T) {
	w := samePkgTypeWorkspace(t)
	linesA := strings.Split(spThingA, "\n")
	// 从 a/thing 的 DoWork 声明 (line4) 查引用。
	refs := w.References("file:///sp_a.gx", 4, strings.Index(linesA[4], "DoWork"))
	var sawA, sawB bool
	for _, r := range refs {
		if r.Start.URI != "file:///sp_app.gx" {
			continue
		}
		if r.Start.Line == 7 {
			sawA = true
		}
		if r.Start.Line == 9 {
			sawB = true
		}
	}
	if !sawA {
		t.Fatalf("a/thing DoWork 引用应含 a.Thing 调用(line7)，得到 %+v", refs)
	}
	if sawB {
		t.Fatalf("a/thing DoWork 引用不应含 b.Thing 调用(line9)，得到 %+v", refs)
	}
}

// TestSamePkgImplementationsWithImportPath 传 ImportPath 后，从接口方法名查实现。
// 回归 bug：interfaceAt 用 w.types[mi.recv.pkg]，mi.recv.pkg 是声明名 "foo"，
// 而 w.types 以 identity "mod.com/foo" 为 key → 查不到接口 → 实现为空。
func TestSamePkgImplementationsWithImportPath(t *testing.T) {
	w := NewWorkspace([]WSDoc{{URI: "file:///sp_impl.gx", Src: implFoo, ImportPath: "mod.com/foo"}})
	line := strings.Split(implFoo, "\n")[3] // "    pub work()"
	impls := w.Implementations("file:///sp_impl.gx", 3, strings.Index(line, "work"))
	names := map[string]bool{}
	for _, d := range impls {
		names[d.Name] = true
	}
	if !names["A"] || !names["B"] {
		t.Fatalf("传 ImportPath 后从接口方法查实现 = %v, want {A,B}", names)
	}
}

// TestSamePkgTypeKeyIdentity 白盒：确认 buildTypeIndex 产出的 typeKey.pkg 是否以 identity 为基准。
func TestSamePkgTypeKeyIdentity(t *testing.T) {
	w := NewWorkspace([]WSDoc{{URI: "file:///sp_k.gx", Src: spThingA, ImportPath: "mod.com/a/thing"}})
	idx := w.types["mod.com/a/thing"]
	if idx == nil {
		t.Fatalf("w.types 应以 identity 为 key")
	}
	td := idx.types["Thing"]
	if td == nil {
		t.Fatalf("Thing 类型应存在")
	}
	if td.key.pkg != "mod.com/a/thing" {
		t.Fatalf("typeKey.pkg = %q, want identity %q（当前用 package 声明名，同名包会串）", td.key.pkg, "mod.com/a/thing")
	}
}

// spCompA/B：两个同名包各有不同方法，验证类型 receiver 补全不串包。
const spCompA = "package thing\n\npub type Thing int\n\npub func (t Thing) OnlyA() {}\n\nfunc run() {\n    var t Thing\n    t.\n}\n"
const spCompB = "package thing\n\npub type Thing int\n\npub func (t Thing) OnlyB() {}\n"

// TestSamePkgCompletionNotMixed 本包类型补全只列本包方法，不含同名包的方法。
func TestSamePkgCompletionNotMixed(t *testing.T) {
	w := NewWorkspace([]WSDoc{
		{URI: "file:///sp_comp_a.gx", Src: spCompA, ImportPath: "mod.com/a/thing"},
		{URI: "file:///sp_comp_b.gx", Src: spCompB, ImportPath: "mod.com/b/thing"},
	})
	lines := strings.Split(spCompA, "\n")
	col := strings.Index(lines[8], "t.") + 2
	items := w.Completion("file:///sp_comp_a.gx", 8, col)
	names := map[string]bool{}
	for _, it := range items {
		names[it.Name] = true
	}
	if !names["OnlyA"] {
		t.Fatalf("本包补全应含 OnlyA，得到 %+v", items)
	}
	if names["OnlyB"] {
		t.Fatalf("本包补全不应含同名包的 OnlyB，得到 %+v", items)
	}
}

// spImplA/B：两个同名包各自定义 Worker 接口，验证 implementation 不串包。
const spImplA = "package thing\n\npub type Worker interface {\n    pub work()\n}\n\npub type Impl int\npub func (i Impl) work() {}\n"
const spImplB = "package thing\n\npub type Worker interface {\n    pub work()\n}\n\npub type Other int\npub func (o Other) work() {}\n"

// TestSamePkgImplementationsNotMixed 从 a/thing 的 Worker 接口查实现，
// 各实现应跳到各自正确来源（本包 Impl → sp_impl_a.gx，同名包 Other → sp_impl_b.gx），
// typeKey 身份不串。注意 implementation 语义本就跨包，不应排除 Other，只校验 URI 不串。
func TestSamePkgImplementationsNotMixed(t *testing.T) {
	w := NewWorkspace([]WSDoc{
		{URI: "file:///sp_impl_a.gx", Src: spImplA, ImportPath: "mod.com/a/thing"},
		{URI: "file:///sp_impl_b.gx", Src: spImplB, ImportPath: "mod.com/b/thing"},
	})
	line := strings.Split(spImplA, "\n")[2] // "pub type Worker interface {"
	impls := w.Implementations("file:///sp_impl_a.gx", 2, strings.Index(line, "Worker"))
	uriByName := map[string]string{}
	for _, d := range impls {
		uriByName[d.Name] = d.Loc.URI
	}
	if uriByName["Impl"] != "file:///sp_impl_a.gx" {
		t.Fatalf("Impl 应跳 sp_impl_a.gx，得到 %q（全部 %v）", uriByName["Impl"], uriByName)
	}
	if uriByName["Other"] != "file:///sp_impl_b.gx" {
		t.Fatalf("Other 应跳 sp_impl_b.gx，得到 %q（全部 %v）", uriByName["Other"], uriByName)
	}
}

// TestSamePkgHoverShowsShortPkg 传 ImportPath 时方法 hover 显示包名末段而非完整路径。
func TestSamePkgHoverShowsShortPkg(t *testing.T) {
	srcApp := tlConsumer("app", "t.DoWork()")
	w := NewWorkspace([]WSDoc{
		{URI: "file:///sp_hover_foo.gx", Src: tlProducer, ImportPath: "mod.com/foo"},
		{URI: "file:///sp_hover_app.gx", Src: srcApp},
	})
	line := strings.Split(srcApp, "\n")[6] // "    t.DoWork()"
	h := w.Hover("file:///sp_hover_app.gx", 6, strings.Index(line, "DoWork"))
	if h == nil || !strings.Contains(h.TypeText, "foo.Thing") {
		t.Fatalf("hover 应显示包名末段 foo.Thing，得到 %+v", h)
	}
	if strings.Contains(h.TypeText, "mod.com/foo") {
		t.Fatalf("hover 不应显示完整路径，得到 %+v", h)
	}
}
