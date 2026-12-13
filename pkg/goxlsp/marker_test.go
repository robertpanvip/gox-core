package goxlsp

// marker_test.go —— LSP 消费层对标测试（浏览器面 goxlsp）。
//
// 与 pkg/gxcore/marker_test.go 共用同一批场景（gopls marker 范式）：验证两套
// gox-lsp 真正消费 gxcore 统一核心，而非各自的「按名字取首个」近似。
// 重点是 P3 改过的 definition/hover：遮蔽场景下必须跳到词法作用域内的声明。

import (
	"strings"
	"testing"
)

// colOf 返回 tok 在指定行（0 基）第 nth 次出现的 UTF-8 字节列。
func colOf(t *testing.T, src string, line int, tok string, nth int) int {
	t.Helper()
	lines := strings.Split(src, "\n")
	if line < 0 || line >= len(lines) {
		t.Fatalf("line %d 越界", line)
	}
	code := lines[line]
	if i := strings.Index(code, "//@"); i >= 0 {
		code = code[:i]
	}
	off, col := 0, -1
	for n := 0; n < nth; n++ {
		idx := strings.Index(code[off:], tok)
		if idx < 0 {
			t.Fatalf("行 %d 找不到 %q 第 %d 次出现", line, tok, nth)
		}
		col = off + idx
		off += idx + len(tok)
	}
	return col
}

func TestLspMarkerDefinition(t *testing.T) {
	cases := []struct {
		name              string
		src               string
		line, nth         int // 光标：line 行 tok 第 nth 次出现
		tok               string
		wantLine, wantCol int // 期望定义位置
	}{
		{"调用跳函数声明", `package main
pub func Greet() {}
func main() { Greet() }
`, 2, 1, "Greet", 1, 9},
		{"遮蔽-跳内层", `package main
var x = 100
func outer() {
    x := 7
    y := x
    _ = y
}
`, 4, 1, "x", 3, 4},
		{"遮蔽-两层", `package main
var v = 1
func f() {
    v := 2
    {
        v := 3
        _ = v
    }
    _ = v
}
`, 6, 1, "v", 5, 8},
		{"参数引用", `package main
func add(a int) int { return a }
`, 1, 2, "a", 1, 9},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := New()
			s.SetSource(tc.src)
			col := colOf(t, tc.src, tc.line, tc.tok, tc.nth)
			loc := s.DefinitionAt(tc.line, col)
			if loc == nil {
				t.Fatalf("DefinitionAt(%d,%d) 返回 nil", tc.line, col)
			}
			if loc.Range.Start.Line != tc.wantLine || loc.Range.Start.Character != tc.wantCol {
				t.Fatalf("DefinitionAt(%d,%d) = (%d,%d)，期望 (%d,%d)",
					tc.line, col, loc.Range.Start.Line, loc.Range.Start.Character, tc.wantLine, tc.wantCol)
			}
		})
	}
}

func TestLspMarkerHoverShadowing(t *testing.T) {
	// 遮蔽场景：hover 内层 x 应描述内层声明（参数/局部），不应取包级同名。
	src := `package main
var x = 100
func outer(x int) {
    let y = x
    _ = y
}
`
	s := New()
	s.SetSource(src)
	// 第 3 行 "    let y = x"，x 在字节列 12。
	h := s.HoverAt(3, 12)
	if h == nil {
		t.Fatal("HoverAt 遮蔽参数 x 返回 nil")
	}
	if !strings.Contains(h.Contents.Value, "x") {
		t.Fatalf("hover 内容应含 x: %q", h.Contents.Value)
	}
}

func TestLspMarkerDefinitionMiss(t *testing.T) {
	s := New()
	s.SetSource("package main\n\nfunc main() { unknown() }\n")
	if loc := s.DefinitionAt(0, 0); loc != nil {
		t.Fatalf("package 关键字处期望 miss，实际 %+v", loc)
	}
	if loc := s.DefinitionAt(2, 15); loc != nil {
		t.Fatalf("未解析符号处期望 miss，实际 %+v", loc)
	}
}

// TestLspMarkerReferencesShadowing 对标 gopls references/shadow.txt：
// 局部遮蔽符号的 references 必须按词法作用域隔离，只含内层引用。
func TestLspMarkerReferencesShadowing(t *testing.T) {
	src := `package main

var x = 100
func outer() {
    x := 7
    _ = x
    {
        x := 3
        _ = x
    }
}
`
	s := New()
	s.SetSource(src)
	// 第 4 行 "    x := 7"，x 在字节列 4。
	refs := s.ReferencesAt(4, 4)
	if len(refs) == 0 {
		t.Fatal("局部 x 应有至少一处引用")
	}
	for _, r := range refs {
		// 不应混入包级声明（行 2）或更内层作用域（行 6/7）。
		if r.Line == 2 || r.Line == 6 || r.Line == 7 {
			t.Fatalf("引用行 %d 命中了其他作用域的同名 x：%+v", r.Line, refs)
		}
	}
}

// TestLspMarkerReferencesBasic 对标 GoFindUsageTest：声明处反查全部引用。
func TestLspMarkerReferencesBasic(t *testing.T) {
	src := `func A() {}
func B() { A(); A() }
`
	s := New()
	s.SetSource(src)
	refs := s.ReferencesAt(0, 5) // func A 声明锚点
	if len(refs) != 2 {
		t.Fatalf("A 的引用数 = %d, want 2: %+v", len(refs), refs)
	}
	for _, r := range refs {
		if r.Line != 1 {
			t.Fatalf("引用行 = %d, want 1", r.Line)
		}
	}
}
