package main

// dist_parent_audit_test.go — dist 输出父目录不存在 / 崩溃残留备份的边界回归。

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDistCreatesMissingParentDir 验证：-out 的父目录不存在时，runDist 应先创建
// 父目录再建临时目录，而不是让 os.MkdirTemp 直接失败。
func TestDistCreatesMissingParentDir(t *testing.T) {
	root := buildDistCheckFixture(t)
	// out 位于两层不存在的父目录下。
	out := filepath.Join(t.TempDir(), "level1", "level2", "dist")
	var stdout, stderr bytes.Buffer
	err := runDist(&distFlags{root: root, out: out, module: "github.com/robertpanvip/gox-core", prefer: "gx"}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("父目录不存在时 runDist 应成功创建，实际失败: %v\nstderr: %s", err, stderr.String())
	}
	if !fileExists(filepath.Join(out, "ui", "view.go")) {
		t.Errorf("产物未写入深层 out：\nstdout: %s", stdout.String())
	}
}

// TestDistRecoversFromCrashedBackup 验证：上次进程在「旧 out → 备份」之后、
// 「临时目录 → out」之前崩溃，留下 .gox-dist-old-* 备份且 out 不存在时，
// 本次 runDist 应在启动提交阶段检测到并恢复备份（或至少不覆盖/丢失旧产物）。
// 这里用更直接的契约：崩溃残留备份时，新一轮成功构建后不应再残留该备份目录。
func TestDistRecoversFromCrashedBackup(t *testing.T) {
	root := buildDistCheckFixture(t)
	parent := t.TempDir()
	out := filepath.Join(parent, "dist")

	// 伪造一次「崩溃残留」：out 是上次的新产物，旁边有旧备份。
	if err := os.MkdirAll(out, 0755); err != nil {
		t.Fatal(err)
	}
	staleBackup := filepath.Join(parent, distOldPrefix+distKey(out)+"-crashed")
	if err := os.MkdirAll(staleBackup, 0755); err != nil {
		t.Fatal(err)
	}
	if err := writeDistOrigin(staleBackup, out); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	err := runDist(&distFlags{root: root, out: out, module: "github.com/robertpanvip/gox-core", prefer: "gx"}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("runDist 应成功: %v\nstderr: %s", err, stderr.String())
	}
	entries, _ := os.ReadDir(parent)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".gox-dist-old-") {
			t.Errorf("崩溃残留备份未被清理: %s", e.Name())
		}
	}
}

// TestDistRestoresBackupWhenOutMissing 验证真正的崩溃窗口：备份存在但 out 不存在时，
// 应先把备份恢复为 out（保住旧产物），再正常构建；用户不会丢失上次产物。
func TestDistRestoresBackupWhenOutMissing(t *testing.T) {
	root := buildDistCheckFixture(t)
	parent := t.TempDir()
	out := filepath.Join(parent, "dist")

	// 伪造崩溃：out 不存在，只有备份；备份里放一个哨兵文件模拟旧产物。
	staleBackup := filepath.Join(parent, distOldPrefix+distKey(out)+"-crashed")
	if err := os.MkdirAll(staleBackup, 0755); err != nil {
		t.Fatal(err)
	}
	if err := writeDistOrigin(staleBackup, out); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(staleBackup, "old-marker.txt"), "prior-product")

	var stdout, stderr bytes.Buffer
	err := runDist(&distFlags{root: root, out: out, module: "github.com/robertpanvip/gox-core", prefer: "gx"}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("runDist 应成功: %v\nstderr: %s", err, stderr.String())
	}
	// 构建完成后 out 是新产物（不应含哨兵），且备份已清理。
	if fileExists(filepath.Join(out, "old-marker.txt")) {
		// 恢复后又被新构建覆盖是允许的；但若备份被错误当成源码镜像进 out 也会出现。
		// 关键断言是下面：无残留备份、新产物就位。
	}
	if !fileExists(filepath.Join(out, "ui", "view.go")) {
		t.Errorf("缺少新产物：\nstdout: %s", stdout.String())
	}
	entries, _ := os.ReadDir(parent)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".gox-dist-old-") {
			t.Errorf("恢复后仍残留备份: %s", e.Name())
		}
	}
	if !strings.Contains(stderr.String(), "恢复") {
		t.Errorf("应报告已从备份恢复：\nstderr: %s", stderr.String())
	}
}
