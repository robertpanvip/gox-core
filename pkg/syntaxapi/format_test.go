package syntaxapi

import (
	"strings"
	"testing"
)

// 本文件覆盖 §19 对齐 Prettier JSX 的格式化规则：表达式 token 间距、自闭合标签
// 空格、幂等与语义不变。Format 的 Go 片段仍保持 4 空格缩进（GX 是 Go 基底）。

func TestJSXSpacedExpr(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"箭头", `()=>foo()`, `() => foo()`},
		{"箭头多参", `(a,b)=>a+b`, `(a, b) => a+b`},
		{"短声明", `x:=1`, `x := 1`},
		{"对象字面量", `{bg:"#fff",color:X}`, `{ bg: "#fff", color: X }`},
		{"嵌套复合字面量", `scene.Style{Selection:&scene.Style{Bg:"#fff"}}`, `scene.Style{ Selection: &scene.Style{ Bg: "#fff" } }`},
		{"map 字面量", `map[string]int{"a":1,"b":2}`, `map[string]int{ "a": 1, "b": 2 }`},
		{"空字面量", `T{}`, `T{}`},
		{"切片冒号不加空格", `a[1:3]`, `a[1:3]`},
		{"整个切片保持", `s[:len(s)]`, `s[:len(s)]`},
		{"字符串内箭头不动", `f("a=>b,{x:1}")`, `f("a=>b,{x:1}")`},
		{"模板内不动", "f(`a=>b`)", "f(`a=>b`)"},
		{"既有空格保持", `a + b * c`, `a + b * c`},
		{"func 字面量", `func(){return 1}`, `func() { return 1 }`},
		{"lambda JSX 递归", `items.map((t)=><li key={t.id}>{t.label}</li>)`, `items.map((t) => <li key={t.id}>{t.label}</li>)`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := jsxSpacedExpr(c.in)
			if got != c.want {
				t.Errorf("jsxSpacedExpr(%q) = %q, want %q", c.in, got, c.want)
			}
			if again := jsxSpacedExpr(got); again != got {
				t.Errorf("非幂等: %q -> %q -> %q", c.in, got, again)
			}
		})
	}
}

// TestFormatGoFragmentUntouched 回归（对齐 go 格式化）：不含 JSX 的 Go 源码
// 必须逐字节原样返回——行首 tab、struct 字段列对齐、switch/case、注释、
// 续行等排版全部交给 gofmt，formatter 只重排 JSX 区域。
func TestFormatGoFragmentUntouched(t *testing.T) {
	cases := []string{
		"package main\n\nfunc main() {\n\tfor i := 0; i < 3; i++ {\n\t\tprintln(i)\n\t}\n}\n",
		"type S struct {\n\tName   string\n\tAge    int\n\tActive bool\n}\n",
		"func f(x int) {\n\tswitch x {\n\tcase 1:\n\t\treturn\n\t// 注释与 case 对齐\n\tcase 2, 3:\n\t\tprintln(\"x\")\n\tdefault:\n\t}\n}\n",
		"const (\n\ta = 1\n\tbb = 22\n)\n", // 列对齐原样
	}
	for _, src := range cases {
		if got := Format(src); got != src {
			t.Errorf("Go 片段被改动:\nsrc:\n%s\ngot:\n%s", src, got)
		}
	}
}

// TestFormatGoAroundJSXPreserved 验证 JSX 前后的 Go 代码（含 tab 缩进/对齐）原样保留。
func TestFormatGoAroundJSXPreserved(t *testing.T) {
	src := "func view() any {\n\treturn <div/>\n}\n"
	out := Format(src)
	if !strings.Contains(out, "\treturn ") {
		t.Errorf("JSX 前的 Go tab 缩进被改: %q", out)
	}
	if !strings.Contains(out, "<div />") {
		t.Errorf("JSX 未按 Prettier 自闭合风格排版: %q", out)
	}
}

func TestFormatSelfClosingTag(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"空元素单行加空格", `func v() any { return <div><br/></div> }`, `<br />`},
		{"属性元素单行加空格", `func v() any { return <div><span width="16"/></div> }`, `<span width="16" />`},
		{"组件自闭合", `func v() any { return <div><SpinnerIcon/></div> }`, `<SpinnerIcon />`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := Format(c.in)
			if !strings.Contains(out, c.want) {
				t.Errorf("Format 输出缺少 %q:\n%s", c.want, out)
			}
			if again := Format(out); again != out {
				t.Errorf("非幂等:\nonce:\n%s\ntwice:\n%s", out, again)
			}
		})
	}
}

func TestFormatExprSpacingEndToEnd(t *testing.T) {
	src := "func view() any {\nreturn <Button label=\"Go\" onClick={()=>submit()} style={{bg:\"#fff\",color:X}} />\n}\n"
	out := Format(src)
	for _, want := range []string{
		`onClick={() => submit()}`,
		`style={{ bg: "#fff", color: X }}`,
		` />`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("Format 输出缺少 %q:\n%s", want, out)
		}
	}
	if again := Format(out); again != out {
		t.Errorf("非幂等:\nonce:\n%s\ntwice:\n%s", out, again)
	}
}

// TestFormatExprSpacingSemantics 验证表达式空白规范化不改 token 序列：
// 去掉所有空白后，箭头/对象/逗号格式化前后应一致（字符串 token 内部空白不动，
// 故这里用不含字符串空白的样本）。
// TestFormatOptionalAttrPreserved 回归：可选属性 name?={expr} 的 '?' 不能被
// 格式化吞掉，否则 OpOptAttr 降级成 OpDynAttr，空值仍写入，语义改变。
func TestFormatOptionalAttrPreserved(t *testing.T) {
	src := "func view(w string) any {\nreturn <div width?={w} align-items?={w} hidden?={w} bg={w} />\n}\n"
	out := Format(src)
	for _, want := range []string{`width?={w}`, `align-items?={w}`, `hidden?={w}`, `bg={w}`} {
		if !strings.Contains(out, want) {
			t.Errorf("Format 输出缺少 %q（可选属性 ? 可能被吞）:\n%s", want, out)
		}
	}
	if again := Format(out); again != out {
		t.Errorf("非幂等:\nonce:\n%s\ntwice:\n%s", out, again)
	}
}

func TestFormatExprSpacingSemantics(t *testing.T) {
	cases := []string{
		`()=>foo()`,
		`{bg:"#fff",color:X}`,
		`map[string]int{"a":1,"b":2}`,
		`scene.Style{Selection:&scene.Style{Bg:"#fff"}}`,
		`a[1:3]`,
		`func(){return 1}`,
	}
	for _, in := range cases {
		got := jsxSpacedExpr(in)
		if stripWS(in) != stripWS(got) {
			t.Errorf("token 序列被改变: %q -> %q (%q -> %q)", in, got, stripWS(in), stripWS(got))
		}
	}
}

func stripWS(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r != ' ' && r != '\t' && r != '\n' && r != '\r' {
			b.WriteRune(r)
		}
	}
	return b.String()
}
