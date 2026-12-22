package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// 本文件复现全仓库审查第一轮问题3：recoverDistBackups 不区分备份归属，
// 同一父目录下多个输出目录时，会把别的目录的备份误删/误恢复。

// TestAudit_DistBackupIsolatedPerOutput 模拟 dist-b 崩溃残留的备份（带 origin 归属），
// 对 dist-a 做恢复时，绝不能碰 dist-b 的备份，也不能把它扶正成 dist-a。
func TestAudit_DistBackupIsolatedPerOutput(t *testing.T) {
	parent := t.TempDir()
	outA := filepath.Join(parent, "dist-a")
	outB := filepath.Join(parent, "dist-b")

	// dist-b 的崩溃残留备份，归属元数据记录 outB。
	backupB := filepath.Join(parent, ".gox-dist-old-b-backup")
	if err := os.MkdirAll(backupB, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(backupB, distOriginFile), []byte(filepath.Clean(outB)), 0644); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(backupB, "b-product.txt")
	if err := os.WriteFile(sentinel, []byte("dist-b product"), 0644); err != nil {
		t.Fatal(err)
	}
	// outA 与 outB 都不存在（典型崩溃窗口）。

	var stderr bytes.Buffer
	if err := recoverDistBackups(parent, outA, &stderr); err != nil {
		t.Fatalf("recoverDistBackups: %v", err)
	}
	// dist-b 的备份必须原样保留，未被删除。
	if _, err := os.Stat(sentinel); err != nil {
		t.Fatalf("dist-b 的备份被误删除: %v", err)
	}
	// dist-a 不应被 dist-b 的备份扶正。
	if _, err := os.Stat(filepath.Join(outA, "b-product.txt")); err == nil {
		t.Fatal("dist-b 的备份被误恢复为 dist-a")
	}
}

// TestAudit_DistBackupOwnRecovered 归属当前 out 的备份仍应能被恢复（保住旧产物）。
func TestAudit_DistBackupOwnRecovered(t *testing.T) {
	parent := t.TempDir()
	out := filepath.Join(parent, "dist")
	backup := filepath.Join(parent, ".gox-dist-old-own")
	if err := os.MkdirAll(backup, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(backup, distOriginFile), []byte(filepath.Clean(out)), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(backup, "old-marker.txt"), []byte("prior"), 0644); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	if err := recoverDistBackups(parent, out, &stderr); err != nil {
		t.Fatalf("recoverDistBackups: %v", err)
	}
	if !fileExists(filepath.Join(out, "old-marker.txt")) {
		t.Fatal("归属自己的备份应被恢复为 out")
	}
}
