package main

// 缺陷报告 GOX-1..8 的回归测试。每个测试对应报告中的一个编号，
// 用真实 cmdBuild / helper 验证行为；不改动的既有测试保持原样。

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// captureStderr 临时把 os.Stderr 重定向到管道，返回其间打印的文本。
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	fn()
	w.Close()
	os.Stderr = old
	b, _ := io.ReadAll(r)
	r.Close()
	return string(b)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

// GOX-1：build 失败时输出 parse 诊断（含行列号与 parse 码）、分层措辞。
func TestBuildInvalidGoPrintsDiagnostics(t *testing.T) {
	dir := t.TempDir()
	// 签名截断：go/parser 会给出多条 parse 错误。
	src := `package main
type Point struct { X int }
func eq(a, b Point) bool { return a.X == b.X && a.X ==
func main() { println(eq(Point{}, Point{})) }
`
	gx := filepath.Join(dir, "bad.gx")
	out := filepath.Join(dir, "bad.go")
	writeFile(t, gx, src)

	var buildErr error
	stderr := captureStderr(t, func() {
		buildErr = cmdBuild([]string{gx, "-o", out})
	})
	if buildErr == nil {
		t.Fatal("期望 build 失败，实际成功")
	}
	if !strings.Contains(stderr, "parse") {
		t.Fatalf("GOX-1: 期望输出 parse 诊断，实际 stderr:\n%s", stderr)
	}
	if !strings.Contains(stderr, "阶段") {
		t.Fatalf("GOX-7: 期望分层阶段信息，实际 stderr:\n%s", stderr)
	}
	if !strings.Contains(stderr, "gox check") {
		t.Fatalf("GOX-7: 期望提示 gox check，实际 stderr:\n%s", stderr)
	}
	if !strings.Contains(buildErr.Error(), "产物未写出") {
		t.Fatalf("GOX-7: 错误信息应说明产物未写出，实际: %v", buildErr)
	}
}

// GOX-2：转译失败后旧产物必须失效（删除）。
func TestBuildFailureInvalidatesStaleArtifact(t *testing.T) {
	dir := t.TempDir()
	gx := filepath.Join(dir, "syn.gx")
	out := filepath.Join(dir, "old.go")
	// 先写一份"旧产物"
	writeFile(t, out, "package main\n// stale\nfunc main(){}\n")
	if _, err := os.Stat(out); err != nil {
		t.Fatal(err)
	}
	writeFile(t, gx, "package main\nfunc bad( {\n")
	_ = captureStderr(t, func() {
		if err := cmdBuild([]string{gx, "-o", out}); err == nil {
			t.Fatal("期望 build 失败")
		}
	})
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("GOX-2: 失败后旧产物应被删除，实际 stat err=%v", err)
	}
}

// GOX-6：-o 指定的嵌套父目录自动创建。
func TestBuildCreatesNestedOutputDir(t *testing.T) {
	dir := t.TempDir()
	gx := filepath.Join(dir, "ok.gx")
	writeFile(t, gx, "package main\nfunc main() { println(1) }\n")
	out := filepath.Join(dir, "gen", "sub", "out.go")
	if err := cmdBuild([]string{gx, "-o", out}); err != nil {
		t.Fatalf("GOX-6: 期望自动创建父目录并成功，实际: %v", err)
	}
	if _, err := os.Stat(out); err != nil {
		t.Fatalf("GOX-6: 产物未写出: %v", err)
	}
}

// GOX-4：-root 与 -o 同时出现时拒绝。
func TestBuildRootWithOutRejected(t *testing.T) {
	dir := t.TempDir()
	gx := filepath.Join(dir, "main.gx")
	writeFile(t, gx, "package main\nfunc main() {}\n")
	writeFile(t, filepath.Join(dir, "go.mod"), "module demo\n\ngo 1.27\n")
	err := cmdBuild([]string{gx, "-o", filepath.Join(dir, "elsewhere.go"), "-root", dir})
	if err == nil || !strings.Contains(err.Error(), "不支持 -o") {
		t.Fatalf("GOX-4: 期望拒绝 -root + -o，实际: %v", err)
	}
}

// GOX-3：parseGoMod 解析 require / replace，并把相对目标转绝对路径。
func TestParseGoModReplaceAbsolute(t *testing.T) {
	dir := t.TempDir()
	modContent := `module demo

go 1.27

require (
	github.com/x/core v0.1.0
	github.com/x/web v0.0.0
)

replace github.com/x/core => ../repos/core
replace github.com/x/web => /abs/web
`
	modPath := filepath.Join(dir, "go.mod")
	writeFile(t, modPath, modContent)
	info := parseGoMod(modPath)
	if info.module != "demo" {
		t.Fatalf("module 应为 demo, 实际 %q", info.module)
	}
	core, ok := info.replaces["github.com/x/core"]
	if !ok {
		t.Fatal("缺少 core replace")
	}
	if !filepath.IsAbs(core) || !strings.HasSuffix(filepath.ToSlash(core), "/repos/core") {
		t.Fatalf("相对 replace 应转绝对路径, 实际 %q", core)
	}
	if info.replaces["github.com/x/web"] != "/abs/web" {
		t.Fatalf("绝对 replace 应原样保留, 实际 %q", info.replaces["github.com/x/web"])
	}
	if len(info.requires) != 2 {
		t.Fatalf("应解析 2 条 require, 实际 %d: %v", len(info.requires), info.requires)
	}
}

// findGoMod 就近向上查找 go.mod。
func TestFindGoModWalksUp(t *testing.T) {
	dir := t.TempDir()
	modPath := filepath.Join(dir, "go.mod")
	writeFile(t, modPath, "module demo\n\ngo 1.27\n")
	sub := filepath.Join(dir, "a", "b")
	if err := os.MkdirAll(sub, 0755); err != nil {
		t.Fatal(err)
	}
	if got := findGoMod(sub); got != modPath {
		t.Fatalf("findGoMod 应向上找到 %q, 实际 %q", modPath, got)
	}
}

// atomicWrite 成功后产物完整，且不残留临时文件。
func TestAtomicWrite(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "sub", "out.go")
	if err := atomicWrite(out, []byte("package main\n")); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(out)
	if err != nil || string(b) != "package main\n" {
		t.Fatalf("产物内容不符: %q err=%v", b, err)
	}
	ents, _ := os.ReadDir(filepath.Dir(out))
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("残留临时文件: %s", e.Name())
		}
	}
}

// GOX-3 端到端：项目 go.mod 用 replace 指向本地依赖，build -check 应通过，
// 不再误报「no required module provides package」。
func TestBuildCheckRespectsGoModReplace(t *testing.T) {
	if testing.Short() {
		t.Skip("真实 go build 较慢")
	}
	base := t.TempDir()
	// 本地依赖模块 example.com/dep，提供包 greet。
	depDir := filepath.Join(base, "dep")
	if err := os.MkdirAll(depDir, 0755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(depDir, "go.mod"), "module example.com/dep\n\ngo 1.27\n")
	writeFile(t, filepath.Join(depDir, "greet.go"), "package greet\n\nfunc Hello() string { return \"hi\" }\n")
	// 项目：go.mod replace 指向 ../dep，源码 import 它。
	projDir := filepath.Join(base, "app")
	if err := os.MkdirAll(projDir, 0755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(projDir, "go.mod"), "module example.com/app\n\ngo 1.27\n\nrequire example.com/dep v0.0.0\n\nreplace example.com/dep => ../dep\n")
	gx := filepath.Join(projDir, "main.gx")
	writeFile(t, gx, `package main

import greet "example.com/dep"

func main() { println(greet.Hello()) }
`)
	out := filepath.Join(projDir, "out.go")
	if err := cmdBuild([]string{gx, "-o", out, "-check"}); err != nil {
		t.Fatalf("GOX-3: 带本地 replace 的项目 -check 应通过，实际: %v", err)
	}
	if _, err := os.Stat(out); err != nil {
		t.Fatalf("检查通过后产物应在: %v", err)
	}
}

// GOX-5：-check 检查失败时不打印「已生成」，且产物失效（语义不再自相矛盾）。
func TestBuildCheckFailureNoSuccessMessage(t *testing.T) {
	if testing.Short() {
		t.Skip("真实 go build 较慢")
	}
	dir := t.TempDir()
	gx := filepath.Join(dir, "main.gx")
	// 语法合法但类型错误：undefinedName 未定义，gate（仅语法）放行，go build 拒绝。
	writeFile(t, gx, "package main\nfunc main() { println(undefinedName) }\n")
	out := filepath.Join(dir, "out.go")

	var stdoutBuf strings.Builder
	// 捕获 stdout：cmdBuild 成功语气用 fmt.Printf 打到 stdout。
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	var buildErr error
	stderr := captureStderr(t, func() {
		buildErr = cmdBuild([]string{gx, "-o", out, "-check"})
	})
	w.Close()
	os.Stdout = old
	b, _ := io.ReadAll(r)
	r.Close()
	stdoutBuf.Write(b)

	if buildErr == nil {
		t.Fatal("期望 -check 失败")
	}
	if strings.Contains(stdoutBuf.String(), "已生成") {
		t.Fatalf("GOX-5: 检查失败时不应打印「已生成」，实际 stdout:\n%s", stdoutBuf.String())
	}
	if !strings.Contains(stderr, "编译检查") {
		t.Fatalf("GOX-5: 应输出编译检查失败诊断，实际 stderr:\n%s", stderr)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("GOX-5/2: 检查失败后产物应失效，实际 stat err=%v", err)
	}
}
