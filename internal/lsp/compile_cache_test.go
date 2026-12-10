package lsp

// compile_cache_test.go —— 跨文件复用整改阶段 2：编译产物缓存守门。

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

func TestQueryCompileCacheReusesResult(t *testing.T) {
	src := "package main\nfunc f() int { return 1 }\n"
	// 用独立缓存实例，避免污染全局。
	c := &compileCache{res: map[string]*compiler.Result{}}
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
	c := &compileCache{res: map[string]*compiler.Result{}}
	r1, _ := c.compile("package main\nfunc f() int { return 1 }\n")
	r2, _ := c.compile("package main\nfunc f() int { return 2 }\n")
	if r1 == nil || r2 == nil || r1 == r2 {
		t.Fatal("不同源码应产出不同 Result，不得命中同一缓存项")
	}
}

func TestQueryCompileCacheEvicts(t *testing.T) {
	c := &compileCache{res: map[string]*compiler.Result{}}
	for i := 0; i < compileCacheCap+2; i++ {
		src := "package main\nfunc f() int { return " + string(rune('0'+i)) + " }\n"
		if _, err := c.compile(src); err != nil {
			t.Fatalf("编译 %d 失败: %v", i, err)
		}
	}
	if len(c.res) > compileCacheCap || len(c.srcs) > compileCacheCap {
		t.Fatalf("缓存容量超限: res=%d srcs=%d", len(c.res), len(c.srcs))
	}
}
