package frontast

import (
	"strings"
	"testing"
)

// TestEmitterJSXForParity 对齐 compiler.forTokens：<For> → OpFor + ForGetterOf* 工厂。
// 覆盖元素类型推断（局部/参数/sig/显式注解）、key（含 comparable 零装箱快路径）、
// render body 递归降级、item sig 读补 ()、嵌套 For。
func TestEmitterJSXForParity(t *testing.T) {
	cases := []struct{ name, src string }{
		{"local-int", "package main\nfunc main() { xs := []int{1,2}; _ = <ul><For each={xs}>{(v) => <li>{v}</li>}</For></ul>; _ = xs }\n"},
		{"local-string", "package main\nfunc main() { xs := []string{\"a\"}; _ = <ul><For each={xs}>{(v) => <li>{v}</li>}</For></ul>; _ = xs }\n"},
		{"param", "package main\nfunc f(xs []int) any { return <ul><For each={xs}>{(v) => <li>{v}</li>}</For></ul> }\nfunc main() { _ = f(nil) }\n"},
		{"explicit-type", "package main\nfunc main() { xs := []int{1}; _ = <ul><For each={xs}>{(v int) => <li>{v}</li>}</For></ul>; _ = xs }\n"},
		{"sig-each", "package main\nsig xs = []int{1}; func main() { _ = <ul><For each={xs}>{(v) => <li>{v}</li>}</For></ul>; _ = xs }\n"},
		{"with-key", "package main\nfunc main() { xs := []int{1}; _ = <ul><For each={xs} key={(v) => v}>{(v) => <li>{v}</li>}</For></ul>; _ = xs }\n"},
		{"nested", "package main\nfunc main() { xs := []int{1}; _ = <ul><For each={xs}>{(v) => <li><For each={xs}>{(w) => <b>{w}</b>}</For></li>}</For></ul>; _ = xs }\n"},
		{"root-for", "package main\nfunc main() { xs := []int{1}; _ = <For each={xs}>{(v) => <li>{v}</li>}</For>; _ = xs }\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { assertGoParity(t, c.src) })
	}
}

// TestEmitterJSXIfDirectiveParity 对齐 compiler.ifdirective：if/else-if/else 属性指令
// → OpBranch + BranchGetter。覆盖原生/组件分支、else-if、Fragment 根、属性共存、
// 表达式形态（比较/逻辑/sig 补 ()）、嵌套。指令属性绝不作为普通属性/Props 传递。
func TestEmitterJSXIfDirectiveParity(t *testing.T) {
	sceneImp := "import scene \"github.com/robertpanvip/gox-core/runtime/scene\"\n"
	compDecls := "func Loading(props scene.Props) *scene.Instance{return nil}\nfunc Content(props scene.Props) *scene.Instance{return nil}\n"
	cases := []struct{ name, src string }{
		{"native", "package main\nsig show = true\nfunc main() { _ = <div><span if={show}>yes</span><b else>no</b></div> }\n"},
		{"component", "package main\nsig n = 1\nfunc main() { _ = <div><A if={n == 1} /><B else /></div> }\n"},
		{"single-no-else", "package main\nsig ok = true\nfunc main() { _ = <div><span if={ok}>yes</span></div> }\n"},
		{"expr-logic", "package main\nsig a = 1\nsig b = 2\nfunc main() { _ = <div><span if={a > 0 && b < 5}>yes</span><b else>no</b></div> }\n"},
		{"keeps-other-attr", "package main\nsig ok = true\nfunc main() { _ = <div><span if={ok} class=\"a\">yes</span><b else>no</b></div> }\n"},
		{"fragment-root", "package main\n" + sceneImp + compDecls + "func main() { var loading=true; _ = <><Loading if={loading} /><Content else /></> }\n"},
		{"nested", "package main\nsig outer = true\nsig inner = true\nfunc main() { _ = <div><span if={outer}><b if={inner}>x</b><i else>y</i></span><em else>z</em></div> }\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assertGoParity(t, c.src)
			// 指令属性绝不作为普通属性/Props 传递。
			got := GenerateGoFromTree(Parse(c.src))
			for _, forbid := range []string{`Key:"if"`, `Key:"else"`, `Key:"else-if"`, `"if":`, `"else":`} {
				if strings.Contains(got, forbid) {
					t.Errorf("if 指令不应作为普通属性/Props 传递，产物含 %q：\n%s", forbid, got)
				}
			}
		})
	}
}

// TestEmitterJSXForIfReadOnly 确认 For/if/Fragment 降级不污染树：Print(Parse(src)) 恒等。
func TestEmitterJSXForIfReadOnly(t *testing.T) {
	for _, src := range []string{
		"package main\nfunc main() { xs := []int{1}; _ = <ul><For each={xs}>{(v) => <li>{v}</li>}</For></ul>; _ = xs }\n",
		"package main\nsig show = true\nfunc main() { _ = <div><span if={show}>yes</span><b else>no</b></div> }\n",
		"package main\nsig ok=true\nfunc main() { _ = <><A if={ok}/><B else/></> }\n",
	} {
		root := Parse(src)
		before := Print(root)
		_ = GenerateGoFromTree(root)
		if got := Print(root); got != before {
			t.Errorf("降级污染了树：\n got=%q\nwant=%q", got, before)
		}
		if got := Print(Parse(src)); got != src {
			t.Errorf("round-trip 有损：\n got=%q\nwant=%q", got, src)
		}
	}
}

// TestEmitterJSXCondTreeShape 断言建树期已把 if 指令聚合成 JsxChildCond，
// 且指令属性从分支元素剔除（信息长在树上，emit 只读旁挂）。
func TestEmitterJSXCondTreeShape(t *testing.T) {
	src := "package main\nsig ok = true\nfunc main() { _ = <div><span if={ok} class=\"a\">yes</span><b else>no</b></div> }\n"
	var cond *JsxCond
	walk(Parse(src), func(n *Node) bool {
		if n.Kind == NJsx && n.JsxInfo != nil {
			for _, c := range n.JsxInfo.ElemChildren() {
				if c.Kind == JsxChildCond {
					cond = c.Cond
				}
			}
		}
		return true
	})
	if cond == nil {
		t.Fatal("未聚合出 JsxChildCond")
	}
	if len(cond.Branches) != 2 {
		t.Fatalf("分支数=%d want=2", len(cond.Branches))
	}
	if cond.Branches[0].Test != "ok" || cond.Branches[1].Test != "" {
		t.Errorf("分支 test 错误：%+v", cond.Branches)
	}
	// 指令属性已剔除，class 保留。
	first := cond.Branches[0].Children[0].Node
	for _, a := range first.ElemAttrs() {
		if a.Name == "if" || a.Name == "else" {
			t.Errorf("指令属性未被剔除：%s", a.Name)
		}
	}
	if len(first.ElemAttrs()) != 1 || first.ElemAttrs()[0].Name != "class" {
		t.Errorf("普通属性未保留：%+v", first.ElemAttrs())
	}
}
