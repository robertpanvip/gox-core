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
