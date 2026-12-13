package lsp

// compile_cache_test.go —— 跨文件复用整改阶段 2：编译产物缓存守门。

import (
	"strconv"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/frontast"
)

func TestQueryCompileCacheReusesResult(t *testing.T) {
	src := "package main\nfunc f() int { return 1 }\n"
	// 用独立缓存实例，避免污染全局。
	c := &compileCache{res: map[string]*frontast.CompileResult{}}
	r1, err := c.compile(src)
	if err != nil || r1 == nil {
		t.Fatalf("首次编译失败: %v", err)
	}
	r2, err := c.compile(src)
	if err != nil || r2 == nil {
		t.Fatalf("二次编译失败: %v", err)
	}
	if r1 != r2 {
		t.Fatal("相同源码应命中缓存并返回同一 Result 指针")
	}
}

func TestQueryCompileCacheDifferentiatesSource(t *testing.T) {
	c := &compileCache{res: map[string]*frontast.CompileResult{}}
	r1, _ := c.compile("package main\nfunc f() int { return 1 }\n")
	r2, _ := c.compile("package main\nfunc f() int { return 2 }\n")
	if r1 == nil || r2 == nil || r1 == r2 {
		t.Fatal("不同源码应产出不同 Result，不得命中同一缓存项")
	}
}

// TestFastDiagAndQueryShareCompileResult 固化缓存共享：didChange 快路径诊断与
// 后续查询编译同一份源码时，只转译一次（同一 *Result 指针），避免编辑后 hover/
// 补全重复付出整篇转译成本。
func TestFastDiagAndQueryShareCompileResult(t *testing.T) {
	src := "package main\nfunc f() int { return 1 }\n"
	// 用独立缓存实例，避免污染全局。
	orig := queryCompileCache
	queryCompileCache = &compileCache{res: map[string]*frontast.CompileResult{}}
	defer func() { queryCompileCache = orig }()

	_, fastRes, err := compileAndCheckFast(src)
	if err != nil || fastRes == nil {
		t.Fatalf("快路径编译失败: %v", err)
	}
	queryRes, err := queryCompileCache.compile(src)
	if err != nil || queryRes == nil {
		t.Fatalf("查询编译失败: %v", err)
	}
	if fastRes != queryRes {
		t.Fatal("快路径诊断与查询应共享同一编译产物（同一源码只转译一次）")
	}
	if len(queryCompileCache.res) != 1 {
		t.Fatalf("共享缓存应只有 1 个条目，实际 %d", len(queryCompileCache.res))
	}
}

func TestQueryCompileCacheEvicts(t *testing.T) {
	c := &compileCache{res: map[string]*frontast.CompileResult{}}
	for i := 0; i < compileCacheCap+2; i++ {
		// 用十进制数字：源码互不相同且都合法（避免 '0'+15 生成 '?' 被当成错误传播运算符）。
		src := "package main\nfunc f() int { return " + strconv.Itoa(i) + " }\n"
		if _, err := c.compile(src); err != nil {
			t.Fatalf("编译 %d 失败: %v", i, err)
		}
	}
	if len(c.res) > compileCacheCap || len(c.srcs) > compileCacheCap {
		t.Fatalf("缓存容量超限: res=%d srcs=%d", len(c.res), len(c.srcs))
	}
}
