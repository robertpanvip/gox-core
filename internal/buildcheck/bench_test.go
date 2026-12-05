package buildcheck

import (
	"context"
	"fmt"
	"testing"
)

// BenchmarkCheckFilesWarm 模拟多文件项目"只改 main.go 一个文件"的稳态检查：
// 其余文件复用解析缓存，外部 import 集合不变（零子进程），应停留在毫秒级。
func BenchmarkCheckFilesWarm(b *testing.B) {
	c := New(8)
	c.SetToolchain("go", "GOTOOLCHAIN=go1.27.4")
	c.SetModulePath("example.com/proj")
	files := func(i int) []SourceFile {
		return []SourceFile{
			{Name: "main.go", Source: fmt.Sprintf("package main\n\nimport \"example.com/proj/util\"\n\nfunc main() {\n\tprintln(util.Add(1, 2), %d)\n}\n", i)},
			{Name: "util/math.go", Source: "package util\n\nfunc Add(a, b int) int { return a + b }\n"},
			{Name: "util/extra.go", Source: "package util\n\nfunc Double(x int) int { return x * 2 }\n"},
			{Name: "stringsx/str.go", Source: "package stringsx\n\nimport \"strings\"\n\nfunc Upper(s string) string { return strings.ToUpper(s) }\n"},
		}
	}
	if _, err := c.CheckFiles(context.Background(), files(0)); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := c.CheckFiles(context.Background(), files(i+1)); err != nil {
			b.Fatal(err)
		}
	}
}

