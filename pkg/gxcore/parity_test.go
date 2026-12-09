package gxcore

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/goxlsp"
)

// 对拍 goxlsp.Session：同一源码、同一引用位置，gxcore 的 Resolve 目标声明
// 应与 goxlsp.DefinitionAt 给出的声明位置一致（设计文档 §2.3 P1）。
//
// 注意：goxlsp.DefinitionAt 用 SymbolMap（按名首个），gxcore 用词法作用域；
// 无遮蔽的简单用例下两者应一致——这是"精确边不劣于现有 LSP"的下界保证。
// 遮蔽用例以 gxcore 为准（词法作用域更正确），不作相等断言。

// offsetToLineCol0 把字节偏移转成 (0 基 line, 0 基 byte col)。
func offsetToLineCol0(src string, off int) (int, int) {
	line, col := 0, 0
	for i := 0; i < off && i < len(src); i++ {
		if src[i] == '\n' {
			line++
			col = 0
		} else {
			col++
		}
	}
	return line, col
}

func TestParityWithGoxlspDefinition(t *testing.T) {
	cases := []struct {
		name string
		src  string
		ref  string // 要查的引用标识符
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
			a := Parse(tc.src)
			s := Analyze(a)

			// gxcore：找调用处引用（偏移最大的同名 NIdentExpr），取声明节点。
			var ref *Node
			for i := range a.Nodes {
				n := &a.Nodes[i]
				if n.Name == tc.ref && n.Kind == NIdentExpr && (ref == nil || n.Start > ref.Start) {
					ref = n
				}
			}
			if ref == nil {
				t.Fatalf("no %s ref node", tc.ref)
			}
			defID := s.Resolve(ref.ID)
			if defID == NullNodeID {
				t.Fatalf("gxcore did not resolve %s", tc.ref)
			}
			def := a.NodeByID(defID)

			// 声明节点的标识符锚点偏移作为期望定义位置。
			defOff := def.Start
			for _, ci := range def.Children {
				c := &a.Nodes[ci]
				if c.Kind == NIdentExpr && c.Name == tc.ref {
					defOff = c.Start
					break
				}
			}
			defLine, defCol := offsetToLineCol0(tc.src, defOff)

			// goxlsp：在引用标识符内部（起点+1）查 DefinitionAt。
			sess := goxlsp.New()
			sess.SetSource(tc.src)
			refLine, refCol := offsetToLineCol0(tc.src, ref.Start)
			loc := sess.DefinitionAt(refLine, refCol+1)
			if loc == nil {
				t.Fatalf("goxlsp.DefinitionAt(%d,%d) returned nil", refLine, refCol+1)
			}
			if loc.Range.Start.Line != defLine || loc.Range.Start.Character != defCol {
				t.Errorf("definition mismatch: gxcore=(L%d,C%d) goxlsp=(L%d,C%d)",
					defLine, defCol, loc.Range.Start.Line, loc.Range.Start.Character)
			}
		})
	}
}
