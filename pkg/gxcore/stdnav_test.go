package gxcore

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const stdNavSrc = `package main

import "fmt"

pub func greet(name string) string {
	return fmt.Sprintf("Hello, %s", name)
}

func main() {
	fmt.Println(greet("World"))
}
`

// offOf 返回 src 中第 occurrence 次出现 sub 的字节偏移（0 基）。
func offOf(t *testing.T, src, sub string, occurrence int) int {
	t.Helper()
	off := 0
	for i := 0; i <= occurrence; i++ {
		idx := strings.Index(src[off:], sub)
		if idx < 0 {
			t.Fatalf("%q 第 %d 次出现未找到", sub, occurrence)
		}
		off += idx
		if i < occurrence {
			off += len(sub)
		}
	}
	return off
}

// StdHover 对 std 包函数给出真实签名（fmt.Sprintf / fmt.Println）。
func TestStdHoverStdFunction(t *testing.T) {
	if runtime.GOROOT() == "" {
		t.Skip("无 GOROOT，跳过 std 类型层测试")
	}
	cases := []struct {
		name string
		off  int
		want string
	}{
		{"fmt.Sprintf", offOf(t, stdNavSrc, "Sprintf", 0), "func(format string, a ...any) string"},
		{"fmt.Println", offOf(t, stdNavSrc, "Println", 0), "func(a ...any) (n int, err error)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := StdHover(stdNavSrc, c.off)
			if h == nil {
				t.Fatal("StdHover 返回 nil")
			}
			if h.Signature != c.want {
				t.Fatalf("Signature = %q, want %q", h.Signature, c.want)
			}
			if h.Name == "" || h.Markdown == "" {
				t.Fatalf("Name/Markdown 不应为空: %+v", h)
			}
			if !strings.Contains(h.Markdown, c.want) {
				t.Fatalf("Markdown 应含签名: %q", h.Markdown)
			}
		})
	}
}

// StdDefinition 对 std 包函数给出 GOROOT 真实声明文件与行列。
func TestStdDefinitionStdFunction(t *testing.T) {
	if runtime.GOROOT() == "" {
		t.Skip("无 GOROOT，跳过 std 类型层测试")
	}
	off := offOf(t, stdNavSrc, "Sprintf", 0)
	d := StdDefinition(stdNavSrc, off)
	if d == nil {
		t.Fatal("StdDefinition 返回 nil")
	}
	if d.Name != "Sprintf" {
		t.Fatalf("Name = %q, want Sprintf", d.Name)
	}
	wantPrefix := filepath.Join(runtime.GOROOT(), "src", "fmt") + string(filepath.Separator)
	if !strings.HasPrefix(d.File, wantPrefix) {
		t.Fatalf("File = %q, 应位于 %q 下", d.File, wantPrefix)
	}
	if !strings.HasSuffix(d.File, filepath.Join("fmt", "print.go")) {
		t.Fatalf("File = %q, 应为 fmt/print.go", d.File)
	}
	if d.Line <= 0 || d.Col <= 0 {
		t.Fatalf("Line/Col 无效: %+v", d)
	}
}

// 用户包内符号（greet 函数名）不应走 std 回退——返回 nil，交给 gxcore 精确语义图。
func TestStdNavUserSymbolReturnsNil(t *testing.T) {
	off := offOf(t, stdNavSrc, "greet", 0)
	if h := StdHover(stdNavSrc, off); h != nil {
		t.Fatalf("用户符号不该有 std hover: %+v", h)
	}
	if d := StdDefinition(stdNavSrc, off); d != nil {
		t.Fatalf("用户符号不该有 std definition: %+v", d)
	}
}

// 非标识符位置（字符串字面量内部）返回 nil，零行为回归。
func TestStdNavNonIdentifierReturnsNil(t *testing.T) {
	// 落在 "Hello" 字符串内部（h 字符）。
	off := offOf(t, stdNavSrc, "Hello", 0) + 2
	if h := StdHover(stdNavSrc, off); h != nil {
		t.Fatalf("字符串内不该有 std hover: %+v", h)
	}
}
