package buildcheck

import (
	"context"
	"sync"
	"testing"
)

func TestCheckCleanCode(t *testing.T) {
	c := New(8)
	src := "package main\n\nfunc main() { println(\"ok\") }\n"
	diags, err := c.Check(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if len(diags) != 0 {
		t.Fatalf("干净代码不应有诊断: %v", diags)
	}
}

func TestCheckBadCode(t *testing.T) {
	c := New(8)
	src := "package main\n\nfunc main() { undefinedFunc() }\n"
	diags, err := c.Check(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if len(diags) == 0 {
		t.Fatal("错误代码应产生诊断")
	}
	found := false
	for _, d := range diags {
		if d.Line > 0 {
			found = true
		}
	}
	if !found {
		t.Fatalf("诊断应带行号: %v", diags)
	}
}

func TestLRUCache(t *testing.T) {
	c := New(2)
	src := "package main\n\nfunc main() {}\n"
	if _, err := c.Check(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	n, cap := c.Stats()
	if n != 1 || cap != 2 {
		t.Fatalf("stats = %d/%d, want 1/2", n, cap)
	}
	// 相同源码应命中缓存（再查一次仍只有 1 条）
	if _, err := c.Check(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	n, _ = c.Stats()
	if n != 1 {
		t.Fatalf("缓存命中不应新增条目: %d", n)
	}
}

func TestCancel(t *testing.T) {
	c := New(8)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // 立即取消
	_, err := c.Check(ctx, "package main\nfunc main(){}\n")
	if err != context.Canceled {
		t.Fatalf("取消应返回 context.Canceled, got %v", err)
	}
}

func TestLRUEviction(t *testing.T) {
	c := New(2)
	srcs := []string{
		"package main\nfunc a() {}\n",
		"package main\nfunc b() {}\n",
		"package main\nfunc c() {}\n",
	}
	for _, src := range srcs {
		if _, err := c.Check(context.Background(), src); err != nil {
			t.Fatal(err)
		}
	}
	n, cap := c.Stats()
	if n != 2 || cap != 2 {
		t.Fatalf("淘汰后应保留 2 条, got %d/%d", n, cap)
	}
}

func TestClear(t *testing.T) {
	c := New(8)
	if _, err := c.Check(context.Background(), "package main\nfunc main(){}\n"); err != nil {
		t.Fatal(err)
	}
	if n, _ := c.Stats(); n != 1 {
		t.Fatalf("清理前应有 1 条, got %d", n)
	}
	c.Clear()
	if n, _ := c.Stats(); n != 0 {
		t.Fatalf("Clear 后应为 0 条, got %d", n)
	}
}

func TestDiagnosticParsing(t *testing.T) {
	c := New(8)
	// 语法错误会产生带 file:line:col 的结构化诊断
	src := "package main\n\nfunc main() { var x int = \"str\" }\n"
	diags, err := c.Check(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, d := range diags {
		if d.File == "main.go" && d.Line == 3 && d.Col > 0 && d.Message != "" {
			found = true
		}
	}
	if !found {
		t.Fatalf("应解析出 main.go:3:col 的诊断, got %+v", diags)
	}
}

func TestAddReplaceClearsCache(t *testing.T) {
	c := New(8)
	if _, err := c.Check(context.Background(), "package main\nfunc main(){}\n"); err != nil {
		t.Fatal(err)
	}
	if n, _ := c.Stats(); n != 1 {
		t.Fatalf("替换前应缓存 1 条, got %d", n)
	}
	c.AddReplace("example.com/foo", "/tmp/foo")
	if n, _ := c.Stats(); n != 0 {
		t.Fatalf("AddReplace 应清空缓存, got %d", n)
	}
}

func TestCacheKeyIncludesConfig(t *testing.T) {
	src := "package main\nfunc main() {}\n"
	base := buildConfig{toolchain: "go", extraEnv: nil, replaces: map[string]string{}}
	k1 := cacheKey(src, base)

	// 工具链不同 → key 不同
	k2 := cacheKey(src, buildConfig{toolchain: "go1.27.4", replaces: map[string]string{}})
	if k1 == k2 {
		t.Fatal("不同 toolchain 应产生不同缓存 key")
	}

	// 环境变量不同 → key 不同
	k3 := cacheKey(src, buildConfig{toolchain: "go", extraEnv: []string{"GOTOOLCHAIN=go1.27.4"}})
	if k1 == k3 {
		t.Fatal("不同 extraEnv 应产生不同缓存 key")
	}

	// replace 配置不同 → key 不同
	k4 := cacheKey(src, buildConfig{toolchain: "go", replaces: map[string]string{"m": "/a"}})
	if k1 == k4 {
		t.Fatal("不同 replaces 应产生不同缓存 key")
	}

	// replace map 插入顺序不同但内容相同 → key 相同（排序保证确定性）
	a := buildConfig{toolchain: "go", replaces: map[string]string{"b": "/b", "a": "/a"}}
	b := buildConfig{toolchain: "go", replaces: map[string]string{"a": "/a", "b": "/b"}}
	if cacheKey(src, a) != cacheKey(src, b) {
		t.Fatal("相同 replace 内容（不同插入顺序）应产生相同缓存 key")
	}
}

func TestSetToolchainInvalidatesCache(t *testing.T) {
	c := New(8)
	src := "package main\nfunc main() {}\n"
	if _, err := c.Check(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	n, _ := c.Stats()
	if n != 1 {
		t.Fatalf("首次检查后缓存条目应为 1, got %d", n)
	}
	c.SetToolchain("go", "GOTOOLCHAIN=go1.27.4")
	n, _ = c.Stats()
	if n != 0 {
		t.Fatalf("SetToolchain 后缓存应清空, got %d", n)
	}
}

func TestConcurrentCheckAndReconfigure(t *testing.T) {
	// 在 -race 下运行可捕获 build()/snapshot 的并发数据竞争。
	c := New(16)
	src := "package main\nfunc main() { println(\"ok\") }\n"
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 3; j++ {
				if _, err := c.Check(context.Background(), src); err != nil {
					t.Errorf("Check: %v", err)
					return
				}
			}
		}()
	}
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 3; j++ {
				c.AddReplace("example.com/m"+string(rune('a'+i)), "/tmp/dir")
			}
		}(i)
	}
	wg.Wait()
}

func TestCheckFilesMultiPackageDiagnosticFile(t *testing.T) {
	// 两个包：main 依赖 util；util 内有类型错误。诊断的 File 应指向 util/math.go，
	// CLI 据此回投到 util/math.gx。
	c := New(8)
	c.SetToolchain("go", "GOTOOLCHAIN=go1.27.4")
	c.SetModulePath("example.com/proj")
	files := []SourceFile{
		{Name: "main.go", Source: "package main\n\nimport \"example.com/proj/util\"\nfunc main() { println(util.Add(1, 2)) }\n"},
		{Name: "util/math.go", Source: "package util\n\nfunc Add(a, b int) int {\n    var s string = 123\n    return a + b + s\n}\n"},
	}
	diags, err := c.CheckFiles(context.Background(), files)
	if err != nil {
		t.Fatal(err)
	}
	if len(diags) == 0 {
		t.Fatal("util 包内类型错误应产生诊断")
	}
	foundUtil := false
	for _, d := range diags {
		if d.File == "util/math.go" && d.Line == 4 {
			foundUtil = true
		}
	}
	if !foundUtil {
		t.Errorf("诊断 File 应指向 util/math.go:4，得到: %v", diags)
	}
}

func TestMergedEnvOverridesBase(t *testing.T) {
	t.Setenv("GOTOOLCHAIN", "auto")
	env := mergedEnv([]string{"GOTOOLCHAIN=go1.27.4"})
	var found []string
	for _, e := range env {
		if len(e) >= len("GOTOOLCHAIN=") && e[:len("GOTOOLCHAIN=")] == "GOTOOLCHAIN=" {
			found = append(found, e)
		}
	}
	if len(found) != 1 || found[0] != "GOTOOLCHAIN=go1.27.4" {
		t.Fatalf("extraEnv 应覆盖 base 中同名变量，实际 %v", found)
	}
}

func TestDemoteMain(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{
			name: "普通 main 包改写",
			in:   "package main\n\nfunc main() {}\n",
			want: "package gxcheck\n\nfunc main() {}\n",
		},
		{
			name: "带尾注释",
			in:   "package main // entry\nfunc main() {}\n",
			want: "package gxcheck // entry\nfunc main() {}\n",
		},
		{
			name: "BOM 与注释先行",
			in:   "\ufeff// generated\n\npackage main\nfunc main() {}\n",
			want: "\ufeff// generated\n\npackage gxcheck\nfunc main() {}\n",
		},
		{
			name: "非 main 包不改写",
			in:   "package util\n\nfunc Add() {}\n",
			want: "package util\n\nfunc Add() {}\n",
		},
		{
			name: "字符串字面量中的 package main 不受影响",
			in:   "package main\n\nvar s = \"package main\"\n",
			want: "package gxcheck\n\nvar s = \"package main\"\n",
		},
		{
			name: "块注释开头保守不改写",
			in:   "/* header */\npackage main\n",
			want: "/* header */\npackage main\n",
		},
		{
			name: "首个非注释行不是 package 子句",
			in:   "\n\nimport \"fmt\"\n",
			want: "\n\nimport \"fmt\"\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := demoteMain(tc.in); got != tc.want {
				t.Errorf("demoteMain(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestDemotedMainStillTypeChecks(t *testing.T) {
	// 改写后 main 包的类型错误照常上报（go build 对库包同样做类型检查），
	// 且诊断 File 仍是 main.go——sourcemap 回投不受改写影响。
	c := New(8)
	c.SetToolchain("go", "GOTOOLCHAIN=go1.27.4")
	diags, err := c.Check(context.Background(), "package main\n\nfunc main() { undefinedFunc() }\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(diags) == 0 {
		t.Fatal("改写后错误代码仍应产生诊断")
	}
	if diags[0].File != "main.go" {
		t.Fatalf("诊断 File 应保持 main.go, got %q", diags[0].File)
	}
}

func TestFastCheckReusesParsedASTs(t *testing.T) {
	// 多文件快路径：只改一个文件时，其他文件复用上轮解析结果（零 parse），
	// 且跨包类型检查诊断正常回投。
	c := New(8)
	c.SetToolchain("go", "GOTOOLCHAIN=go1.27.4")
	c.SetModulePath("example.com/proj")
	mkFiles := func(extra string) []SourceFile {
		return []SourceFile{
			{Name: "main.go", Source: "package main\n\nimport \"example.com/proj/util\"\n\nfunc main() {\n\tprintln(util.Add(1, 2))\n" + extra + "}\n"},
			{Name: "util/math.go", Source: "package util\n\nfunc Add(a, b int) int { return a + b }\n"},
		}
	}
	// 第一轮：两个文件都解析
	if _, err := c.CheckFiles(context.Background(), mkFiles("")); err != nil {
		t.Fatal(err)
	}
	if hits, misses := c.ParseCacheStats(); hits != 0 || misses != 2 {
		t.Fatalf("第一轮应 0 hit 2 miss, got %d hit %d miss", hits, misses)
	}
	// 第二轮：只改 main.go，util/math.go 应命中缓存
	if _, err := c.CheckFiles(context.Background(), mkFiles("\t_ = 1\n")); err != nil {
		t.Fatal(err)
	}
	if hits, misses := c.ParseCacheStats(); hits != 1 || misses != 3 {
		t.Fatalf("第二轮应 1 hit 1 miss, got %d hit %d miss", hits, misses)
	}
	// 第三轮：再改 main.go（内容不同才不会被内容 LRU 挡在解析层之外），
	// util/math.go 继续命中
	if _, err := c.CheckFiles(context.Background(), mkFiles("\t_ = 2\n")); err != nil {
		t.Fatal(err)
	}
	if hits, misses := c.ParseCacheStats(); hits != 2 || misses != 4 {
		t.Fatalf("第三轮应 2 hit 1 miss, got %d hit %d miss", hits, misses)
	}
}

func TestFastCheckLocalDepDiagnosticFile(t *testing.T) {
	// 快路径下本地依赖包的类型错误：File 应指向依赖包源文件（sourcemap 回投依据）。
	c := New(8)
	c.SetToolchain("go", "GOTOOLCHAIN=go1.27.4")
	c.SetModulePath("example.com/proj")
	files := []SourceFile{
		{Name: "main.go", Source: "package main\n\nimport \"example.com/proj/util\"\n\nfunc main() { println(util.Add(1, 2)) }\n"},
		{Name: "util/math.go", Source: "package util\n\nfunc Add(a, b int) int {\n\tvar s string = 123\n\treturn a + b + len(s)\n}\n"},
	}
	diags, err := c.CheckFiles(context.Background(), files)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, d := range diags {
		if d.File == "util/math.go" && d.Line == 4 && d.Col > 0 {
			found = true
		}
	}
	if !found {
		t.Fatalf("快路径应产出 util/math.go:4 的诊断, got %v", diags)
	}
}

func TestFastCheckSyntaxErrorSkipsPackage(t *testing.T) {
	// 包内语法错误：只报精确的 parse 诊断，不产生下游未定义符号级联噪声。
	c := New(8)
	c.SetToolchain("go", "GOTOOLCHAIN=go1.27.4")
	c.SetModulePath("example.com/proj")
	files := []SourceFile{
		{Name: "main.go", Source: "package main\n\nimport \"example.com/proj/util\"\n\nfunc main() { println(util.Add(1, 2)) }\n"},
		{Name: "util/math.go", Source: "package util\n\nfunc Add(a, b int) int { return a + b\n"},
	}
	diags, err := c.CheckFiles(context.Background(), files)
	if err != nil {
		t.Fatal(err)
	}
	if len(diags) == 0 {
		t.Fatal("语法错误应产生诊断")
	}
	for _, d := range diags {
		if d.File == "main.go" {
			t.Errorf("util 语法错误不应污染 main 包诊断: %+v", d)
		}
	}
}
