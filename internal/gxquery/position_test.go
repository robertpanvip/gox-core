package gxquery

// position_test.go —— 阶段 3：共享查询逻辑的守门测试。

import (
	"testing"

	"github.com/robertpanvip/gox-core/internal/gxsymbol"
	"github.com/robertpanvip/gox-core/pkg/compiler"
)

func TestGoOffset(t *testing.T) {
	res, err := compiler.Compile("input.gx", "package main\nfunc f() int { return 1 }\n")
	if err != nil || res == nil || res.SourceMap == nil {
		t.Fatalf("compile: %v", err)
	}
	// 光标指向第 1 行（0 基）的 f（GX 1 基行 2、列 6）。
	off, ok := GoOffset(res.SourceMap, res.GoSource, 1, 6, gxsymbol.IdentByte)
	if !ok {
		t.Fatal("有效标识符位置应映射成功")
	}
	if off < 0 || off >= len(res.GoSource) {
		t.Fatalf("偏移越界: %d", off)
	}
	// 列 0 不合法。
	if _, ok := GoOffset(res.SourceMap, res.GoSource, 1, 0, gxsymbol.IdentByte); ok {
		t.Fatal("col<=0 应失败")
	}
}

func TestIdentBounds(t *testing.T) {
	src := "ab FooBar cd"
	// off 指向 F（下标 3）。
	s, e := IdentBounds(src, 3, gxsymbol.IdentByte)
	if src[s:e] != "FooBar" {
		t.Fatalf("完整标识符 = %q, want FooBar", src[s:e])
	}
	// off 指向中间的 o（下标 5）也应取到完整 FooBar。
	s, e = IdentBounds(src, 5, gxsymbol.IdentByte)
	if src[s:e] != "FooBar" {
		t.Fatalf("光标落中间应取完整标识符 = %q", src[s:e])
	}
}

func TestMethodHoverValue(t *testing.T) {
	if got := MethodHoverValue("DoWork", "func(x int)", ""); got != "**DoWork** — `func(x int)`" {
		t.Fatalf("hover 文本 = %q", got)
	}
	if got := MethodHoverValue("DoWork", "func()", "at foo.gx:3"); got != "**DoWork** — `func()`\n\n_at foo.gx:3_" {
		t.Fatalf("带位置 hover 文本 = %q", got)
	}
}
