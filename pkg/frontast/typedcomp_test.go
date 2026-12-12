package frontast

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// 字节对拍用例：强类型组件契约（func Card(props CardProps)）下，<Card .../>
// 生成 Card(CardProps{...}) 而非老式 scene.Props getter-map。
//
// 同文件场景：compiler.CompileScene 从本文件 token 自收集契约；frontast 用
// ScanPackageContracts(自身源码).Snapshot() 注入，模拟同一行为。
// 跨文件场景：compiler.CompileWithContracts 用兄弟文件预扫描契约；frontast 用
// 同一快照注入。两条路径均要求逐字节一致。
var typedCompCases = []struct {
	name     string
	src      string
	siblings map[string]string
}{
	{"same-file-typed", `package main

type CardProps struct {
	title string
	n     int
}
func Card(props CardProps) *scene.Instance { return nil }
func main() {
	_ = <div><Card title="Gox" n={42}/></div>
}
`, nil},
	{"cross-file-typed", `package main

func main() {
	_ = <div><Card title="Gox" n={42}/></div>
}
`, map[string]string{"card.gx": `package main

type CardProps struct {
	title string
	n     int
}
func Card(props CardProps) *scene.Instance { return nil }
`}},
	{"typed-children", `package main

type CardProps struct {
	title    string
	children any
}
func Card(props CardProps) *scene.Instance { return nil }
func main() {
	_ = <div><Card title="Gox"><span>hi</span></Card></div>
}
`, nil},
	{"typed-sig-field", `package main

type CardProps struct {
	sig count int
}
func Card(props CardProps) *scene.Instance { return nil }
func main() {
	_ = <div><Card count={42}/></div>
}
`, nil},
	{"typed-pub-field", `package main

type CardProps struct {
	pub Title string
	pub N     int
}
func Card(props CardProps) *scene.Instance { return nil }
func main() {
	_ = <div><Card title="Gox" n={42}/></div>
}
`, nil},
	{"typed-expr-attr", `package main

type CardProps struct {
	n int
}
func Card(props CardProps) *scene.Instance { return nil }
func main() {
	x := 3
	_ = <div><Card n={x + 1}/></div>
}
`, nil},
	{"cross-file-defaults", `package main

func main() {
	_ = <div><Card title="Gox"/></div>
}
`, map[string]string{"card.gx": `package main

type CardProps struct {
	title string
	n     int = 9
	flag  bool = true
}
func Card(props CardProps) *scene.Instance { return nil }
`}},
	{"untyped-comp-props", `package main

func Greet(props map[string]any) *scene.Instance { return nil }
func main() {
	_ = <div><Greet name="x"/></div>
}
`, nil},
}

// TestTypedCompLowerParity 强类型组件 JSX 逐字节对拍 compiler。
func TestTypedCompLowerParity(t *testing.T) {
	for _, c := range typedCompCases {
		t.Run(c.name, func(t *testing.T) {
			var res *compiler.Result
			var err error
			scanSources := c.siblings
			if scanSources == nil {
				scanSources = map[string]string{"self.gx": c.src}
			}
			snap := compiler.ScanPackageContracts(scanSources).Snapshot()
			if len(c.siblings) > 0 {
				res, err = compiler.CompileWithContracts(c.name+".gx", c.src, "", compiler.ScanPackageContracts(c.siblings))
			} else {
				res, err = compiler.CompileScene(c.name+".gx", c.src)
			}
			if err != nil {
				t.Fatalf("compiler 编译失败: %v", err)
			}
			got := Print(LowerWithContracts(Parse(c.src), snap))
			if got != res.GoSource {
				t.Errorf("字节对拍不一致\n--- got ---\n%s\n--- want ---\n%s", got, res.GoSource)
			}
		})
	}
}

// TestLowerWithContractsNilCompat LowerWithContracts(snap=nil) 必须与 Lower 完全一致。
func TestLowerWithContractsNilCompat(t *testing.T) {
	for _, c := range typedCompCases {
		t.Run(c.name, func(t *testing.T) {
			a := Print(Lower(Parse(c.src)))
			b := Print(LowerWithContracts(Parse(c.src), nil))
			if a != b {
				t.Errorf("nil 快照兼容性不一致\n Lower=%q\n LowerWithContracts(nil)=%q", a, b)
			}
		})
	}
}

// TestContractSnapshotShape 验证导出快照的字段结构与只读副本语义。
func TestContractSnapshotShape(t *testing.T) {
	src := `package main

type CardProps struct {
	title string
	sig   n int
}
func Card(props CardProps) *scene.Instance { return nil }
`
	snap := compiler.ScanPackageContracts(map[string]string{"card.gx": src}).Snapshot()
	if snap == nil {
		t.Fatal("Snapshot 不应为 nil")
	}
	if got := snap.Comps["Card"]; got != "CardProps" {
		t.Errorf("Comps[Card]=%q, want CardProps", got)
	}
	st := snap.Structs["CardProps"]
	if st == nil || st.Fields["title"] != "string" {
		t.Errorf("Structs[CardProps] 字段表缺失 title: %+v", st)
	}
	if got := snap.SigFields["CardProps"]["n"]; got != "int" {
		t.Errorf("SigFields[CardProps][n]=%q, want int", got)
	}
}

// TestTypedCompRootScene：根 <C/>（组件）直接发射组件调用，不包 scene.Render
// （对齐 compiler.genSceneExpr 的 node.component 分支 / emptyprops 档）。覆盖空
// props 全普通默认值、sig+普通默认值混合、非空 props 三档。
func TestTypedCompRootScene(t *testing.T) {
	cases := []struct{ name, src string }{
		{"root-plain-defaults", `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
type CProps struct {
	width string = "200"
	label string = "x"
}
func C(props CProps) *scene.Instance { return nil }
func main() {
	_ = <C/>
}
`},
		{"root-mixed-defaults", `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
type CProps struct {
	sig title string = "hi"
	width string = "200"
}
func C(props CProps) *scene.Instance { return nil }
func main() {
	_ = <C/>
}
`},
		{"root-nonempty", `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
type CProps struct { title string }
func C(props CProps) *scene.Instance { return nil }
func main() {
	_ = <C title="hi"/>
}
`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Print(Parse(c.src)); got != c.src {
				t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
			res, err := compiler.CompileScene(c.name+".gx", c.src)
			if err != nil {
				t.Fatalf("compiler.CompileScene 失败: %v", err)
			}
			snap := compiler.ScanPackageContracts(map[string]string{"self.gx": c.src}).Snapshot()
			got := Print(LowerWithContracts(Parse(c.src), snap))
			if got != res.GoSource {
				t.Errorf("字节对拍不一致\n got=%q\nwant=%q", got, res.GoSource)
			}
		})
	}
}
