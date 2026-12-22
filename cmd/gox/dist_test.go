package main

// gox dist 回归测试：源码+产物整体外迁，保持手写 .go 与产物的同包互引。

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/module"
)

// buildDistFixture 搭一个最小 GX 项目：
//
//	root/go.mod              module example.com/distproj + 相对 replace
//	root/ui/view.gx          GX 源码，定义 editorState
//	root/ui/compat.go        手写 Go，反向引用 editorState（同包互引）
//	root/ui/view_test.go     测试文件（不应被镜像）
func buildDistFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "ui"), 0755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "go.mod"), `module example.com/distproj

go 1.27

require github.com/robertpanvip/gox-core v0.0.0

replace github.com/robertpanvip/gox-core => ../gox-core
`)
	writeFile(t, filepath.Join(root, "ui", "view.gx"), `package ui

import scene "github.com/robertpanvip/gox-core/runtime/scene"

var editorState = 1

pub func View() *scene.Instance { return <div>{editorState}</div> }
`)
	writeFile(t, filepath.Join(root, "ui", "compat.go"), `package ui

func EditorStateValue() int { return editorState }
`)
	writeFile(t, filepath.Join(root, "ui", "view_test.go"), `package ui

import "testing"

func TestView(t *testing.T) {}
`)
	return root
}

// TestDistMigratesSourceAndArtifacts 验证：产物外迁到 out，手写依赖一起镜像，
// 源码树不留产物，_test.go 不镜像，go.mod 相对 replace 改写为相对 out 的路径。
func TestDistMigratesSourceAndArtifacts(t *testing.T) {
	root := buildDistFixture(t)
	out := filepath.Join(t.TempDir(), "dist")
	var stdout, stderr bytes.Buffer
	if err := runDist(&distFlags{root: root, out: out, module: "github.com/robertpanvip/gox-core", prefer: "gx"}, &stdout, &stderr); err != nil {
		t.Fatalf("runDist: %v\nstderr: %s", err, stderr.String())
	}

	// 1) 产物在 out 里，不在源码树里。
	if !fileExists(filepath.Join(out, "ui", "view.go")) {
		t.Errorf("out 缺少编译产物 ui/view.go\nstdout: %s", stdout.String())
	}
	if fileExists(filepath.Join(root, "ui", "view.go")) {
		t.Error("源码树出现了转译产物 ui/view.go（产物应外迁）")
	}
	// 2) 手写 .go 依赖被镜像到 out 同目录。
	compat, err := os.ReadFile(filepath.Join(out, "ui", "compat.go"))
	if err != nil {
		t.Fatalf("out 缺少手写依赖 ui/compat.go: %v", err)
	}
	if !strings.Contains(string(compat), "return editorState") {
		t.Errorf("镜像的手写依赖内容不对: %s", compat)
	}
	// 3) _test.go 不镜像。
	if fileExists(filepath.Join(out, "ui", "view_test.go")) {
		t.Error("_test.go 不应被镜像到 out")
	}
	// 4) go.mod 被复制，相对 replace 改为相对 out 的路径。
	mod, err := os.ReadFile(filepath.Join(out, "go.mod"))
	if err != nil {
		t.Fatalf("out 缺少 go.mod: %v", err)
	}
	if !strings.Contains(string(mod), "module example.com/distproj") {
		t.Errorf("go.mod module 行丢失: %s", mod)
	}
	if strings.Contains(string(mod), "=> ../gox-core") {
		t.Errorf("go.mod 相对 replace 未改写: %s", mod)
	}
	if !strings.Contains(string(mod), "gox-core") {
		t.Errorf("go.mod replace 目标丢失: %s", mod)
	}
}

// TestDistRejectsDangerousOut 验证 out 不能等于源码根或是其祖先。
func TestDistRejectsDangerousOut(t *testing.T) {
	root := buildDistFixture(t)
	for _, out := range []string{root, filepath.Dir(root)} {
		var stdout, stderr bytes.Buffer
		err := runDist(&distFlags{root: root, out: out, module: "github.com/robertpanvip/gox-core", prefer: "gx"}, &stdout, &stderr)
		if err == nil {
			t.Errorf("out=%s 应被拒绝，但成功了", out)
		}
	}
	// 确认危险 out 校验没删掉源码。
	if !fileExists(filepath.Join(root, "ui", "view.gx")) {
		t.Error("危险 out 校验意外删除了源码")
	}
}

// TestDistRebuildsOut 验证 out 已存在时先清空重建，不残留上次的文件。
func TestDistRebuildsOut(t *testing.T) {
	root := buildDistFixture(t)
	out := filepath.Join(t.TempDir(), "dist")
	if err := os.MkdirAll(out, 0755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(out, "stale.go"), "package stale\n")
	var stdout, stderr bytes.Buffer
	if err := runDist(&distFlags{root: root, out: out, module: "github.com/robertpanvip/gox-core", prefer: "gx"}, &stdout, &stderr); err != nil {
		t.Fatalf("runDist: %v\nstderr: %s", err, stderr.String())
	}
	if fileExists(filepath.Join(out, "stale.go")) {
		t.Error("out 重建后仍残留旧文件 stale.go")
	}
	if !fileExists(filepath.Join(out, "ui", "view.go")) {
		t.Error("out 重建后缺少新产物")
	}
}

// TestDistIgnoresStaleGxInOut 验证 out 子树里残留的 .gx 不会被当成源码。
// out 常是 root 的子目录（如项目根的 gxdist/），上次 dist 后若往 out 里放过
// .gx（测试资源/旧残留），载入项目时必须排除，否则产物翻倍、编译出缺手写
// .go 的孤儿包。修复方式是把清空 out 提前到项目扫描之前。
func TestDistIgnoresStaleGxInOut(t *testing.T) {
	root := buildDistFixture(t)
	out := filepath.Join(root, "gxdist")
	if err := os.MkdirAll(filepath.Join(out, "ui"), 0755); err != nil {
		t.Fatal(err)
	}
	// 模拟上次 dist 后残留的 .gx（若被扫描，会产生第二个 view.go 产物）。
	writeFile(t, filepath.Join(out, "ui", "stale.gx"), `package ui
var stale = 1
`)
	var stdout, stderr bytes.Buffer
	if err := runDist(&distFlags{root: root, out: out, module: "github.com/robertpanvip/gox-core", prefer: "gx"}, &stdout, &stderr); err != nil {
		t.Fatalf("runDist: %v\nstderr: %s", err, stderr.String())
	}
	if fileExists(filepath.Join(out, "ui", "stale.go")) {
		t.Error("out 子树残留的 .gx 被当成源码转译，产物应只包含真实源码")
	}
	if !fileExists(filepath.Join(out, "ui", "view.go")) {
		t.Error("缺少真实源码的转译产物 view.go")
	}
	// 产物数提示必须是 1（真实源码），不是 2（含残留）。
	if !strings.Contains(stdout.String(), "1 个 .gx 产物") {
		t.Errorf("产物数应为 1，stdout: %s", stdout.String())
	}
}

// TestRewriteGoModForDist 直接验证 replace 改写（单行相对路径 + 块内 + 注释保留）。
func TestRewriteGoModForDist(t *testing.T) {
	src := t.TempDir()
	out := filepath.Join(src, "dist")
	modPath := filepath.Join(src, "go.mod")
	writeFile(t, modPath, `module example.com/x

go 1.27

require (
	a.com/b v1.0.0
)

replace a.com/b => ../b // 本地依赖

replace (
	c.com/d => ../d
	e.com/f v1.2.3 => github.com/e/f v1.2.3
)
`)
	got, err := rewriteGoModForDist(modPath, out)
	if err != nil {
		t.Fatal(err)
	}
	s := string(got)
	// ../b 相对 src → 相对 out(src/dist) 应是 ../../b。
	if !strings.Contains(s, "=> ../../b") {
		t.Errorf("单行相对 replace 未改写为 ../../b:\n%s", s)
	}
	if !strings.Contains(s, "// 本地依赖") {
		t.Errorf("行尾注释丢失:\n%s", s)
	}
	if !strings.Contains(s, "=> ../../d") {
		t.Errorf("块内相对 replace 未改写:\n%s", s)
	}
	// 绝对/module 目标不应被改写成相对路径。
	if !strings.Contains(s, "e.com/f v1.2.3 => github.com/e/f v1.2.3") {
		t.Errorf("module 形式 replace 被误改:\n%s", s)
	}
	// require 块原样保留。
	if !strings.Contains(s, "a.com/b v1.0.0") {
		t.Errorf("require 行丢失:\n%s", s)
	}
}

// TestDistCheckFlag 验证 -check 注入到 flags 解析。
func TestDistCheckFlag(t *testing.T) {
	f, err := parseDistFlags([]string{"-out", "dist", "-check", "-prefer", "go"})
	if err != nil {
		t.Fatal(err)
	}
	if !f.check || f.out != "dist" || f.prefer != "go" {
		t.Errorf("flags 解析错误: %+v", f)
	}
}

// TestDistSkipsPackageLessSamples 验证：真实项目常带 samples/ 等目录下的 GX
// 展示片段（无 package 声明）。dist 应跳过它们——既不因 "无法识别 package 声明"
// 阻断整个项目，也不把它们当入口/产物。源码树里正常 .gx 仍被编译。
func TestDistSkipsPackageLessSamples(t *testing.T) {
	root := buildDistFixture(t)
	// 加一个无 package 声明的示例片段，路径排序上排在 view.gx 之前，
	// 确保入口选择也避开它。
	if err := os.MkdirAll(filepath.Join(root, "ui", "samples"), 0755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "ui", "samples", "00_demo.gx"), `// 展示片段，无 package 声明
sig name = "GX"
func view() *scene.Instance { return <div>{name}</div> }
`)

	out := filepath.Join(t.TempDir(), "dist")
	var stdout, stderr bytes.Buffer
	if err := runDist(&distFlags{root: root, out: out, module: "github.com/robertpanvip/gox-core", prefer: "gx"}, &stdout, &stderr); err != nil {
		t.Fatalf("runDist 被示例素材阻断: %v\nstderr: %s", err, stderr.String())
	}
	// 正常源码产物存在。
	if !fileExists(filepath.Join(out, "ui", "view.go")) {
		t.Errorf("out 缺少正常产物 ui/view.go：\nstdout: %s", stdout.String())
	}
	// 示例素材不应被编译成产物。
	if fileExists(filepath.Join(out, "ui", "samples", "00_demo.go")) {
		t.Error("无 package 的示例素材被误编译为产物")
	}
}

// TestLoadProjectStrictStillRejectsPackageLess 守护严格版 LoadProject 行为不变：
// 项目级 build/check/run 仍对无 package 的 .gx 报错，只有 dist 的宽松版跳过。
func TestLoadProjectStrictStillRejectsPackageLess(t *testing.T) {
	root := buildDistFixture(t)
	writeFile(t, filepath.Join(root, "ui", "bad.gx"), `// 无 package
func view() {}
`)
	_, err := module.LoadProject(root, "example.com/distproj", module.PreferGX)
	if err == nil {
		t.Fatal("严格版 LoadProject 应对无 package 的 .gx 报错")
	}
	if !strings.Contains(err.Error(), "无法识别 package 声明") {
		t.Errorf("错误信息不符: %v", err)
	}
	// 宽松版不报错。
	if _, err := module.LoadProjectLenient(root, "example.com/distproj", module.PreferGX); err != nil {
		t.Errorf("宽松版应跳过无 package 的 .gx，却报错: %v", err)
	}
}
