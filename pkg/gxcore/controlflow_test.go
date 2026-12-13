package gxcore

// controlflow_test.go —— 控制流符号高亮守门（docs/24 §10.10）。
// 对标 gopls highlight.txt：for/break/continue 成对高亮，嵌套循环按最近
// 包围的 for 归组、不串层。

import "testing"

const cfSrc = `package main

func f() {
    for i := 0; i < 3; i++ {
        if i > 1 {
            break
        }
        continue
    }
}
`

// TestControlFlowSingleLoop 单层循环：for/break/continue 三者互相高亮。
func TestControlFlowSingleLoop(t *testing.T) {
	q := NewQuery(cfSrc)
	for _, c := range []struct{ line, col int }{
		{3, 6},  // for
		{5, 14}, // break
		{7, 10}, // continue
	} {
		rs := q.ControlFlowRange(c.line, c.col)
		if len(rs) != 3 {
			t.Fatalf("光标 (%d,%d) 应高亮 for+break+continue 共 3 处，得到 %d: %+v", c.line, c.col, len(rs), rs)
		}
		wantLines := map[int]bool{3: false, 5: false, 7: false}
		for _, r := range rs {
			if _, ok := wantLines[r.Start.Line]; ok {
				wantLines[r.Start.Line] = true
			}
		}
		for ln, seen := range wantLines {
			if !seen {
				t.Fatalf("光标 (%d,%d) 的高亮缺少 line %d: %+v", c.line, c.col, ln, rs)
			}
		}
	}
}

// TestControlFlowNestedIsolation 嵌套循环：内层 break 不关联外层 for/continue。
func TestControlFlowNestedIsolation(t *testing.T) {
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
	q := NewQuery(src)
	// 外层 break（缩进 8，line4）
	outer := q.ControlFlowRange(4, 10)
	if len(outer) != 2 {
		t.Fatalf("外层 break 应高亮 外层for+break 共 2 处，得到 %d: %+v", len(outer), outer)
	}
	for _, r := range outer {
		if r.Start.Line == 6 { // 内层 continue 不应出现
			t.Fatalf("外层 break 不得牵连内层 continue: %+v", outer)
		}
	}
	// 内层 continue（line6）
	inner := q.ControlFlowRange(6, 14)
	if len(inner) != 2 {
		t.Fatalf("内层 continue 应高亮 内层for+continue 共 2 处，得到 %d: %+v", len(inner), inner)
	}
	for _, r := range inner {
		if r.Start.Line == 4 { // 外层 break 不应出现
			t.Fatalf("内层 continue 不得牵连外层 break: %+v", inner)
		}
	}
}

// TestControlFlowNonControlSymbol 普通变量符号不该命中控制流关联。
func TestControlFlowNonControlSymbol(t *testing.T) {
	q := NewQuery(cfSrc)
	// 光标在 for 头部的变量 i（line3 col9）
	if rs := q.ControlFlowRange(3, 9); rs != nil {
		t.Fatalf("普通变量 i 不应命中控制流关联，得到 %+v", rs)
	}
}
