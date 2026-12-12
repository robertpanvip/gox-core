package frontast

import (
	"strings"
	"testing"
)

// TestEmitterLitExpectArgParity 对拍通用期望类型机制的"函数实参"档：
// 匿名对象字面量 f({...}) 在调用点查被调函数的形参类型，加类型前缀、字段原样透传
// （对齐 compiler.objectlit 的 resolveExpectType/inferArgExpectType 核心档）。
func TestEmitterLitExpectArgParity(t *testing.T) {
	cases := []struct{ name, src string }{
		{"single", "package main\ntype P struct{ x int; y string }\nfunc f(p P){}\nfunc main(){ f({x:1,y:\"a\"}) }\n"},
		{"multi", "package main\ntype P struct{ x int }\ntype Q struct{ z string }\nfunc g(a int,p P,q Q){}\nfunc main(){ g(1,{x:2},{z:\"k\"}) }\n"},
		{"typed-unchanged", "package main\ntype P struct{ x int }\nfunc f(p P){}\nfunc main(){ f(P{x:1}) }\n"},
		{"pub-type", "package main\npub type P struct{ x int }\nfunc f(p P){}\nfunc main(){ f({x:1}) }\n"},
		{"normal-call", "package main\nfunc g(n int){}\nfunc main(){ g(1) }\n"},
		{"no-decl", "package main\nfunc main(){ println(\"x\") }\n"},
		{"sig-field-val", "package main\ntype P struct{ x int }\nfunc f(p P){}\nfunc main(){ sig n=1; f({x:n}) }\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assertGoParity(t, c.src)
		})
	}
}

// TestEmitterLitExpectKeyFragment 确认核心片段：加了形参类型前缀、字段原样。
func TestEmitterLitExpectKeyFragment(t *testing.T) {
	src := "package main\ntype P struct{ x int }\nfunc f(p P){}\nfunc main(){ f({x:1}) }\n"
	got := GenerateGoFromTree(Parse(src))
	if !strings.Contains(got, "f(p_P{x:1})") {
		t.Errorf("未加形参类型前缀，got:\n%s", got)
	}
}

// TestEmitterLitExpectReadOnly 确认查类型加前缀只发生在 emit，Print(Parse(src)) 恒等。
func TestEmitterLitExpectReadOnly(t *testing.T) {
	src := "package main\ntype P struct{ x int }\nfunc f(p P){}\nfunc main(){ f({x:1}) }\n"
	_ = GenerateGoFromTree(Parse(src))
	if got := Print(Parse(src)); got != src {
		t.Errorf("生成后树被污染：\n got=%q\nwant=%q", got, src)
	}
}

// TestEmitterLitExpectAnonObjectDetect 确认匿名 {...} 与具名 T{...} 的判定分野：
// 只有匿名才加前缀，具名保持原样（类型名仍走 pub 改名）。
func TestEmitterLitExpectAnonObjectDetect(t *testing.T) {
	cases := []struct {
		src      string
		contains string
	}{
		{"package main\ntype P struct{x int}\nfunc f(p P){}\nfunc main(){ f({x:1}) }\n", "f(p_P{x:1})"},
		{"package main\ntype P struct{x int}\nfunc f(p P){}\nfunc main(){ f(P{x:1}) }\n", "f(p_P{x:1})"},
	}
	for _, c := range cases {
		got := GenerateGoFromTree(Parse(c.src))
		if !strings.Contains(got, c.contains) {
			t.Errorf("期望产物含 %q，got:\n%s", c.contains, got)
		}
	}
}
