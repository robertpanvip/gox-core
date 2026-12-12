package frontast

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// JSX <For> 档字节对拍（对齐 compiler.forTokens / forGetterOf）：
//   - each={xs} render lambda `(v) => <JSX>` → OpFor{Slot:N} +
//     scene.ForGetterOfSignal[T](func() []T{return xs}, key, render)
//   - 元素类型：render 显式注解 > each 根标识符的切片元素类型 > any；
//   - key comparable 时用 ForGetterOfSignalTyped[T,K] 零装箱工厂；
//   - render body JSX 递归降级，item 读 {v} → v()（sig 依赖）；sig each 读补 ()。
// 逃逸（item 进组件 props）、map/string each、嵌套 For item 字段归边界。
var jsxForCases = []struct{ name, src string }{
	{"f-local-int", "package main\nfunc main() { xs := []int{1,2}; _ = <ul><For each={xs}>{(v) => <li>{v}</li>}</For></ul>; _ = xs }\n"},
	{"f-local-string", "package main\nfunc main() { xs := []string{\"a\"}; _ = <ul><For each={xs}>{(v) => <li>{v}</li>}</For></ul>; _ = xs }\n"},
	{"f-param", "package main\nfunc f(xs []int) any { return <ul><For each={xs}>{(v) => <li>{v}</li>}</For></ul> }\nfunc main() { _ = f(nil) }\n"},
	{"f-explicit-type", "package main\nfunc main() { xs := []int{1}; _ = <ul><For each={xs}>{(v int) => <li>{v}</li>}</For></ul>; _ = xs }\n"},
	{"f-with-key", "package main\nfunc main() { xs := []int{1}; _ = <ul><For each={xs} key={(v) => v}>{(v) => <li>{v}</li>}</For></ul>; _ = xs }\n"},
	{"f-key-string", "package main\nfunc main() { xs := []string{\"a\"}; _ = <ul><For each={xs} key={(s) => s}>{(v) => <li>{v}</li>}</For></ul>; _ = xs }\n"},
	{"f-static-body", "package main\nfunc main() { xs := []int{1}; _ = <ul><For each={xs}>{(v) => <li>hi</li>}</For></ul>; _ = xs }\n"},
	{"f-nested-attr", "package main\nfunc main() { xs := []int{1}; _ = <ul><For each={xs}>{(v) => <li class=\"x\">{v}</li>}</For></ul>; _ = xs }\n"},
	{"f-two-attrs", "package main\nfunc main() { xs := []int{1}; _ = <ul><For each={xs}>{(v) => <li class=\"a\" id=\"b\">{v}</li>}</For></ul>; _ = xs }\n"},
	{"f-item-field", "package main\ntype Row struct { id int }\nfunc main() { xs := []Row{}; _ = <ul><For each={xs}>{(r) => <li>{r.id}</li>}</For></ul>; _ = xs }\n"},
	{"f-style-body", "package main\nfunc main() { xs := []int{1}; _ = <ul><For each={xs}>{(v) => <li style={{ color: \"red\" }}>{v}</li>}</For></ul>; _ = xs }\n"},
	{"f-cond-body", "package main\nfunc main() { xs := []int{1}; _ = <ul><For each={xs}>{(v) => <li>{if v > 1 { <b>x</b> }}</li>}</For></ul>; _ = xs }\n"},
	{"f-root-for", "package main\nfunc main() { xs := []int{1}; _ = <For each={xs}>{(v) => <li>{v}</li>}</For>; _ = xs }\n"},
	{"f-sig-each", "package main\nfunc main() { sig xs = []int{1}; _ = <ul><For each={xs}>{(v) => <li>{v}</li>}</For></ul>; _ = xs }\n"},
	// typed key：元素类型 pub 降级（User→p_User）+ key 字段链推断（u.id→int）→ 零装箱快路径。
	{"f-typed-key", "package main\nimport scene \"github.com/robertpanvip/gox-core/runtime/scene\"\ntype User struct { id int; name string }\nfunc main() {\nsig users = []User{{1,\"Tom\"}}\n_ = <ul><For each={users} key={(u) => u.id}>{(u User) => <li>{u.name}</li>}</For></ul>\n}\n"},
}

func TestJSXForRoundTrip(t *testing.T) {
	for _, c := range jsxForCases {
		t.Run(c.name, func(t *testing.T) {
			if got := Print(Parse(c.src)); got != c.src {
				t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
		})
	}
}

func TestJSXForLowerParity(t *testing.T) {
	for _, c := range jsxForCases {
		t.Run(c.name, func(t *testing.T) {
			res, err := compiler.Compile(c.name+".gx", c.src)
			if err != nil {
				t.Fatalf("compiler.Compile 失败: %v", err)
			}
			got := Print(Lower(Parse(c.src)))
			if got != res.GoSource {
				t.Errorf("字节对拍不一致\n got=%q\nwant=%q", got, res.GoSource)
			}
		})
	}
}

// TestJSXForEscapeParity：<For> item 逃逸回退 ForGetterOf（值快照）。
// item 进组件的「非 sig 字段」props 时，组件挂载时只求值一次，item sig 无法驱动，
// 回退 ForGetterOf[T]（值参数 func(u T) + props 值快照 u.name）。sig 字段本身是
// getter、保鲜，不算逃逸（item 进 sig 字段 props 的 Computed 包装）。两档对拍。
func TestJSXForEscapeParity(t *testing.T) {
	cases := []struct{ name, src string }{
		{"escape-plain", `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
type User struct { id int; name string }
type CardProps struct { name string }
func Card(props CardProps) *scene.Instance { return nil }
func main() {
	sig users = []User{{1,"Tom"}}
	_ = <ul><For each={users} key={(u) => u.id}>{(u User) => <li><Card name={u.name}/></li>}</For></ul>
}
`},
		{"escape-sigfield", `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
type User struct { id int; name string }
type CardProps struct { sig name string }
func Card(props CardProps) *scene.Instance { return nil }
func main() {
	sig users = []User{{1,"Tom"}}
	_ = <ul><For each={users} key={(u) => u.id}>{(u User) => <li><Card name={u.name}/></li>}</For></ul>
}
`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Print(Parse(c.src)); got != c.src {
				t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
			res, err := compiler.CompileScene("for-escape.gx", c.src)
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
