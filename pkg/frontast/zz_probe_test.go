package frontast

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// 临时探针：固化三项长尾的 compiler WANT 与 frontast GOT 差距。
func TestProbeLongTails(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"selector-computed", `package main
type P struct { sig a string; sig b string }
type Q struct { sig v string }
func main() {
	p := P{a: "x", b: "y"}
	q := Q{v: p.a + p.b}
	_ = q
}
`},
		{"genD-ptr", `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
type Style struct {
	a string = "A"
	b string = "B"
	c string = "C"
	d string = "D"
	e string = "E"
	f string = "F"
}
func C(props *Style) *scene.Instance { return nil }
func main() {
	_ = C(Style{a: "1"})
}
`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, err := compiler.CompileScene(c.name+".gx", c.src)
			if err != nil {
				t.Fatalf("compiler 失败: %v", err)
			}
			got := Print(LowerWithProject(Parse(c.src), nil, nil))
			if got == res.GoSource {
				t.Logf("=== %s: MATCH ===", c.name)
			} else {
				t.Logf("=== %s: DIFF ===\n--- WANT(compiler) ---\n%s\n--- GOT(frontast) ---\n%s", c.name, res.GoSource, got)
			}
		})
	}
}
