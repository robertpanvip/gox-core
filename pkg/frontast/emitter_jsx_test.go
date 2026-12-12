package frontast

import (
	goparser "go/parser"
	"go/token"
	"testing"
)

// TestEmitterJSXSceneParity 对拍 compiler.transformJSXScene 的基础场景树：
// 原生元素（含嵌套/自闭合）、静态字符串/布尔属性、{expr} 属性、事件 on*、
// ref、文本子节点、{expr} 子节点、camel→kebab、模板属性。断言 token 级等价。
func TestEmitterJSXSceneParity(t *testing.T) {
	cases := []struct{ name, src string }{
		{"elem-text", "package main\nfunc main() { _ = <div>hello</div> }\n"},
		{"nested", "package main\nfunc main() { _ = <div><span>hi</span></div> }\n"},
		{"attr-string-interp", "package main\nfunc main() { n := \"x\"; _ = <div class=\"a\">{n}</div> }\n"},
		{"attr-bool", "package main\nfunc main() { _ = <input disabled/> }\n"},
		{"selfclose-mixed", "package main\nfunc main() { _ = <div><br/><span>x</span></div> }\n"},
		{"expr-attr", "package main\nfunc main() { w := 10; _ = <div width={w}>x</div> }\n"},
		{"event-noarg", "package main\nfunc main() { _ = <div onClick={()=>1}>x</div> }\n"},
		{"event-arg", "package main\nfunc main() { _ = <div onClick={(e)=>println(e)}>x</div> }\n"},
		{"kebab-attr", "package main\nfunc main() { _ = <div fontSize={12}>x</div> }\n"},
		{"multi-interp", "package main\nfunc main() { a:=1; b:=2; _ = <div>{a} and {b}</div> }\n"},
		{"ref", "package main\nfunc main() { f := func(e any){}; _ = <div ref={f}>x</div>; _ = f }\n"},
		{"string-expr-attr", "package main\nfunc main() { _ = <div title={\"hi\"}>x</div> }\n"},
		{"single-quote-attr", "package main\nfunc main() { _ = <div class='a'>x</div> }\n"},
		{"template-attr", "package main\nfunc main() { n:=3; _ = <div title={`a ${n}`}>x</div> }\n"},
		{"top-level-assign", "package main\nfunc main() { a := <p>hi</p>; _ = a }\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assertGoParity(t, c.src)
		})
	}
}

// TestEmitterJSXGeneratedGoValid 确认降级产物是合法 Go（scene import + opcode 字面量）。
func TestEmitterJSXGeneratedGoValid(t *testing.T) {
	cases := []string{
		"package main\nfunc main() { _ = <div>hello</div> }\n",
		"package main\nfunc main() { n := \"x\"; _ = <div class=\"a\">{n}</div> }\n",
		"package main\nfunc main() { _ = <div onClick={()=>1}>x</div> }\n",
	}
	for _, src := range cases {
		got := GenerateGoFromTree(Parse(src))
		if _, err := goparser.ParseFile(token.NewFileSet(), "in.go", got, 0); err != nil {
			t.Errorf("生成产物非合法 Go: %v\n---\n%s---", err, got)
		}
	}
}

// TestEmitterJSXRoundTripUnchanged 确认降级生成不回写树：Print(Parse(src)) 恒等。
func TestEmitterJSXRoundTripUnchanged(t *testing.T) {
	src := "package main\nfunc main() { _ = <div class=\"a\"><span>{1}</span></div> }\n"
	_ = GenerateGoFromTree(Parse(src))
	if got := Print(Parse(src)); got != src {
		t.Errorf("生成后树被污染：\n got=%q\nwant=%q", got, src)
	}
}

// TestEmitterJSXSideInfo 确认 NJsx 旁挂结构化视图被正确填充（元素名/属性/子节点）。
func TestEmitterJSXSideInfo(t *testing.T) {
	src := "package main\nfunc main() { _ = <div class=\"a\">{n}</div> }\n"
	root := Parse(src)
	var jsx *Node
	walk(root, func(n *Node) bool {
		if n.Kind == NJsx {
			jsx = n
			return false
		}
		return true
	})
	if jsx == nil || jsx.JsxInfo == nil {
		t.Fatal("NJsx 未旁挂 JsxInfo")
	}
	info := jsx.JsxInfo
	if info.Name != "div" {
		t.Errorf("元素名=%q want div", info.Name)
	}
	if len(info.Attrs) != 1 || info.Attrs[0].Name != "class" || info.Attrs[0].Value != "\"a\"" {
		t.Errorf("属性解析错误: %+v", info.Attrs)
	}
	if len(info.Children) != 1 || info.Children[0].Kind != JsxChildExpr {
		t.Errorf("子节点解析错误: %+v", info.Children)
	}
}

// TestEmitterJSXCommentParity 对拍 compiler 的 JSX 注释口径（进阶方言第1切片）：
//   - { /* ... */ } 块注释整块丢弃（compiler.isBlockCommentExpr，含后面的表达式也丢）
//   - 仅含 // 行注释的 {...} 保留为 childExpr（生成空 getter，与 compiler 一致）
//   - 文本里的 //（紧跟标签或 URL 中）不得误判为注释吞掉文本节点
func TestEmitterJSXCommentParity(t *testing.T) {
	cases := []struct{ name, src string }{
		{"block-comment-child", "package main\nfunc main(){ _ = <div>{/* hi */}x</div> }\n"},
		{"block-comment-multi", "package main\nfunc main(){ _ = <div>{/* hello\n world */}x</div> }\n"},
		{"block-with-expr", "package main\nfunc main(){ n:=3; _ = <div>{/* c */ n}</div> }\n"},
		{"block-both-sides", "package main\nfunc main(){ _ = <div>{/* a */ n /* b */}</div> }\n"},
		{"line-comment-child", "package main\nfunc main(){ _ = <div>{\n// hi\n}x</div> }\n"},
		{"text-slashslash", "package main\nfunc main(){ _ = <div>// hi\nx</div> }\n"},
		{"text-url", "package main\nfunc main(){ _ = <div>http://x</div> }\n"},
		{"comment-between", "package main\nfunc main(){ _ = <div><span>a</span>{/* c */}<span>b</span></div> }\n"},
		{"attr-comment", "package main\nfunc main(){ _ = <div /* c */ class=\"a\">x</div> }\n"},
		{"line-comment-real", "package main\nfunc main(){ _ = <div>\n  // real comment\n  x\n</div> }\n"},
		{"normal-expr", "package main\nfunc main(){ n:=3; _ = <div>{n}</div> }\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assertGoParity(t, c.src)
		})
	}
}

// TestEmitterJSXCommentTreeReadOnly 确认注释剥离只发生在旁挂 emit，Print(Parse(src)) 恒等。
func TestEmitterJSXCommentTreeReadOnly(t *testing.T) {
	for _, src := range []string{
		"package main\nfunc main(){ _ = <div>{/* hi */}x</div> }\n",
		"package main\nfunc main(){ _ = <div>// hi\nx</div> }\n",
	} {
		_ = GenerateGoFromTree(Parse(src))
		if got := Print(Parse(src)); got != src {
			t.Errorf("生成后树被污染：\n got=%q\nwant=%q", got, src)
		}
	}
}
