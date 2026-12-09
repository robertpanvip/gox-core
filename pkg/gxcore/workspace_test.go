package gxcore

import (
	"strings"
	"testing"
)

const (
	wsSrcA = "package main\n\ntype T int\n\nfunc helper() T { return 1 }\n"
	wsSrcB = "package main\n\nfunc use() T { return helper() }\n"
)

func newTestWorkspace() *Workspace {
	return NewWorkspace([]WSDoc{
		{URI: "file:///a.gx", Src: wsSrcA},
		{URI: "file:///b.gx", Src: wsSrcB},
	})
}

// TestWorkspaceDefinitionCrossFile 对标 gopls：文件 B 调用 helper()，定义却在文件 A。
func TestWorkspaceDefinitionCrossFile(t *testing.T) {
	w := newTestWorkspace()
	// B: "func use() T { return helper() }" 中 helper 的字节列
	helperCol := strings.Index(strings.Split(wsSrcB, "\n")[2], "helper()") + 2
	def := w.Definition("file:///b.gx", 2, helperCol)
	if def == nil {
		t.Fatal("跨文件 Definition 返回 nil，期望跳到 a.gx 的 helper")
	}
	if def.Name != "helper" {
		t.Fatalf("definition name = %q, want helper", def.Name)
	}
	if def.Loc.URI != "file:///a.gx" || def.Loc.Line != 4 {
		t.Fatalf("definition loc = %+v, want a.gx:4", def.Loc)
	}
}

// TestWorkspaceReferencesCrossFile 从 A 的 helper 声明查引用，应含 B 的调用点。
func TestWorkspaceReferencesCrossFile(t *testing.T) {
	w := newTestWorkspace()
	declCol := strings.Index(strings.Split(wsSrcA, "\n")[4], "helper") + 1
	refs := w.References("file:///a.gx", 4, declCol)
	foundB := false
	for _, r := range refs {
		if r.Start.URI == "file:///b.gx" && r.Start.Line == 2 {
			foundB = true
		}
	}
	if !foundB {
		t.Fatalf("跨文件引用应含 b.gx:2，得到 %+v", refs)
	}
}

// TestWorkspaceRenameCrossFile 跨文件 rename：A 声明 + B 引用都应纳入目标。
func TestWorkspaceRenameCrossFile(t *testing.T) {
	w := newTestWorkspace()
	declCol := strings.Index(strings.Split(wsSrcA, "\n")[4], "helper") + 1
	rt := w.RenameTargetAt("file:///a.gx", 4, declCol)
	if rt == nil {
		t.Fatal("跨文件 RenameTarget 返回 nil")
	}
	if rt.Name != "helper" {
		t.Fatalf("rename name = %q, want helper", rt.Name)
	}
	if rt.DeclRange.Start.URI != "file:///a.gx" {
		t.Fatalf("声明应在 a.gx，得到 %+v", rt.DeclRange.Start)
	}
	foundB := false
	for _, r := range rt.RefRanges {
		if r.Start.URI == "file:///b.gx" {
			foundB = true
		}
	}
	if !foundB {
		t.Fatalf("rename 目标应含 b.gx 引用，得到 %+v", rt.RefRanges)
	}
}

// TestWorkspaceShadowing 跨文件包级符号不与文件内局部遮蔽互扰。
func TestWorkspaceShadowing(t *testing.T) {
	srcA := "package main\n\nfunc v() int { return 1 }\n"
	srcB := "package main\n\nfunc w() int { v := 2; return v }\n"
	w := NewWorkspace([]WSDoc{
		{URI: "file:///a.gx", Src: srcA},
		{URI: "file:///b.gx", Src: srcB},
	})
	// 从 a.gx 的顶层 v 声明查引用，不应包含 b.gx 里局部 v := 2 的使用
	declCol := strings.Index(strings.Split(srcA, "\n")[2], "v()") + 1
	refs := w.References("file:///a.gx", 2, declCol)
	for _, r := range refs {
		if r.Start.URI == "file:///b.gx" {
			t.Fatalf("b.gx 的局部 v 不得被牵连，得到 %+v", refs)
		}
	}
}

// TestWorkspaceLocalLineMapping 验证跨文件后局部行号映射正确（声明在 A 的第 4 行）。
func TestWorkspaceLocalLineMapping(t *testing.T) {
	w := newTestWorkspace()
	helperCol := strings.Index(strings.Split(wsSrcB, "\n")[2], "helper()") + 2
	def := w.Definition("file:///b.gx", 2, helperCol)
	if def == nil || def.Loc.Line != 4 {
		t.Fatalf("局部行号应映射回 a.gx:4，得到 %+v", def)
	}
}

// TestWorkspacePackageIsolation 不同 package 的文档不得互相解析。
func TestWorkspacePackageIsolation(t *testing.T) {
	srcA := "package main\n\nfunc helper() int { return 1 }\n"
	srcB := "package foo\n\nfunc use() int { return helper() }\n"
	w := NewWorkspace([]WSDoc{
		{URI: "file:///a.gx", Src: srcA},
		{URI: "file:///b.gx", Src: srcB},
	})
	def := w.Definition("file:///b.gx", 2, strings.Index(strings.Split(srcB, "\n")[2], "helper")+2)
	if def != nil {
		t.Fatalf("跨包符号不应解析，得到 %+v", def)
	}
}
