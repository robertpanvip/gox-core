package goxlsp

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/gxcore"
)

// 对拍：gxcore 精确语义的 Resolve 目标声明位置，应与 goxlsp.DefinitionAt
// （P3 起本地符号也走 gxcore）一致。两消费者同源的回归守卫（docs/24 §2.3 P1）。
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
			a := gxcore.Parse(tc.src)
			s := gxcore.Analyze(a)

			var ref *gxcore.Node
			for i := range a.Nodes {
				n := &a.Nodes[i]
				if n.Name == tc.ref && n.Kind == gxcore.NIdentExpr && (ref == nil || n.Start > ref.Start) {
					ref = n
				}
			}
			if ref == nil {
				t.Fatalf("no %s ref node", tc.ref)
			}
			defID := s.Resolve(ref.ID)
			if defID == gxcore.NullNodeID {
				t.Fatalf("gxcore did not resolve %s", tc.ref)
			}
			def := a.NodeByID(defID)
			defOff := def.Start
			for _, ci := range def.Children {
				c := &a.Nodes[ci]
				if c.Kind == gxcore.NIdentExpr && c.Name == tc.ref {
					defOff = c.Start
					break
				}
			}

			q := gxcore.NewQuery(tc.src)
			d := q.Definition(offsetLine0(tc.src, ref.Start), offsetCol0(tc.src, ref.Start)+1)
			if d == nil {
				t.Fatal("gxcore.Query.Definition returned nil")
			}
			wantLine, wantCol := offsetLine0(tc.src, defOff), offsetCol0(tc.src, defOff)
			if d.Loc.Line != wantLine || d.Loc.Col != wantCol {
				t.Fatalf("Query.Definition=(L%d,C%d), want (L%d,C%d)", d.Loc.Line, d.Loc.Col, wantLine, wantCol)
			}

			sess := New()
			sess.SetSource(tc.src)
			loc := sess.DefinitionAt(offsetLine0(tc.src, ref.Start), offsetCol0(tc.src, ref.Start)+1)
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
