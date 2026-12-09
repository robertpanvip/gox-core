package lsp

// document_highlight_marker_test.go —— documentHighlight 对标 gopls highlight/*.txt。
//
// gopls 的 highlight 测试用 hiloc(name,"tok",kind) + highlightall 标记：光标处
// 符号的高亮集合应覆盖同词法符号的所有出现，kind 区分 write(声明/赋值) 与
// read(使用)。references/definition/hover 在 P3/P4 已改走 gxcore 精确语义边，
// 但 documentHighlight 漏改、仍走旧类型图——遮蔽场景会混入其他作用域同名符号。
// 本文件锁定本地符号高亮走 gxcore 精确边后的行为（ground truth 在 gxcore）。

import (
	"io"
	"strings"
	"testing"
)

// colOf 返回 tok 在线 line 第 nth 次出现的 UTF-8 字节列（1 基 nth）。
func colOf(line, tok string, nth int) int {
	off := 0
	for n := 0; n < nth; n++ {
		idx := strings.Index(line[off:], tok)
		if idx < 0 {
			return -1
		}
		off += idx
		if n == nth-1 {
			return off
		}
		off += len(tok)
	}
	return -1
}

func docHighlightAt(t *testing.T, s *Server, uri string, line, char int) []DocumentHighlight {
	t.Helper()
	res, rpcErr := s.documentHighlight(positionBody(uri, line, char))
	if rpcErr != nil {
		t.Fatal(rpcErr.Message)
	}
	hs, ok := res.([]DocumentHighlight)
	if !ok {
		t.Fatalf("documentHighlight 返回类型 %T", res)
	}
	return hs
}

func TestDesktopMarkerDocumentHighlightShadowing(t *testing.T) {
	// 对标 gopls highlight.txt / references/shadow.txt：局部遮蔽变量 x 的高亮
	// 只应含本作用域的声明(write) + 唯一引用(read)，不得混入包级或更内层同名 x。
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
	lines := strings.Split(src, "\n")
	declCol := colOf(lines[4], "x", 1) // 行4 局部 x 声明
	hs := docHighlightAt(t, s, uri, 4, declCol)

	if len(hs) != 2 {
		t.Fatalf("遮蔽局部 x 高亮应恰 2 处（声明+引用），得到 %d: %+v", len(hs), hs)
	}
	seen := map[int]int{} // line -> kind
	for _, h := range hs {
		seen[h.Range.Start.Line] = h.Kind
		ln := h.Range.Start.Line
		if ln != 4 && ln != 5 {
			t.Fatalf("高亮混入其他作用域同名 x @ line %d（类型图未隔离）: %+v", ln, hs)
		}
	}
	if k, ok := seen[4]; !ok || k != 3 {
		t.Fatalf("声明行 4 应高亮为 write(3)，得到 kind=%d (存在=%v)", k, ok)
	}
	if k, ok := seen[5]; !ok || k != 2 {
		t.Fatalf("引用行 5 应高亮为 read(2)，得到 kind=%d (存在=%v)", k, ok)
	}
}

func TestDesktopMarkerDocumentHighlightFromReference(t *testing.T) {
	// gopls highlight：从任意引用处发起，也应解析到同一声明并高亮声明+全部引用。
	src := `package main

func A() {}
func B() { A(); A() }
`
	s, uri := openDoc(src)
	lines := strings.Split(src, "\n")
	// 行3 第二次 A() 调用：第 2 次出现的 A
	callCol := colOf(lines[3], "A", 2)
	hs := docHighlightAt(t, s, uri, 3, callCol)

	if len(hs) != 3 {
		t.Fatalf("从引用发起应高亮 声明+2 调用共 3 处，得到 %d: %+v", len(hs), hs)
	}
	// 声明行 2 标 write(3)，两处调用行 3 标 read(2)（gopls highlightall 语义）。
	kinds := map[int]int{}
	for _, h := range hs {
		ln := h.Range.Start.Line
		if ln != 2 && ln != 3 {
			t.Fatalf("高亮行 = %d, want 2 或 3", ln)
		}
		kinds[ln] = h.Kind
	}
	if kinds[2] != 3 {
		t.Fatalf("声明行 2 应为 write(3)，得到 %d", kinds[2])
	}
	if kinds[3] != 2 {
		t.Fatalf("调用行 3 应为 read(2)，得到 %d", kinds[3])
	}
}

func TestDesktopMarkerDocumentHighlightMiss(t *testing.T) {
	// gopls：光标落在非标识符/未解析处，高亮应为空（不误高亮整行）。
	src := "package main\n\nfunc main() { unknown() }\n"
	s, uri := openDoc(src)
	hs := docHighlightAt(t, s, uri, 0, 0) // package 关键字
	if len(hs) != 0 {
		t.Fatalf("关键字处高亮应为空，得到 %+v", hs)
	}
}

// TestDesktopHighlightControlFlow 对标 gopls highlight.txt：光标在 break 上应
// 高亮 for + break + continue 三处（kind=1 text）；嵌套循环不串层。
func TestDesktopHighlightControlFlow(t *testing.T) {
	src := `package main

func f() {
    for i := 0; i < 3; i++ {
        if i > 1 {
            break
        }
        continue
    }
}
`
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	uri := "file:///cf.gx"
	s.docs[uri] = &document{Text: src, SymbolsDirty: true}
	lines := strings.Split(src, "\n")
	breakCol := colOf(lines[5], "break", 1)
	hs := docHighlightAt(t, s, uri, 5, breakCol)
	if len(hs) != 3 {
		t.Fatalf("break 高亮应含 for+break+continue 共 3 处，得到 %d: %+v", len(hs), hs)
	}
	wantLines := map[int]bool{3: false, 5: false, 7: false}
	for _, h := range hs {
		if h.Kind != 1 {
			t.Fatalf("控制流高亮 kind 应为 text(1)，得到 %d", h.Kind)
		}
		if _, ok := wantLines[h.Range.Start.Line]; ok {
			wantLines[h.Range.Start.Line] = true
		}
	}
	for ln, seen := range wantLines {
		if !seen {
			t.Fatalf("缺少 line %d 的高亮: %+v", ln, hs)
		}
	}
}

// TestDesktopHighlightControlFlowNested 嵌套循环：内层 continue 只高亮内层 for+continue。
func TestDesktopHighlightControlFlowNested(t *testing.T) {
	src := `package main

func f() {
    for i := 0; i < 3; i++ {
        break
        for j := 0; j < 3; j++ {
            continue
        }
    }
}
`
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	uri := "file:///cfn.gx"
	s.docs[uri] = &document{Text: src, SymbolsDirty: true}
	lines := strings.Split(src, "\n")
	contCol := colOf(lines[6], "continue", 1)
	hs := docHighlightAt(t, s, uri, 6, contCol)
	if len(hs) != 2 {
		t.Fatalf("内层 continue 应高亮 2 处，得到 %d: %+v", len(hs), hs)
	}
	for _, h := range hs {
		if h.Range.Start.Line == 4 {
			t.Fatalf("内层 continue 不得牵连外层 break: %+v", hs)
		}
	}
}
