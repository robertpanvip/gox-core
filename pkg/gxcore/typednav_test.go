package gxcore

import (
	"strings"
	"testing"
)

// TypeDefinition / Implementation 收敛到 gxcore 的守门（docs/24 §10.15）。

// tdConsumer: 变量 t 带 f.Thing 类型标注，随后 t.DoWork() 调用。
const tdConsumer = "package app\n\nimport f \"mod.com/foo\"\n\nfunc run() {\n    var t f.Thing\n    t.DoWork()\n}\n"

// TestTypeDefinitionVarAnnotation 光标在变量 t（类型标注 f.Thing）→ 跳 Thing 类型声明。
func TestTypeDefinitionVarAnnotation(t *testing.T) {
	w := NewWorkspace([]WSDoc{
		{URI: "file:///td_foo.gx", Src: tlProducer},
		{URI: "file:///td_app.gx", Src: tdConsumer},
	})
	line := strings.Split(tdConsumer, "\n")[5] // "    var t f.Thing"
	col := strings.Index(line, "t f.Thing")     // 变量 t
	def := w.TypeDefinition("file:///td_app.gx", 5, col)
	if def == nil || def.Name != "Thing" || def.Loc.URI != "file:///td_foo.gx" {
		t.Fatalf("变量 TypeDefinition = %+v, want foo.gx Thing", def)
	}
	if def.Role != RoleType {
		t.Fatalf("role = %d, want RoleType", def.Role)
	}
}

// TestTypeDefinitionTypeRef 光标在类型引用 f.Thing 上 → 跳 Thing 声明。
func TestTypeDefinitionTypeRef(t *testing.T) {
	w := NewWorkspace([]WSDoc{
		{URI: "file:///td_foo.gx", Src: tlProducer},
		{URI: "file:///td_app.gx", Src: tdConsumer},
	})
	line := strings.Split(tdConsumer, "\n")[5]
	col := strings.Index(line, "f.Thing") + 2 // 落在 Thing
	def := w.TypeDefinition("file:///td_app.gx", 5, col)
	if def == nil || def.Name != "Thing" || def.Loc.URI != "file:///td_foo.gx" {
		t.Fatalf("类型引用 TypeDefinition = %+v, want foo.gx Thing", def)
	}
}

// TestTypeDefinitionFuncResult 光标在 t := makeThing() 的 t → 沿返回类型 f.Thing 跳声明。
func TestTypeDefinitionFuncResult(t *testing.T) {
	src := "package app\n\nimport f \"mod.com/foo\"\n\nfunc makeThing() f.Thing { return 1 }\n\nfunc run() {\n    t := makeThing()\n    t.DoWork()\n}\n"
	w := NewWorkspace([]WSDoc{
		{URI: "file:///td_foo.gx", Src: tlProducer},
		{URI: "file:///td_app.gx", Src: src},
	})
	line := strings.Split(src, "\n")[7] // "    t := makeThing()"
	def := w.TypeDefinition("file:///td_app.gx", 7, strings.Index(line, "t :="))
	if def == nil || def.Name != "Thing" || def.Loc.URI != "file:///td_foo.gx" {
		t.Fatalf("函数返回值 TypeDefinition = %+v, want foo.gx Thing", def)
	}
}

// TestTypeDefinitionStdReturnsNil std/universe 类型（无本地声明）返回 nil，供回退。
func TestTypeDefinitionStdReturnsNil(t *testing.T) {
	src := "package app\n\nfunc run() {\n    var n int\n    _ = n\n}\n"
	w := NewWorkspace([]WSDoc{{URI: "file:///td_app.gx", Src: src}})
	line := strings.Split(src, "\n")[3] // "    var n int"
	if def := w.TypeDefinition("file:///td_app.gx", 3, strings.Index(line, "n int")); def != nil {
		t.Fatalf("universe 类型应返回 nil 回退，得到 %+v", def)
	}
}

// implSrc: foo 包定义 Worker 接口 + 两个实现；app 包引用接口。
const implFoo = "package foo\n\npub type Worker interface {\n    pub work()\n}\n\npub type A int\npub func (a A) work() {}\n\npub type B int\npub func (b B) work() {}\n\npub type C int\n"

// TestImplementationsFromTypeName 光标在接口类型名 Worker → 返回 A、B 两个实现。
func TestImplementationsFromTypeName(t *testing.T) {
	w := NewWorkspace([]WSDoc{{URI: "file:///impl_foo.gx", Src: implFoo}})
	line := strings.Split(implFoo, "\n")[2] // "pub type Worker interface {"
	impls := w.Implementations("file:///impl_foo.gx", 2, strings.Index(line, "Worker"))
	names := map[string]bool{}
	for _, d := range impls {
		names[d.Name] = true
	}
	if !names["A"] || !names["B"] || names["C"] {
		t.Fatalf("实现集合 = %v, want {A,B} 不含 C", names)
	}
}

// TestImplementationsFromMethod 光标在接口方法 work() → 同样返回 A、B。
func TestImplementationsFromMethod(t *testing.T) {
	w := NewWorkspace([]WSDoc{{URI: "file:///impl_foo.gx", Src: implFoo}})
	line := strings.Split(implFoo, "\n")[3] // "    pub work()"
	impls := w.Implementations("file:///impl_foo.gx", 3, strings.Index(line, "work"))
	names := map[string]bool{}
	for _, d := range impls {
		names[d.Name] = true
	}
	if !names["A"] || !names["B"] {
		t.Fatalf("从接口方法查实现 = %v, want {A,B}", names)
	}
}

// TestImplementationsNonInterface 光标在普通类型 A → 返回空。
func TestImplementationsNonInterface(t *testing.T) {
	w := NewWorkspace([]WSDoc{{URI: "file:///impl_foo.gx", Src: implFoo}})
	line := strings.Split(implFoo, "\n")[6] // "pub type A int"
	if impls := w.Implementations("file:///impl_foo.gx", 6, strings.Index(line, "A int")); len(impls) != 0 {
		t.Fatalf("非接口类型实现查询应为空，得到 %+v", impls)
	}
}
