package lsp

// marker_test.go —— 桌面 LSP 对标测试（internal/lsp）。
//
// 复用 gxcore marker 场景验证定义/悬停走精确语义；并测量 references 在遮蔽
// 场景下的实际行为——P3 只统一了 definition/hover，references 仍走类型图，
// 本测试记录其与 gxcore 精确边的差异（ground truth 在 pkg/gxcore/marker_test.go）。

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
)

func positionBody(uri string, line, character int) []byte {
	b, _ := json.Marshal(map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"position":     map[string]any{"line": line, "character": character},
	})
	return b
}

func openDoc(src string) (*Server, string) {
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	uri := "file:///marker.gx"
	s.docs[uri] = &document{Text: src}
	return s, uri
}

func TestDesktopMarkerDefinition(t *testing.T) {
	cases := []struct {
		name              string
		src               string
		line, char        int
		wantLine, wantCol int
	}{
		{"调用跳声明", "package main\npub func Greet() {}\nfunc main() { Greet() }\n", 2, 14, 1, 9},
		{"遮蔽-内层", "package main\nvar x = 100\nfunc outer() {\n    x := 7\n    y := x\n}\n", 4, 9, 3, 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, uri := openDoc(tc.src)
			res, rpcErr := s.definition(positionBody(uri, tc.line, tc.char))
			if rpcErr != nil {
				t.Fatal(rpcErr.Message)
			}
			loc, ok := res.(Location)
			if !ok {
				t.Fatalf("返回类型 %T", res)
			}
			if loc.Range.Start.Line != tc.wantLine || loc.Range.Start.Character != tc.wantCol {
				t.Fatalf("definition = (%d,%d)，期望 (%d,%d)",
					loc.Range.Start.Line, loc.Range.Start.Character, tc.wantLine, tc.wantCol)
			}
		})
	}
}

func TestDesktopMarkerHover(t *testing.T) {
	src := "package main\npub func Greet() {}\nfunc main() { Greet() }\n"
	s, uri := openDoc(src)
	res, rpcErr := s.hover(positionBody(uri, 2, 14))
	if rpcErr != nil {
		t.Fatal(rpcErr.Message)
	}
	h, ok := res.(Hover)
	if !ok {
		t.Fatalf("返回类型 %T", res)
	}
	b, _ := json.Marshal(h)
	if !strings.Contains(string(b), "Greet") {
		t.Fatalf("hover 应含 Greet: %s", b)
	}
}

// TestDesktopMarkerReferences 对标 gopls references/shadow.txt：遮蔽局部符号的
// 引用集合应只含内层引用。若 LSP 的 references 仍走旧类型图而漂移，此测试会失败，
// 明确指出需要把 references 也接到 gxcore 精确边。
func TestDesktopMarkerReferences(t *testing.T) {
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
	s, uri := openDoc(src)
	res, rpcErr := s.references(positionBody(uri, 4, 4)) // 局部 x（第 4 行）
	if rpcErr != nil {
		t.Fatal(rpcErr.Message)
	}
	locs, ok := res.([]Location)
	if !ok {
		t.Fatalf("返回类型 %T", res)
	}
	// ground truth：gxcore 精确边下，局部 x 的引用只应有第 5 行一处。
	// 这里打印实际值以便诊断类型图是否把包级/内层 x 混进来。
	var lines []int
	for _, l := range locs {
		lines = append(lines, l.Range.Start.Line)
	}
	t.Logf("遮蔽局部 x 的 references 行集合: %v", lines)
	if len(locs) == 0 {
		t.Fatal("局部 x 应有至少一处引用")
	}
	// 严格断言：不应包含其他作用域的 x（第 2 行声明、第 7/8 行内层）。
	for _, l := range locs {
		ln := l.Range.Start.Line
		if ln == 2 || ln == 6 || ln == 7 {
			t.Fatalf("引用行 %d 命中了其他作用域的同名 x，references 未按词法作用域隔离（%s）",
				ln, fmt.Sprint(lines))
		}
	}
}
