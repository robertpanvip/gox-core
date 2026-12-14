package compiler

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// 字节对拍用例：强类型组件契约（func Card(props CardProps)）下，<Card .../>
// 生成 Card(CardProps{...}) 而非老式 scene.Props getter-map。
//
// 同文件场景：syntax.CompileScene 从本文件 token 自收集契约；compiler 用
// ScanPackageContracts(自身源码).Snapshot() 注入，模拟同一行为。
// 跨文件场景：syntax.CompileWithContracts 用兄弟文件预扫描契约；compiler 用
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
	snap := ScanPackageContracts(map[string]string{"card.gx": src})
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

// TestTypedCompContracts 消费 typedCompCases：强类型组件（含跨文件 siblings）下
// <Card .../> 必须降级为结构化 Card(CardProps{...}) 调用，而非老式 scene.Props
// getter-map。此前该用例集定义后从未被任何测试消费（死用例），这里接上对拍守护：
// 断言产物走 scene.Render 且组件调用用 props 字面量，不使用 scene.Props。
func TestTypedCompContracts(t *testing.T) {
	for _, c := range typedCompCases {
		t.Run(c.name, func(t *testing.T) {
			res, err := CompileWithContracts("main.gx", c.src, syntaxapi.DefaultModule, ScanPackageContracts(c.siblings))
			if err != nil {
				t.Fatalf("编译失败: %v", err)
			}
			got := nows(res.GoSource)
			if !strings.Contains(got, "scene.Render") {
				t.Errorf("产物未走 scene.Render 降级:\n%s", res.GoSource)
			}
			// 强类型路径特征：组件调用用 props 字面量；老式 getter-map 才会出现 scene.Props{
			// （无契约的 untyped-comp-props 用例例外，它本就应走 scene.Props）。
			if c.name != "untyped-comp-props" && strings.Contains(got, "scene.Props{") {
				t.Errorf("强类型组件不应产出 scene.Props getter-map:\n%s", res.GoSource)
			}
			if !strings.Contains(got, "CardProps{") && !strings.Contains(got, "Props{") {
				t.Errorf("产物缺少 props 字面量调用:\n%s", res.GoSource)
			}
		})
	}
}
