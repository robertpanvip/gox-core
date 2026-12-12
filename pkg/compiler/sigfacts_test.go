package compiler

import (
	"testing"
)

// TestAnalyzeSigFactsDistinguishSameName 验证判据 Oracle 按 (receiver 类型, 字段)
// 判定，同名普通字段不被误标为 sig 字段段——这是收敛判据、消灭名字匹配的核心保证。
func TestAnalyzeSigFactsDistinguishSameName(t *testing.T) {
	src := `package main

type A struct {
    sig x int
}
type B struct {
    x int
}

func f(a A, b B) {
    println(a.x)
    println(b.x)
}
`
	facts := AnalyzeSigFacts(src)
	if !facts.HasSigFields {
		t.Fatal("应当检测到 sig 字段")
	}
	if facts.DeclFields["x"] != "int" {
		t.Errorf("DeclFields[x] = %q, want int", facts.DeclFields["x"])
	}
	// x 标识符出现顺序：0 声明字段名(A)；1 普通字段名(B)；2 a.x 读；3 b.x 读。
	var offs []int
	for _, tk := range New(src).AllTokens() {
		if tk.Kind == Ident && tk.Text == "x" {
			offs = append(offs, tk.Pos.Offset)
		}
	}
	if len(offs) < 4 {
		t.Fatalf("x 出现次数不足: %d", len(offs))
	}
	if !facts.IsSigSeg(offs[2]) {
		t.Errorf("a.x（A 的 sig 字段读，off=%d）应被标注", offs[2])
	}
	if facts.IsSigSeg(offs[3]) {
		t.Errorf("b.x（B 的普通字段，off=%d）不应被标注", offs[3])
	}
	if got := facts.SegType(offs[2]); got != "int" {
		t.Errorf("a.x 元素类型 = %q, want int", got)
	}
}

// TestAnalyzeSigFactsChain 验证链式传播：o.mid.v 只有链尾 v 是 sig 字段时，
// 只有 v 的 offset 被标注，中间段 mid 不被误标。
func TestAnalyzeSigFactsChain(t *testing.T) {
	src := `package main

type Inner struct {
    sig v int
}
type Outer struct {
    mid Inner
}

func f(o Outer) {
    println(o.mid.v)
}
`
	facts := AnalyzeSigFacts(src)
	// 收集读表达式里的 v / mid 字段 offset（声明处的 v 用位置区分）。
	var readV, readMid int
	for _, tk := range New(src).AllTokens() {
		if tk.Kind != Ident {
			continue
		}
		switch tk.Text {
		case "v":
			// 读处的 v 后面紧跟 '\n'（声明处 v 后面是 ' int'）。
			readV = tk.Pos.Offset
		case "mid":
			readMid = tk.Pos.Offset
		}
	}
	t.Logf("readV=%d readMid=%d segs=%v", readV, readMid, facts.FieldSegs)
	if !facts.IsSigSeg(readV) {
		t.Error("链尾 v（sig 字段读）应被标注")
	}
	// 注意：mid 在 Outer 里是普通字段，不应标注；但 readMid 取的是最后一次出现（读处）。
	if facts.IsSigSeg(readMid) {
		t.Error("中间段 mid（普通字段）不应被标注")
	}
}
