package compiler

import (
	goparser "go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
	"github.com/robertpanvip/gox-core/runtime/scene"
)

// TestEmitterJSXSceneParity 对拍 syntax.transformJSXScene 的基础场景树：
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
	if info.ElemName() != "div" {
		t.Errorf("元素名=%q want div", info.ElemName())
	}
	if len(info.ElemAttrs()) != 1 || info.ElemAttrs()[0].Name != "class" || info.ElemAttrs()[0].Value != "\"a\"" {
		t.Errorf("属性解析错误: %+v", info.ElemAttrs())
	}
	if len(info.ElemChildren()) != 1 || info.ElemChildren()[0].Kind != JsxChildExpr {
		t.Errorf("子节点解析错误: %+v", info.ElemChildren())
	}
}

// TestEmitterJSXCommentParity 对拍 compiler 的 JSX 注释口径（进阶方言第1切片）：
//   - { /* ... */ } 块注释整块丢弃（syntax.isBlockCommentExpr，含后面的表达式也丢）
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

// TestEmitterJSXPropsContractParity 对拍：style 对象强类型（含伪状态/JSON 形态）
// 与强类型事件，证明从 Props 契约声明读出的类型能生成与 compiler 一致的产物。
func TestEmitterJSXPropsContractParity(t *testing.T) {
	cases := []struct{ name, src string }{
		{"style-obj", "package main\nfunc main(){ _ = <div style={{fontSize:12, color:\"red\"}}>x</div> }\n"},
		{"style-pseudo", "package main\nfunc main(){ _ = <div style={{hover:{bg:\"#eee\"}, bg:\"#fff\"}}>x</div> }\n"},
		{"style-json", "package main\nfunc main(){ _ = <div style={\"bg\":\"#fff\",\"hover\":{\"bg\":\"#eee\"}}>x</div> }\n"},
		{"style-span", "package main\nfunc main(){ _ = <span style={{fontSize:14, weight:\"bold\"}}>x</span> }\n"},
		{"event-arrow", "package main\nfunc main(){ _ = <button onClick={e=>foo()}>x</button> }\n"},
		{"event-path", "package main\nfunc main(){ _ = <path onClick={e=>foo()} d=\"M0 0\"/> }\n"},
		{"event-custom", "package main\nfunc main(){ _ = <div onFoo={e=>foo()}>x</div> }\n"},
		// 组件库真实形态：style 伪状态值里调用 sig / 普通标识符（走 sig/pub 横切）。
		{"style-with-sig", "package main\nfunc bgGetter() int { return 1 }\nfunc main(){ _ = <button style={{hover:{bg:bgGetter()}}}>x</button> }\n"},
		{"style-with-ident", "package main\nfunc main(){ c := \"red\"; _ = <div style={{color:c}}>x</div> }\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { assertGoParity(t, c.src) })
	}
}

// TestEmitterJSXPropsContractTreeShape 断言建树期就识别了元素契约类型与属性类型：
// 这是"信息长在树上"的核心——emit 只读旁挂，不再运行时查表。
func TestEmitterJSXPropsContractTreeShape(t *testing.T) {
	src := "package main\nfunc main(){ _ = <div style={{fontSize:12, hover:{bg:\"#eee\"}}} onClick={e=>foo()}>x</div> }\n"
	var found JsxNodeI
	walk(Parse(src), func(n *Node) bool {
		if n.Kind == NJsx && n.JsxInfo != nil && n.JsxInfo.ElemName() == "div" {
			found = n.JsxInfo
		}
		return true
	})
	if found == nil {
		t.Fatal("未找到 div 的 JsxInfo")
	}
	base := found.ElemBase()
	if base.ContractType != "DivProps" {
		t.Errorf("div 契约类型：got=%q want=DivProps", base.ContractType)
	}
	byName := map[string]JsxAttr{}
	for _, a := range found.ElemAttrs() {
		byName[a.Name] = a
	}
	if st, ok := byName["style"]; !ok {
		t.Error("缺 style 属性")
	} else if st.ValueType != "scene.Style" {
		t.Errorf("style 类型：got=%q want=scene.Style", st.ValueType)
	}
	// style 字段降级不再在建树期做：由 emit 走 syntax.LowerStyleObj 一次完成。
	// 这里以最终产物断言替代旧的中间态（StyleObj.Fields）断言：原文 key 是小写
	// fontSize/hover，降级后为 Pascal 字段 FontSize/Hover，以此证明走了强类型降级。
	got := GenerateGoFromTree(Parse(src))
	if !strings.Contains(got, "FontSize") || !strings.Contains(got, "Hover") {
		t.Errorf("style 未降级为强类型字段:\n%s", got)
	}
	if ev, ok := byName["onClick"]; !ok {
		t.Error("缺 onClick 属性")
	} else if ev.ValueType != "func(scene.EventContext)" {
		t.Errorf("onClick 类型：got=%q want=func(scene.EventContext)", ev.ValueType)
	}
	// 生成不污染树。
	_ = GenerateGoFromTree(Parse(src))
	if got := Print(Parse(src)); got != src {
		t.Errorf("生成后树被污染：\n got=%q\nwant=%q", got, src)
	}
}

// TestEmitterJSXContractTypeInjection 证明 style 前缀类型来自参数（声明可驱动）：
// 传入自定义类型名时前缀与伪状态递归都替换为该类型。
func TestEmitterJSXContractTypeInjection(t *testing.T) {
	raw := `{bg:"#fff", hover:{bg:"#eee"}}`
	got, ok := syntaxapi.LowerStyleObj(raw, "myui.Theme")
	if !ok {
		t.Fatal("LowerStyleObj 失败")
	}
	for _, want := range []string{"myui.Theme{", "&myui.Theme{"} {
		if !strings.Contains(got, want) {
			t.Errorf("期望含 %q，got=%s", want, got)
		}
	}
}

// TestEmitterJSXConcreteElemTypes 断言建树期按 tag 名直接构造出具体元素节点类型：
// <div> 的 JsxInfo 本身就是 *DivNode（Props scene.DivProps），<path> 是 *PathNode，
// 复合组件回退为基类 *JsxNode。这是"节点就是那个类型"的结构证据，
// Props 是编译期确定的 Go 字段，不经运行时反射查询。
func TestEmitterJSXConcreteElemTypes(t *testing.T) {
	cases := []struct {
		src      string
		wantName string
		check    func(t *testing.T, info JsxNodeI)
	}{
		{
			src:      "package main\nfunc main(){ _ = <div>x</div> }\n",
			wantName: "div",
			check: func(t *testing.T, info JsxNodeI) {
				dn, ok := info.(*DivNode)
				if !ok {
					t.Fatalf("div 的 JsxInfo 应为 *DivNode, got %T", info)
				}
				var _ scene.DivProps = dn.Props // 编译期强类型 Props
				if dn.ElemBase().ElemName() != "div" {
					t.Error("*DivNode 的基类元素名应为 div")
				}
			},
		},
		{
			src:      "package main\nfunc main(){ _ = <path d=\"M0 0\"/> }\n",
			wantName: "path",
			check: func(t *testing.T, info JsxNodeI) {
				pn, ok := info.(*PathNode)
				if !ok {
					t.Fatalf("path 的 JsxInfo 应为 *PathNode, got %T", info)
				}
				var _ scene.PathProps = pn.Props
			},
		},
		{
			src:      "package main\nfunc main(){ _ = <Foo>x</Foo> }\n",
			wantName: "Foo",
			check: func(t *testing.T, info JsxNodeI) {
				// 复合组件无 Props 契约，回退为基类 *JsxNode（不是任何具体 *XxxNode）。
				if _, ok := info.(*DivNode); ok {
					t.Error("复合组件不应构造为 *DivNode")
				}
				if _, ok := info.(*JsxNode); !ok {
					t.Errorf("复合组件 JsxInfo 应为基类 *JsxNode, got %T", info)
				}
			},
		},
	}
	for _, c := range cases {
		var found JsxNodeI
		walk(Parse(c.src), func(n *Node) bool {
			if n.Kind == NJsx && n.JsxInfo != nil {
				found = n.JsxInfo
			}
			return true
		})
		if found == nil {
			t.Fatalf("未找到 JSX 节点: %s", c.src)
		}
		if found.ElemName() != c.wantName {
			t.Fatalf("元素名: got=%q want=%q", found.ElemName(), c.wantName)
		}
		c.check(t, found)
		// 具体节点构造不污染无损打印。
		if got := Print(Parse(c.src)); got != c.src {
			t.Errorf("无损打印被破坏:\n got=%q\nwant=%q", got, c.src)
		}
	}
}

// TestHandlerParamTypeInNestedScene 锁定：for body / cond 分支内的原生事件
// handler 首参类型必须与顶层事件一致回填为 scene.EventContext，而非退化为 any。
// 根因：这些内嵌场景渲染的 getter 需走 jsxExprTextHint 传 valueType，
// 早期误用 jsxExprText（hint=""）导致契约类型丢失。
func TestHandlerParamTypeInNestedScene(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"top-level", "package main\nfunc main(){ _ = <div onClick={e=>foo(e)}>x</div> }\n"},
		{"for-body", "package main\nfunc main(){ xs:=[]int{1}; _ = <div><For each={xs}>{(v)=> <button onClick={e=>foo(e)}>{v}</button>}</For></div> }\n"},
		{"cond-branch", "package main\nfunc main(){ b:=true; _ = <div><span if={b} onClick={e=>foo(e)}>y</span></div> }\n"},
		{"nested-for-cond", "package main\nfunc main(){ b:=true; xs:=[]int{1}; _ = <div><For each={xs}>{(v)=> <span if={b} onClick={e=>foo(e)}>{v}</span>}</For></div> }\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := GenerateGoFromTree(Parse(c.src))
			if !strings.Contains(got, "func(e scene.EventContext)") {
				t.Errorf("事件首参未回填 scene.EventContext:\n%s", got)
			}
			if strings.Contains(got, "func(e any)") {
				t.Errorf("事件首参退化为 any（契约类型丢失）:\n%s", got)
			}
			// 产物须是合法 Go。
			if _, err := goparser.ParseFile(token.NewFileSet(), "in.go", got, 0); err != nil {
				t.Errorf("产物非合法 Go: %v\n%s", err, got)
			}
		})
	}
}
