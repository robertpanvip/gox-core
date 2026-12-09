package gxcore

import (
	"strings"
	"testing"
)

// §10.16：别名展开 + 链式 receiver 的守门测试。

// aliasFoo 定义 Thing + DoWork；app 用别名 MyThing = f.Thing。
const aliasFoo = "package foo\n\npub type Thing int\n\npub func (t Thing) DoWork() {}\n"

// TestAliasTypeDefinition 光标在别名变量 a（type MyThing = f.Thing）→ 展开跳 Thing。
func TestAliasTypeDefinition(t *testing.T) {
	srcApp := "package app\n\nimport f \"mod.com/foo\"\n\ntype MyThing = f.Thing\n\nfunc run() {\n    var a MyThing\n    a.DoWork()\n}\n"
	w := NewWorkspace([]WSDoc{
		{URI: "file:///alias_foo.gx", Src: aliasFoo},
		{URI: "file:///alias_app.gx", Src: srcApp},
	})
	line := strings.Split(srcApp, "\n")[7] // "    var a MyThing"
	def := w.TypeDefinition("file:///alias_app.gx", 7, strings.Index(line, "a MyThing"))
	if def == nil || def.Name != "Thing" || def.Loc.URI != "file:///alias_foo.gx" {
		t.Fatalf("别名 TypeDefinition = %+v, want foo.gx Thing", def)
	}
}

// TestAliasMethodDefinition 别名变量 a.DoWork() → 方法定义跨包跳到 Thing.DoWork。
func TestAliasMethodDefinition(t *testing.T) {
	srcApp := "package app\n\nimport f \"mod.com/foo\"\n\ntype MyThing = f.Thing\n\nfunc run() {\n    var a MyThing\n    a.DoWork()\n}\n"
	w := NewWorkspace([]WSDoc{
		{URI: "file:///alias_foo.gx", Src: aliasFoo},
		{URI: "file:///alias_app.gx", Src: srcApp},
	})
	line := strings.Split(srcApp, "\n")[8] // "    a.DoWork()"
	def := w.Definition("file:///alias_app.gx", 8, strings.Index(line, "DoWork"))
	if def == nil || def.Name != "DoWork" || def.Loc.URI != "file:///alias_foo.gx" {
		t.Fatalf("别名方法 Definition = %+v, want foo.gx DoWork", def)
	}
}

// chainFoo 定义 Thing + DoWork；app 用字段链与调用链。
const chainFoo = "package foo\n\npub type Thing int\n\npub func (t Thing) DoWork() {}\n"

// TestFieldChainMethodDefinition 字段链 b.inner.DoWork() → 方法定义跳 Thing.DoWork。
func TestFieldChainMethodDefinition(t *testing.T) {
	srcApp := "package app\n\nimport f \"mod.com/foo\"\n\ntype Box struct {\n    inner f.Thing\n}\n\nfunc run() {\n    var b Box\n    b.inner.DoWork()\n}\n"
	w := NewWorkspace([]WSDoc{
		{URI: "file:///chain_foo.gx", Src: chainFoo},
		{URI: "file:///chain_app.gx", Src: srcApp},
	})
	line := strings.Split(srcApp, "\n")[10] // "    b.inner.DoWork()"
	def := w.Definition("file:///chain_app.gx", 10, strings.Index(line, "DoWork"))
	if def == nil || def.Name != "DoWork" || def.Loc.URI != "file:///chain_foo.gx" {
		t.Fatalf("字段链方法 Definition = %+v, want foo.gx DoWork", def)
	}
}

// TestCallChainMethodDefinition 调用链 makeThing().DoWork() → 方法定义跳 Thing.DoWork。
func TestCallChainMethodDefinition(t *testing.T) {
	srcApp := "package app\n\nimport f \"mod.com/foo\"\n\nfunc makeThing() f.Thing { return 1 }\n\nfunc run() {\n    makeThing().DoWork()\n}\n"
	w := NewWorkspace([]WSDoc{
		{URI: "file:///chain_foo.gx", Src: chainFoo},
		{URI: "file:///chain_app.gx", Src: srcApp},
	})
	line := strings.Split(srcApp, "\n")[7] // "    makeThing().DoWork()"
	def := w.Definition("file:///chain_app.gx", 7, strings.Index(line, "DoWork"))
	if def == nil || def.Name != "DoWork" || def.Loc.URI != "file:///chain_foo.gx" {
		t.Fatalf("调用链方法 Definition = %+v, want foo.gx DoWork", def)
	}
}

// TestAliasChainNoFalseJump 别名声明与无关类型不应误跳。
func TestAliasChainNoFalseJump(t *testing.T) {
	srcApp := "package app\n\ntype Plain int\n\nfunc run() {\n    var p Plain\n    p.Unknown()\n}\n"
	w := NewWorkspace([]WSDoc{{URI: "file:///alias_no.gx", Src: srcApp}})
	line := strings.Split(srcApp, "\n")[5]
	if def := w.Definition("file:///alias_no.gx", 5, strings.Index(line, "Unknown")); def != nil {
		t.Fatalf("未知方法不应误跳，得到 %+v", def)
	}
}
