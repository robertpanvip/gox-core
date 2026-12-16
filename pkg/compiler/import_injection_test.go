package compiler

import (
	"strings"
	"testing"
)

// TestInjectImportsTrackedAfterRealPackageClause 回归：包注释中出现的
// `package syscall` 不能骗过 import 注入逻辑，import 必须插在真实 package 子句之后。
func TestInjectImportsTrackedAfterRealPackageClause(t *testing.T) {
	src := "// Package os describes package syscall and package flags.\npackage os\n\nfunc f() {}\n"
	got, at, delta := injectImportsTracked(src, []string{listImportLine})
	if delta <= 0 || at <= 0 {
		t.Fatalf("import 未注入: at=%d delta=%d", at, delta)
	}

	pkgLine := "package os\n"
	pkgIdx := strings.Index(got, pkgLine)
	if pkgIdx < 0 {
		t.Fatalf("生成源码缺少 package 子句: %q", got)
	}
	afterPkg := pkgIdx + len(pkgLine)
	if strings.Contains(got[:afterPkg], listImportLine) {
		t.Fatalf("import 被插入到 package 子句之前或注释中: %q", got[:afterPkg])
	}
	wantPrefix := "\n" + listImportLine + "\n"
	if !strings.HasPrefix(got[afterPkg:], wantPrefix) {
		t.Fatalf("import 未紧跟 package 子句: %q", got[afterPkg:afterPkg+len(wantPrefix)+8])
	}

	res := &CompileResult{File: "injected.go", GoSource: got}
	if err := res.Validate(); err != nil {
		t.Fatalf("注入后 Go 非法: %v\n%s", err, got)
	}
}
