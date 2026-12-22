package main

// dist_failure_test.go — dist 构建失败时不得破坏上一次的有效产物。
// 审查 P1/P2：f8543ea 把 os.RemoveAll(out) 提前到项目扫描之前，
// 虽然解决了 out 子树 .gx 被误扫入的问题，但任一后续失败（语义检查、
// 编译错误、模块加载失败）都会让上次成功构建的有效产物一起丢失。

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// TestDistFailurePreservesPriorOutput 验证：上次 dist 产物存在时，
// 本次因编译错误失败，旧产物必须原样保留。
func TestDistFailurePreservesPriorOutput(t *testing.T) {
	root := buildDistFixture(t)
	out := filepath.Join(t.TempDir(), "dist")

	// 第一次：正常构建，建立有效产物。
	var stdout, stderr bytes.Buffer
	if err := runDist(&distFlags{root: root, out: out, module: "github.com/robertpanvip/gox-core", prefer: "gx"}, &stdout, &stderr); err != nil {
		t.Fatalf("首次 runDist: %v\nstderr: %s", err, stderr.String())
	}
	viewGo := filepath.Join(out, "ui", "view.go")
	before, err := os.ReadFile(viewGo)
	if err != nil {
		t.Fatalf("首次构建缺少产物: %v", err)
	}

	// 第二次：注入一个有 package 声明但语法错误的 .gx，使 proj.Build 失败。
	writeFile(t, filepath.Join(root, "ui", "broken.gx"), `package ui
func broken( {
`)

	stdout.Reset()
	stderr.Reset()
	err = runDist(&distFlags{root: root, out: out, module: "github.com/robertpanvip/gox-core", prefer: "gx"}, &stdout, &stderr)
	if err == nil {
		t.Fatal("第二次 runDist 应因编译错误失败，但成功了")
	}

	// 旧产物必须仍在，且内容未变。
	after, rerr := os.ReadFile(viewGo)
	if rerr != nil {
		t.Fatalf("构建失败后旧产物丢失：%v\nstdout: %s\nstderr: %s", rerr, stdout.String(), stderr.String())
	}
	if !bytes.Equal(before, after) {
		t.Errorf("构建失败后旧产物被改写")
	}
}
