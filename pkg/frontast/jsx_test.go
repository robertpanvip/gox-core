package frontast

// JSX 静态档降级测试：原生元素 + 静态字符串/bool 属性 + 文本子节点 +
// 嵌套元素 + 自闭合 + 插值 {expr}（OpDynChild + getter 闭包）→
// scene.Render(scene.Template{...}) opcode 模板。与 compiler.transformJSXScene 字节对拍。
//
// 覆盖边界：插值 expr 含 sig 变量/字段读（编译器补 `()`，需 sig 表 ctx）、
// 事件 on*、style 对象、组件 <Card>、<For>/条件、ref、可选属性 ?= 等依赖 ctx
// 的形态保留原文或不对拍，不计入下面的静态档用例。

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

func TestJSXRoundTrip(t *testing.T) {
	cases := []string{
		"package main\nfunc main() { _ = <div>hello</div> }\n",
		"package main\nfunc main() { _ = <div class=\"a\"><span>hi</span></div> }\n",
		"package main\nfunc main() { n := \"x\"; _ = <div>{n}</div>; _ = n }\n",
		"package main\nfunc main() { _ = <div><br/><span>x</span></div> }\n",
	}
	for _, src := range cases {
		if got := Print(Parse(src)); got != src {
			t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, src)
		}
	}
}

// TestJSXStaticStructure 验证 JSX token 建成 NPunct 叶子（Tok.Kind==JSX），
// 且 Parse→Lower 后原文被 opcode 模板替换、scene import 被注入。
func TestJSXStaticStructure(t *testing.T) {
	src := "package main\nfunc main() { _ = <div>hello</div> }\n"
	root := Parse(src)
	jsxCount := 0
	walk(root, func(n *Node) bool {
		if (n.Kind == NPunct || n.Kind == NJsx) && n.Tok.Kind == compiler.JSX {
			jsxCount++
		}
		return true
	})
	if jsxCount != 1 {
		t.Fatalf("期望 1 个 JSX 叶子，实际 %d", jsxCount)
	}
	lower := Print(Lower(Parse(src)))
	if !containsStr(lower, "scene.Render(scene.Template{Ops:[]scene.Op{") {
		t.Errorf("未生成 scene opcode 模板：%q", lower)
	}
	if !containsStr(lower, `import "github.com/robertpanvip/gox-core/runtime/scene"`) {
		t.Errorf("未注入 scene import：%q", lower)
	}
	if containsStr(lower, "<div>") {
		t.Errorf("JSX 原文残留：%q", lower)
	}
}

func containsStr(s, sub string) bool {
	if len(sub) == 0 {
		return true
	}
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// TestJSXStaticLowerParity 静态 JSX 与 compiler.Compile 字节对拍。
func TestJSXStaticLowerParity(t *testing.T) {
	cases := []struct{ name, src string }{
		{"text", "package main\nfunc main() { _ = <div>hello</div> }\n"},
		{"attr-string", "package main\nfunc main() { _ = <div class=\"a\"><span>hi</span></div> }\n"},
		{"attr-multi", "package main\nfunc main() { _ = <div fontSize=\"12\" disabled>hi</div> }\n"},
		{"self-close", "package main\nfunc main() { _ = <div><br/><span>x</span></div> }\n"},
		{"two-attrs", "package main\nfunc main() { _ = <div class=\"a\" id=\"b\">hello world</div> }\n"},
		{"existing-import", "package main\nimport scene \"github.com/robertpanvip/gox-core/runtime/scene\"\nfunc main() { _ = <div>x</div>; _ = scene.Props{} }\n"},
		{"escaped-attr", "package main\nfunc main() { s := \"a<b\"; _ = <div title=\"say \\\"hi\\\"\">t</div>; _ = s }\n"},
		{"kebab-attr", "package main\nfunc main() { _ = <div data-role=\"x\" background-color=\"y\">t</div> }\n"},
		{"empty-elem", "package main\nfunc main() { _ = <div></div> }\n"},
		{"unicode", "package main\nfunc main() { _ = <div title=\"中文\">你好</div> }\n"},
		{"single-quote", "package main\nfunc main() { _ = <div title='single'>t</div> }\n"},
		{"multiline-text", "package main\nfunc main() { _ = <div>line1\nline2</div> }\n"},
		{"deep-nest", "package main\nfunc main() { _ = <div><a><b><i>x</i></b></a></div> }\n"},
		{"two-elems", "package main\nfunc main() { a := <div>x</div>; b := <span>y</span>; _, _ = a, b }\n"},
		{"return", "package main\nfunc f() any { return <div>ret</div> }\nfunc main() { _ = f() }\n"},
		{"spaced-text", "package main\nfunc main() { _ = <div>  spaced  </div> }\n"},
	}
	for _, c := range cases {
		res, err := compiler.Compile(c.name+".gx", c.src)
		if err != nil {
			t.Errorf("[%s] compiler 报错：%v", c.name, err)
			continue
		}
		got := Print(Lower(Parse(c.src)))
		if got != res.GoSource {
			t.Errorf("[%s] 字节不对拍\n got =%q\nwant=%q", c.name, got, res.GoSource)
		}
	}
}

// TestJSXInterpLowerParity JSX 插值档与 compiler.Compile 字节对拍：
// {expr} → OpDynChild{Slot:N} + func() any{ return expr } getter；文本与插值交错、
// 多插值 slot 递增、嵌套元素内插值、expr 含字符串内花括号。
func TestJSXInterpLowerParity(t *testing.T) {
	cases := []struct{ name, src string }{
		{"ident", "package main\nfunc main() { n := 5; _ = <div>{n}</div>; _ = n }\n"},
		{"selector", "package main\ntype P struct{ name string }\nfunc main() { p := P{name:\"x\"}; _ = <div>{p.name}</div> }\n"},
		{"binary", "package main\nfunc main() { a := 1; b := 2; _ = <div>{a+b}</div>; _, _ = a,b }\n"},
		{"mixed", "package main\nfunc main() { _ = <div>预{1}后</div> }\n"},
		{"index", "package main\nfunc main() { xs := []int{1}; _ = <div>{xs[0]}</div> }\n"},
		{"call", "package main\nfunc g() int { return 1 }\nfunc main() { _ = <div>{g()}</div> }\n"},
		{"multi", "package main\nfunc main() { a:=1; b:=2; _ = <div>{a}{b}</div>; _,_=a,b }\n"},
		{"nested-interp", "package main\nfunc main() { n:=1; _ = <div><span>{n}</span></div> }\n"},
		{"brace-in-str", "package main\nfunc main() { _ = <div>{\"a}b\"}</div> }\n"},
		{"paren-expr", "package main\nfunc main() { a:=1; _ = <div>{(a)}</div>; _=a }\n"},
		{"map-lit", "package main\nfunc main() { _ = <div>{map[string]int{\"a\":1}[\"a\"]}</div> }\n"},
	}
	for _, c := range cases {
		res, err := compiler.Compile(c.name+".gx", c.src)
		if err != nil {
			t.Errorf("[%s] compiler 报错：%v", c.name, err)
			continue
		}
		got := Print(Lower(Parse(c.src)))
		if got != res.GoSource {
			t.Errorf("[%s] 字节不对拍\n got =%q\nwant=%q", c.name, got, res.GoSource)
		}
	}
}

// TestJSXRoundTripWithInterp 插值形态的 round-trip 无损（降级前）。
func TestJSXRoundTripWithInterp(t *testing.T) {
	cases := []string{
		"package main\nfunc main() { n := 5; _ = <div>{n}</div>; _ = n }\n",
		"package main\nfunc main() { _ = <div>预{1}后</div> }\n",
		"package main\nfunc main() { sig count int = 1; _ = <div>{count}</div> }\n",
	}
	for _, src := range cases {
		if got := Print(Parse(src)); got != src {
			t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, src)
		}
	}
}

// TestJSXAttrExprLowerParity JSX 属性表达式档字节对拍：
// k={expr} → OpDynAttr{Key,Slot}；k?={expr} → OpOptAttr；onX={expr} → OpEvent
// （事件名不做 camelToKebab）；属性与子节点插值共享 slot 递增。
// 边界：style/ref 对象、箭头事件体（=> 需规范化成 func(){}）保留原文。
func TestJSXAttrExprLowerParity(t *testing.T) {
	cases := []struct{ name, src string }{
		{"dynattr", "package main\nfunc main() { w := 10; _ = <div width={w}>x</div>; _ = w }\n"},
		{"two-dynattr", "package main\nfunc main() { _ = <input value={\"a\"} disabled={true}/> }\n"},
		{"optattr", "package main\nfunc main() { title := \"t\"; _ = <div title?={title}>x</div>; _ = title }\n"},
		{"dynattr-multi", "package main\nfunc main() { w := 1; h := 2; _ = <div width={w} height={h}>x</div>; _,_=w,h }\n"},
		{"mixed-attr", "package main\nfunc main() { w:=1; _ = <div class=\"c\" width={w} id=\"i\">x</div>; _=w }\n"},
		{"attr-and-child-interp", "package main\nfunc main() { w:=1; n:=2; _ = <div width={w}>{n}</div>; _,_=w,n }\n"},
		{"kebab-dynattr", "package main\nfunc main() { x:=1; _ = <div fontSize={x}>t</div>; _=x }\n"},
		{"event-ident", "package main\nfunc handler() {}\nfunc main() { _ = <div onClick={handler}>x</div> }\n"},
		{"event-funclit", "package main\nfunc main() { _ = <input onInput={func(){}} /> }\n"},
		{"event-num", "package main\nfunc main() { _ = <div onClick={1}>x</div> }\n"},
		{"event-and-dyn", "package main\nfunc handler(){}; w:=1; _ = <div onClick={handler} width={w}>x</div>; _=w }\n"},
	}
	for _, c := range cases {
		res, err := compiler.Compile(c.name+".gx", c.src)
		if err != nil {
			t.Errorf("[%s] compiler 报错：%v", c.name, err)
			continue
		}
		got := Print(Lower(Parse(c.src)))
		if got != res.GoSource {
			t.Errorf("[%s] 字节不对拍\n got =%q\nwant=%q", c.name, got, res.GoSource)
		}
	}
}

// TestJSXArrowEventLowerParity 箭头事件体规范化字节对拍：对齐
// compiler.normalizeEventHandlerExpr + arrowToFuncLit：顶层 `=>` 展开成 func 字面量，
// 单标识符参数补 scene.EventContext 类型，block body 保留内层花括号。
// 边界：箭头体里的 sig 变量声明降级 / sig×JSX import 空白归既有 pass 边界。
func TestJSXArrowEventLowerParity(t *testing.T) {
	cases := []struct{ name, src string }{
		{"noarg", "package main\nfunc main() { _ = <div onClick={()=>1}>x</div> }\n"},
		{"block", "package main\nfunc main() { _ = <div onClick={()=>{ f() }}>x</div> }\nfunc f(){}\n"},
		{"onearg", "package main\nfunc main() { _ = <div onClick={(e)=>g(e)}>x</div> }\nfunc g(e any){}\n"},
		{"stmt-body", "package main\nfunc main() { _ = <div onClick={()=>{ a:=1; g(a) }}>x</div> }\nfunc g(a int){}\n"},
		{"capture", "package main\nfunc main() { n:=1; _ = <div onClick={()=>g(n)}>x</div>; _=n }\nfunc g(n int){}\n"},
		{"typed-param", "package main\nfunc main() { _ = <div onClick={(e scene.EventContext)=>g(e)}>x</div> }\nfunc g(e any){}\n"},
		{"noarrow-event", "package main\nfunc handler() {}\nfunc main() { _ = <div onClick={handler}>x</div> }\n"},
	}
	for _, c := range cases {
		res, err := compiler.Compile(c.name+".gx", c.src)
		if err != nil {
			t.Errorf("[%s] compiler 报错：%v", c.name, err)
			continue
		}
		got := Print(Lower(Parse(c.src)))
		if got != res.GoSource {
			t.Errorf("[%s] 字节不对拍\n got =%q\nwant=%q", c.name, got, res.GoSource)
		}
	}
}
