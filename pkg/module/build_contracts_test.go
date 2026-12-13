// build_contracts_test.go —— P1-A 回归护栏：项目模式下 import 本地 GX 依赖包的
// 组件命中对方的强类型 Props 契约（单文件 CLI 已有 cmdBuild 覆盖）。
package module

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFileT(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestProjectBuildMergesDependencyContracts 主包 import 依赖包组件，Project.Build
// 产物应生成 wid.Card(wid.CardProps{...})（P1-A 前会退化为 scene.Props）。
func TestProjectBuildMergesDependencyContracts(t *testing.T) {
	root := t.TempDir()
	writeFileT(t, filepath.Join(root, "widgets", "card.gx"), `package widgets

type CardProps struct {
	sig title string
}

pub func Card(p CardProps) {
	<div class="card">{p.title}</div>
}
`)
	writeFileT(t, filepath.Join(root, "main.gx"), `package main

import wid "example.com/proj/widgets"

func main() {
	<wid.card title="hello"/>
}
`)
	proj, err := LoadProject(root, "example.com/proj", PreferGX)
	if err != nil {
		t.Fatalf("load project: %v", err)
	}
	files, err := proj.Build(filepath.Join(root, "main.gx"))
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	var mainSrc string
	for _, cf := range files {
		if cf.Package == "example.com/proj" {
			mainSrc = cf.GoSource
		}
	}
	if mainSrc == "" {
		t.Fatal("main package not built")
	}
	if !strings.Contains(mainSrc, "wid.Card(wid.CardProps{") {
		t.Errorf("dependency comp contract not applied in project build:\n%s", mainSrc)
	}
	if strings.Contains(mainSrc, "scene.Props") {
		t.Errorf("comp degraded to scene.Props (contract missing):\n%s", mainSrc)
	}
}

// TestProjectBuildSameNamedDepComps 两个依赖包导出同名组件时各自命中（P0-B 键语义在项目链生效）。
func TestProjectBuildSameNamedDepComps(t *testing.T) {
	root := t.TempDir()
	writeFileT(t, filepath.Join(root, "a", "card.gx"), `package a

type CardProps struct {
	title string
}

pub func Card(p CardProps) {
	<div/>
}
`)
	writeFileT(t, filepath.Join(root, "b", "card.gx"), `package b

type CardProps struct {
	name string
}

pub func Card(p CardProps) {
	<div/>
}
`)
	writeFileT(t, filepath.Join(root, "main.gx"), `package main

import a "example.com/proj/a"
import b "example.com/proj/b"

func main() {
	<a.card title="A"/>
	<b.card name="B"/>
}
`)
	proj, err := LoadProject(root, "example.com/proj", PreferGX)
	if err != nil {
		t.Fatalf("load project: %v", err)
	}
	files, err := proj.Build(filepath.Join(root, "main.gx"))
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	for _, cf := range files {
		if cf.Package != "example.com/proj" {
			continue
		}
		if !strings.Contains(cf.GoSource, "a.Card(a.CardProps{") {
			t.Errorf("a.card did not hit a.CardProps:\n%s", cf.GoSource)
		}
		if !strings.Contains(cf.GoSource, "b.Card(b.CardProps{") {
			t.Errorf("b.card did not hit b.CardProps:\n%s", cf.GoSource)
		}
		return
	}
	t.Fatal("main package not built")
}
