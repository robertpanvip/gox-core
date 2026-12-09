package gxcore

import (
	"strings"
	"testing"
)

// samepkg_test.go —— 同名包路径末段冲突守门（docs/24 §10.18）。
// 两个 package util（a/util 与 b/util）若不靠 ImportPath 身份区分，会合并进
// 同一 wsGroup：pubDecls 互相覆盖、跨包 selector 跳错、rename 串包。

const (
	samePkgA = "package util\n\npub func Help() {}\n"
	samePkgB = "package util\n\npub func Help() {}\n"
	// 消费方：line0 package,1 空,2 import a,3 import b,4 空,5 func run,
	// 6 au.Help(), 7 bu.Help(), 8 }
	samePkgApp = "package app\n\nimport au \"mod.com/a/util\"\nimport bu \"mod.com/b/util\"\n\nfunc run() {\n    au.Help()\n    bu.Help()\n}\n"
)

func samePkgWorkspace(t *testing.T) *Workspace {
	t.Helper()
	return NewWorkspace([]WSDoc{
		{URI: "file:///a_util.gx", Src: samePkgA, ImportPath: "mod.com/a/util"},
		{URI: "file:///b_util.gx", Src: samePkgB, ImportPath: "mod.com/b/util"},
		{URI: "file:///same_app.gx", Src: samePkgApp},
	})
}

func TestSamePackageGroupsSeparated(t *testing.T) {
	w := samePkgWorkspace(t)
	if len(w.groups) != 3 {
		t.Fatalf("两个同名包 + 消费方应为 3 个 group，得到 %d", len(w.groups))
	}
	if w.groups["mod.com/a/util"] == nil || w.groups["mod.com/b/util"] == nil {
		t.Fatalf("两个 util 应按 ImportPath 分到独立 group: %v", w.groups)
	}
	if w.groupForImportPath("mod.com/a/util") == w.groupForImportPath("mod.com/b/util") {
		t.Fatalf("a/util 与 b/util 不应解析到同一 group")
	}
}

func TestSamePackageDefinition(t *testing.T) {
	w := samePkgWorkspace(t)
	// au.Help() 在 line6，bu.Help() 在 line7。
	l6 := strings.Split(samePkgApp, "\n")[6]
	l7 := strings.Split(samePkgApp, "\n")[7]
	defA := w.Definition("file:///same_app.gx", 6, strings.Index(l6, "Help"))
	defB := w.Definition("file:///same_app.gx", 7, strings.Index(l7, "Help"))
	if defA == nil || defB == nil {
		t.Fatalf("两个 Help 调用都应解析到定义，got A=%+v B=%+v", defA, defB)
	}
	if defA.Loc.URI != "file:///a_util.gx" {
		t.Fatalf("au.Help 应跳 a/util，得到 %s", defA.Loc.URI)
	}
	if defB.Loc.URI != "file:///b_util.gx" {
		t.Fatalf("bu.Help 应跳 b/util，得到 %s", defB.Loc.URI)
	}
}

func TestSamePackageReferencesNotMixed(t *testing.T) {
	w := samePkgWorkspace(t)
	l6 := strings.Split(samePkgApp, "\n")[6]
	// 从 a/util 的 Help 声明查引用，应只含 au.Help，不含 bu.Help。
	refs := w.References("file:///a_util.gx", 2, strings.Index(strings.Split(samePkgA, "\n")[2], "Help"))
	var sawA, sawB bool
	for _, r := range refs {
		if r.Start.URI != "file:///same_app.gx" {
			continue
		}
		if r.Start.Line == 6 && strings.Contains(l6, "au.Help") {
			sawA = true
		}
		if r.Start.Line == 7 {
			sawB = true
		}
	}
	if !sawA {
		t.Fatalf("a/util Help 的引用应含 au.Help(line6)，得到 %+v", refs)
	}
	if sawB {
		t.Fatalf("a/util Help 的引用不应含 bu.Help(line7)，得到 %+v", refs)
	}
}

func TestSamePackageWithoutImportPathCompat(t *testing.T) {
	// 兼容：不传 ImportPath 时仍按 package 声明名分组（旧行为）。
	w := NewWorkspace([]WSDoc{
		{URI: "file:///u1.gx", Src: "package util\n\npub func One() {}\n"},
		{URI: "file:///u2.gx", Src: "package util\n\npub func Two() {}\n"},
	})
	if len(w.groups) != 1 {
		t.Fatalf("未传 ImportPath 的同名包应合并为 1 组，得到 %d", len(w.groups))
	}
}
