package compiler

import (
	"go/ast"
	goparser "go/parser"
	"go/token"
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

// TestTypedCompCallStructure 是评审 P2 要求的结构级断言：不再只靠 strings.Contains
// 判断"产物里出现了 scene.Render / Props{"，而是用 go/parser 解析生成产物，直接
// 校验调用结构与参数归属：
//   - 产物是合法 Go（go/parser 无错）；
//   - 存在 scene.Render(template, slot) 调用，slot 是 func() any 字面量；
//   - slot 体内 return 一个组件调用 Card(PropsLit)（PropsLit 是结构体字面量）；
//   - PropsLit 的键集合与源 <Card .../> 的属性名一一对应（参数归属正确）。
//
// 这是独立语义测试：即使 Compile 与另一条管线共用 emitter 导致对拍"两边一起错"，
// 本测试用 Go 标准库 AST 独立判定生成结构，补上 assertGoParity 的盲区。
func TestTypedCompCallStructure(t *testing.T) {
	cases := []struct {
		name       string
		src        string
		siblings   map[string]string
		wantFields []string // PropsLit 必须包含的键
	}{
		{
			name: "same-file-two-fields",
			src: `package main
type CardProps struct { title string; n int }
func Card(props CardProps) *scene.Instance { return nil }
func main() { _ = <div><Card title="Gox" n={42}/></div> }
`,
			wantFields: []string{"title", "n"},
		},
		{
			name: "cross-file-one-field",
			src:  "package main\nfunc main() { _ = <div><Card title=\"Gox\"/></div> }\n",
			siblings: map[string]string{"card.gx": `package main
type CardProps struct { title string }
func Card(props CardProps) *scene.Instance { return nil }
`},
			wantFields: []string{"title"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, err := CompileWithContracts("main.gx", c.src, syntaxapi.DefaultModule, ScanPackageContracts(c.siblings))
			if err != nil {
				t.Fatalf("编译失败: %v", err)
			}
			fset := token.NewFileSet()
			file, err := goparser.ParseFile(fset, "out.go", res.GoSource, goparser.AllErrors)
			if err != nil {
				t.Fatalf("产物不是合法 Go: %v\n%s", err, res.GoSource)
			}
			render := findSceneRenderCall(file)
			if render == nil {
				t.Fatalf("未找到 scene.Render 调用:\n%s", res.GoSource)
			}
			if len(render.Args) != 2 {
				t.Fatalf("scene.Render 实参数=%d, want 2", len(render.Args))
			}
			// 第二实参须是 func() any 字面量。
			slot, ok := render.Args[1].(*ast.FuncLit)
			if !ok {
				t.Fatalf("scene.Render 第二实参类型=%T, want *ast.FuncLit", render.Args[1])
			}
			// slot 体内 return 组件调用，且该调用有 1 个结构体字面量实参（props）。
			props := findReturnedPropsLit(slot)
			if props == nil {
				t.Fatalf("slot 体内未找到组件调用的结构体字面量实参:\n%s", res.GoSource)
			}
			got := map[string]bool{}
			for _, elt := range props.Elts {
				kv, ok := elt.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				if id, ok := kv.Key.(*ast.Ident); ok {
					got[id.Name] = true
				}
			}
			for _, w := range c.wantFields {
				if !got[w] {
					t.Errorf("props 字面量缺少字段 %q（参数归属错误），got=%v", w, got)
				}
			}
		})
	}
}

// findSceneRenderCall 在文件 AST 中找 scene.Render(...) 调用。
func findSceneRenderCall(file *ast.File) *ast.CallExpr {
	var found *ast.CallExpr
	ast.Inspect(file, func(n ast.Node) bool {
		if found != nil {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Render" {
			return true
		}
		if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "scene" {
			found = call
			return false
		}
		return true
	})
	return found
}

// findReturnedPropsLit 在 slot 函数体里找 return <callee>(<structLit>) 的结构体字面量实参。
func findReturnedPropsLit(slot *ast.FuncLit) *ast.CompositeLit {
	var found *ast.CompositeLit
	ast.Inspect(slot.Body, func(n ast.Node) bool {
		if found != nil {
			return false
		}
		ret, ok := n.(*ast.ReturnStmt)
		if !ok || len(ret.Results) != 1 {
			return true
		}
		call, ok := ret.Results[0].(*ast.CallExpr)
		if !ok || len(call.Args) != 1 {
			return true
		}
		if lit, ok := call.Args[0].(*ast.CompositeLit); ok {
			found = lit
			return false
		}
		return true
	})
	return found
}
