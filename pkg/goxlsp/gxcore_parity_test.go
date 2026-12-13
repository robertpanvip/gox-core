package goxlsp

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/gxcore"
)

// 对拍：gxcore 精确语义的 Resolve 目标声明位置，应与 goxlsp.DefinitionAt
// （P3 起本地符号也走 gxcore）一致。两消费者同源的回归守卫（docs/24 §2.3 P1）。
//
// gxcore 自建 AST 已删除，语义权威为 compiler 叶：NodeID = 标识符叶字节偏移 +1
// （0 留给 Null）。引用位置取源码中该名字最后一次出现（声明在前、调用在后），
// 经公开的 Analyze/Resolve 得到声明偏移，独立于 Query.Definition，保持对拍强度。
func TestParityWithGxcoreDefinition(t *testing.T) {
	cases := []struct {
		name string
		src  string
		ref  string
	}{
		{
			name: "function call",
			src: `package main

pub func Greet(name string) string { return name }

func main() {
    let x = Greet("hi")
}
`,
			ref: "Greet",
		},
		{
			name: "function in same block",
			src: `func A() {}
func B() { A() }
`,
			ref: "A",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			refOff := strings.LastIndex(tc.src, tc.ref)
			if refOff < 0 {
				t.Fatalf("no %s ref in src", tc.ref)
			}
			s := gxcore.Analyze(tc.src)
			defID := s.Resolve(gxcore.NodeID(refOff + 1))
			if defID == gxcore.NullNodeID {
				t.Fatalf("gxcore did not resolve %s", tc.ref)
			}
			defOff := int(defID) - 1 // NodeID = 字节偏移 +1

			q := gxcore.NewQuery(tc.src)
			d := q.Definition(offsetLine0(tc.src, refOff), offsetCol0(tc.src, refOff)+1)
			if d == nil {
				t.Fatal("gxcore.Query.Definition returned nil")
			}
			wantLine, wantCol := offsetLine0(tc.src, defOff), offsetCol0(tc.src, defOff)
			if d.Loc.Line != wantLine || d.Loc.Col != wantCol {
				t.Fatalf("Query.Definition=(L%d,C%d), want (L%d,C%d)", d.Loc.Line, d.Loc.Col, wantLine, wantCol)
			}

			sess := New()
			sess.SetSource(tc.src)
			loc := sess.DefinitionAt(offsetLine0(tc.src, refOff), offsetCol0(tc.src, refOff)+1)
			if loc == nil {
				t.Fatal("DefinitionAt returned nil")
			}
			if loc.Range.Start.Line != wantLine || loc.Range.Start.Character != wantCol {
				t.Fatalf("DefinitionAt=(L%d,C%d), want (L%d,C%d)",
					loc.Range.Start.Line, loc.Range.Start.Character, wantLine, wantCol)
			}
		})
	}
}

func offsetLine0(src string, off int) int {
	line := 0
	for i := 0; i < off && i < len(src); i++ {
		if src[i] == '\n' {
			line++
		}
	}
	return line
}

func offsetCol0(src string, off int) int {
	col := 0
	for i := 0; i < off && i < len(src); i++ {
		if src[i] == '\n' {
			col = 0
		} else {
			col++
		}
	}
	return col
}
