package main

// dist_atomic_test.go — dist 采用「临时目录 + 原子替换」提交后的边界测试。
// 覆盖两类此前未守护的失败路径：
//  1. -check 阶段（写盘后的 go build）失败：旧产物必须原样保留；
//  2. 成功提交后：临时目录与旧产物备份都不得残留。

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// buildDistCheckFixture 搭一个不依赖外部 module 的最小 GX 项目，令 go build 可离线校验。
// view.gx 产生的产物只引用标准库，手写 .go 同包互引，go.mod 无 require/replace。
func buildDistCheckFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "ui"), 0755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/checkproj\n\ngo 1.27\n")
	writeFile(t, filepath.Join(root, "ui", "view.gx"), `package ui

var editorState = 1

pub func View() int { return editorState }
`)
	writeFile(t, filepath.Join(root, "ui", "compat.go"), `package ui

func EditorStateValue() int { return editorState }
`)
	return root
}

// TestDistCheckFailurePreservesPriorOutput 验证：上次产物存在时，本次 -check 的
// go build 失败（注入类型错误的手写 .go），旧产物必须原样保留、不被新产物覆盖。
func TestDistCheckFailurePreservesPriorOutput(t *testing.T) {
	root := buildDistCheckFixture(t)
	out := filepath.Join(t.TempDir(), "dist")

	// 第一次：正常构建（无 check）建立有效产物。
	var stdout, stderr bytes.Buffer
	if err := runDist(&distFlags{root: root, out: out, module: "github.com/robertpanvip/gox-core", prefer: "gx"}, &stdout, &stderr); err != nil {
		t.Fatalf("首次 runDist: %v\nstderr: %s", err, stderr.String())
	}
	viewGo := filepath.Join(out, "ui", "view.go")
	before, err := os.ReadFile(viewGo)
	if err != nil {
		t.Fatalf("首次构建缺少产物: %v", err)
	}

	// 第二次：注入语法合法但类型错误的手写 .go，使 -check 的 go build 失败。
	writeFile(t, filepath.Join(root, "ui", "broken.go"), "package ui\nfunc broken() { undefinedSymbolXYZ() }\n")

	stdout.Reset()
	stderr.Reset()
	err = runDist(&distFlags{root: root, out: out, module: "github.com/robertpanvip/gox-core", prefer: "gx", check: true}, &stdout, &stderr)
	if err == nil {
		t.Fatal("第二次 runDist(-check) 应因 go build 失败而报错，但成功了\nstdout: " + stdout.String())
	}
	if !strings.Contains(err.Error(), "构建检查失败") {
		t.Errorf("错误类型不符（期望构建检查失败）: %v", err)
	}

	// 旧产物必须仍在且内容未变。
	after, rerr := os.ReadFile(viewGo)
	if rerr != nil {
		t.Fatalf("-check 失败后旧产物丢失: %v\nstdout: %s\nstderr: %s", rerr, stdout.String(), stderr.String())
	}
	if !bytes.Equal(before, after) {
		t.Error("-check 失败后旧产物被改写")
	}
	// broken.go 是手写源码，绝不应出现在旧产物里。
	if fileExists(filepath.Join(out, "ui", "broken.go")) {
		t.Error("-check 失败后新产物已泄漏到 out")
	}
}

// TestDistCheckSuccessCommitsCleanly 验证：-check 通过时产物正常提交，
// 且临时目录 /.gox-dist-old- 备份都不残留。
func TestDistCheckSuccessCommitsCleanly(t *testing.T) {
	root := buildDistCheckFixture(t)
	parent := t.TempDir()
	out := filepath.Join(parent, "dist")

	var stdout, stderr bytes.Buffer
	if err := runDist(&distFlags{root: root, out: out, module: "github.com/robertpanvip/gox-core", prefer: "gx", check: true}, &stdout, &stderr); err != nil {
		t.Fatalf("runDist(-check) 应成功: %v\nstdout: %s\nstderr: %s", err, stdout.String(), stderr.String())
	}
	if !fileExists(filepath.Join(out, "ui", "view.go")) {
		t.Errorf("提交后缺少产物\nstdout: %s", stdout.String())
	}
	// 父目录只应有 out，不应有临时目录或备份残留。
	entries, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".gox-dist-tmp-") || strings.HasPrefix(name, ".gox-dist-old-") {
			t.Errorf("提交后残留临时/备份目录: %s", name)
		}
	}
}
