package gxcore

// marker_test.go —— GX 版 gopls-marker 风格测试集（ground truth 层）。
//
// 参照物：golang/tools gopls/internal/test/marker/testdata/{definition,references,
// hover,rename}/*.txt 的 `//@def("tok", ...)` / `refs` / `hover` 行内标记范式，
// 以及 go-lang-idea-plugin tests 的 <caret> + /*usage*/ 期望位置范式。
//
// 本文件在 gxcore.Query（位置→语义的唯一 ground truth）上跑这批场景：
//   - 遮蔽（内层 := 遮蔽包级 var / 两层嵌套遮蔽）
//   - 参数 / 函数 / 方法 / enum 成员 / 类型引用
//   - 声明锚点自身、负向（关键字/空白/越界）
//   - hover 角色与类型、references 精确反向边与遮蔽隔离
//   - UTF-8 字节列语义（含多字节字符时列以字节计）
//
// marker 语法（写在代码行尾，解析时剥离）：
//   //@def(tok, wantLine, wantCol[, nth])  光标落在 tok 第 nth 次出现处，期望定义位置
//   //@hover(tok, wantName[, nth])         期望 hover 名字
//   //@refs(tok, wantCount[, nth])         期望引用条数
//   //@miss(tok[, nth])                    期望定义查询 miss（未解析/非标识符）

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var gxMarkerRe = regexp.MustCompile(`//@(def|hover|refs|miss)\(([^)]*)\)`)

type gxMarker struct {
	kind string
	line int
	args []string
	raw  string
}

func parseGxMarkers(src string) []gxMarker {
	var out []gxMarker
	for i, line := range strings.Split(src, "\n") {
		for _, m := range gxMarkerRe.FindAllStringSubmatch(line, -1) {
			var args []string
			for _, a := range strings.Split(m[2], ",") {
				args = append(args, strings.TrimSpace(a))
			}
			out = append(out, gxMarker{kind: m[1], line: i, args: args, raw: m[0]})
		}
	}
	return out
}

// tokenByteCol 返回 tok 在本行（剥离 marker 后）第 nth 次出现的 UTF-8 字节列。
func tokenByteCol(line, tok string, nth int) int {
	if nth <= 0 {
		nth = 1
	}
	code := line
	if i := strings.Index(code, "//@"); i >= 0 {
		code = code[:i]
	}
	off, col := 0, -1
	for n := 0; n < nth; n++ {
		idx := strings.Index(code[off:], tok)
		if idx < 0 {
			return -1
		}
		col = off + idx
		off += idx + len(tok)
	}
	return col
}

func markerInt(args []string, idx, def int) int {
	if idx >= len(args) {
		return def
	}
	v, err := strconv.Atoi(args[idx])
	if err != nil {
		return def
	}
	return v
}

// runDefinitionMarkers 在一个 src 上执行全部 def/miss marker。
func runDefinitionMarkers(t *testing.T, name, src string) {
	t.Helper()
	q := NewQuery(src)
	lines := strings.Split(src, "\n")
	for _, m := range parseGxMarkers(src) {
		if m.kind != "def" && m.kind != "miss" {
			continue
		}
		col := tokenByteCol(lines[m.line], m.args[0], markerInt(m.args, 3, 1))
		t.Run(fmt.Sprintf("%s/%s/L%d", name, m.kind, m.line), func(t *testing.T) {
			d := q.Definition(m.line, col)
			if m.kind == "miss" {
				if d != nil {
					t.Fatalf("期望 miss，实际跳到 %s @ (%d,%d)", d.Name, d.Loc.Line, d.Loc.Col)
				}
				return
			}
			wantLine, wantCol := markerInt(m.args, 1, -1), markerInt(m.args, 2, -1)
			if d == nil {
				t.Fatalf("Definition(%d,%d) 返回 nil，期望 (%d,%d)", m.line, col, wantLine, wantCol)
			}
			if d.Loc.Line != wantLine || d.Loc.Col != wantCol {
				t.Fatalf("Definition(%d,%d) = (%d,%d) %q，期望 (%d,%d)",
					m.line, col, d.Loc.Line, d.Loc.Col, d.Name, wantLine, wantCol)
			}
		})
	}
}

// =====================================================================
// definition 场景（对标 gopls definition/*.txt + Go IDEA resolve）
// =====================================================================

func TestGxMarkerDefinition(t *testing.T) {
	cases := []struct{ name, src string }{
		{"调用跳函数声明", `package main

pub func Greet(name string) string { return name }
func main() { Greet("hi") } //@def(Greet, 2, 9)
`},
		{"遮蔽-内层跳局部声明", `package main

var x = 100
func outer() {
    x := 7
    y := x //@def(x, 4, 4)
    _ = y
}
`},
		{"遮蔽-两层嵌套", `package main

var v = 1
func f() {
    v := 2
    {
        v := 3
        _ = v //@def(v, 6, 8)
    }
    _ = v //@def(v, 4, 4)
}
`},
		{"参数引用跳参数声明", `package main

func add(a int, b int) int {
    return a + b //@def(a, 2, 9)
}
`},
		{"方法调用跳方法声明", `package main

type file struct{}
pub func (f file) open() string { return "x" }
func use(f file) { f.open() } //@def(open, 3, 18)
`},
		{"enum 成员引用", `package main

pub enum Color { Red, Green, Blue }
func use() { let c = Green } //@def(Green, 2, 22)
`},
		{"声明锚点自身", `package main

pub func Greet() {} //@def(Greet, 2, 9)
func main() { Greet() }
`},
		{"同函数多处调用", `package main

func A() {}
func B() { A(); A() } //@def(A, 2, 5, 1)
`},
	}
	for _, tc := range cases {
		runDefinitionMarkers(t, tc.name, tc.src)
	}
}

// =====================================================================
// 负向场景（对标 gopls 的「光标落在非标识符处 def 应 miss」）
// =====================================================================

func TestGxMarkerDefinitionMiss(t *testing.T) {
	// 对标 gopls：光标落在非标识符处、未解析符号、越界，Definition 必须 miss。
	q := NewQuery(`package main

func main() { unknown() }
`)
	misses := []struct {
		name       string
		line, col  int
	}{
		{"package 关键字", 0, 0},
		{"未解析外部符号", 2, 15}, // unknown 引用（无声明）
		{"越界行", 99, 0},
		{"行尾空白", 2, 30},
	}
	for _, m := range misses {
		t.Run(m.name, func(t *testing.T) {
			if d := q.Definition(m.line, m.col); d != nil {
				t.Fatalf("Definition(%d,%d) 期望 miss，实际 %+v", m.line, m.col, d)
			}
		})
	}
}

// =====================================================================
// hover 场景（对标 gopls hover/*.txt + definition/misc.txt 的 hover 标记）
// =====================================================================

func TestGxMarkerHover(t *testing.T) {
	cases := []struct{ name, src string }{
		{"函数 hover 角色", `package main

pub func Greet() {}
func main() { Greet() }
`},
		{"参数 hover 角色", `package main

func add(a int) int { return a }
`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q := NewQuery(tc.src)
			var wantName string
			var wantRole SymbolRole
			var line, col int
			switch tc.name {
			case "函数 hover 角色":
				wantName, wantRole, line, col = "Greet", RoleFunction, 3, 14
			case "参数 hover 角色":
				wantName, wantRole, line, col = "a", RoleParameter, 2, 29
			}
			h := q.Hover(line, col)
			if h == nil {
				t.Fatalf("Hover(%d,%d) 返回 nil", line, col)
			}
			if h.Name != wantName {
				t.Fatalf("hover name = %q, want %q", h.Name, wantName)
			}
			if h.Role != wantRole {
				t.Fatalf("hover role = %d, want %d", h.Role, wantRole)
			}
		})
	}
}

// =====================================================================
// references 场景（对标 gopls references/*.txt + Go IDEA GoFindUsageTest）
// =====================================================================

func TestGxMarkerReferences(t *testing.T) {
	// 多次调用：声明处反查应得到全部引用。
	src := `func A() {}
func B() { A(); A() }
`
	q := NewQuery(src)
	if got := len(q.References(0, 5)); got != 2 {
		t.Fatalf("references(A) = %d, want 2", got)
	}

	// 遮蔽隔离（gopls references/shadow.txt）：内层 x 的引用不应计入外层 x。
	shadow := `package main

var x = 100
func outer() {
    x := 7 //@decl-local
    _ = x
    {
        x := "hi"
        _ = x
    }
}
`
	qs := NewQuery(shadow)
	// 局部 x（第 4 行）的引用只应有第 5 行一处，不含包级与更内层的 x。
	refs := qs.References(4, 4)
	if len(refs) != 1 {
		t.Fatalf("shadowed local x references = %d, want 1: %+v", len(refs), refs)
	}
	if refs[0].Start.Line != 5 {
		t.Fatalf("local x ref line = %d, want 5", refs[0].Start.Line)
	}
	_ = parseGxMarkers(shadow) // 保留 marker 作为可读期望，不参与断言
}

// =====================================================================
// UTF-8 字节列语义（对标 gopls 对 position encoding 的关注）
// =====================================================================

func TestGxMarkerUtf8ByteColumn(t *testing.T) {
	// 第 2 行含中文（多字节），光标列以 UTF-8 字节计；greet 起于字节列 22。
	src := "package main\n\nfunc main() { /* 你好 */ greet() }\nfunc greet() {}\n"
	q := NewQuery(src)
	line := 2
	col := strings.Index(linesOf(src)[line], "greet") // 字节列
	d := q.Definition(line, col)
	if d == nil || d.Name != "greet" {
		t.Fatalf("UTF-8 字节列 %d 处应解析到 greet，得到 %+v", col, d)
	}
	if d.Loc.Line != 3 {
		t.Fatalf("greet 定义行 = %d, want 3", d.Loc.Line)
	}
}

func linesOf(src string) []string { return strings.Split(src, "\n") }
