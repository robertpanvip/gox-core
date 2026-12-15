package compiler

import (
	goparser "go/parser"
	"go/token"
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

// TestEmitterLitExpectContextParity 对拍期望类型机制的其余上下文档：
// return 返回类型、var 声明显式类型、赋值左值类型。期望类型在建树（InferTypes）
// 阶段从父上下文推断并旁挂，emit 只读旁挂结果——不再靠 token 偷看。
func TestEmitterLitExpectContextParity(t *testing.T) {
	cases := []struct{ name, src string }{
		{"return", "package main\ntype P struct{ x int }\nfunc make() P { return {x:1} }\n"},
		{"var", "package main\ntype P struct{ x int }\nfunc main(){ var p P = {x:1}; _ = p }\n"},
		{"assign", "package main\ntype P struct{ x int }\nfunc main(){ var p P; p = {x:1}; _ = p }\n"},
		{"return-pub", "package main\npub type P struct{ x int }\nfunc make() P { return {x:1} }\n"},
		{"return-multi-field", "package main\ntype P struct{ x int; y string }\nfunc make() P { return {x:1,y:\"a\"} }\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assertGoParity(t, c.src)
		})
	}
}

// TestAnonObjectLitTreeShape 确认建树阶段把匿名 `{...}` 建成 NCompositeLit（复用
// 结构体字面量节点，不新建专门类型），且 InferTypes 已把期望类型旁挂到 InferredType。
func TestAnonObjectLitTreeShape(t *testing.T) {
	src := "package main\ntype P struct{ x int }\nfunc f(p P){}\nfunc main(){ f({x:1}) }\n"
	root := Parse(src)
	found := 0
	walk(root, func(n *Node) bool {
		if n.Kind != NCompositeLit || !isAnonObjectLit(n) {
			return true
		}
		found++
		if !n.HasInferredType || n.InferredType.String() != "P" {
			t.Errorf("匿名对象字面量旁挂类型错误：Has=%v Type=%q want P", n.HasInferredType, n.InferredType.String())
		}
		return true
	})
	if found == 0 {
		t.Errorf("建树后未识别到匿名对象字面量 NCompositeLit 节点")
	}
	// 只读：生成后 Print 恒等，树未被污染。
	_ = GenerateGoFromTree(root)
	if got := Print(root); got != src {
		t.Errorf("生成污染了树：\n got=%q\nwant=%q", got, src)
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

// TestEmitterNestedObjectParity 对拍嵌套对象字面量：内层 {...} 的期望类型从
// 外层期望类型 + 字段名查结构体字段表得到（f({in:{a:1}}) → in 的字段类型 Inner）。
// 覆盖调用/return/var/赋值/多字段兄弟/三层嵌套。
func TestEmitterNestedObjectParity(t *testing.T) {
	cases := []struct{ name, src string }{
		{"call", "package main\ntype Inner struct{ a int }\ntype Outer struct{ in Inner }\nfunc f(o Outer){}\nfunc main(){ f({in:{a:1}}) }\n"},
		{"return", "package main\ntype Inner struct{ a int }\ntype Outer struct{ in Inner }\nfunc make() Outer { return {in:{a:1}} }\n"},
		{"var", "package main\ntype Inner struct{ a int }\ntype Outer struct{ in Inner }\nfunc main(){ var o Outer = {in:{a:1}}; _ = o }\n"},
		{"assign", "package main\ntype Inner struct{ a int }\ntype Outer struct{ in Inner }\nfunc main(){ var o Outer; o = {in:{a:1}}; _ = o }\n"},
		{"sibling", "package main\ntype Inner struct{ a int }\ntype Outer struct{ x int; in Inner }\nfunc f(o Outer){}\nfunc main(){ f({x:9,in:{a:1}}) }\n"},
		{"deep", "package main\ntype C struct{ v int }\ntype B struct{ c C }\ntype A struct{ b B }\nfunc f(a A){}\nfunc main(){ f({b:{c:{v:1}}}) }\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assertGoParity(t, c.src)
		})
	}
}

// TestNestedObjectLitTreeShape 确认嵌套内层 {...} 建成独立 NCompositeLit 节点，
// 且旁挂的是字段名对应的字段类型（Outer.in → Inner），不是散叶、也不误挂外层类型。
func TestNestedObjectLitTreeShape(t *testing.T) {
	src := "package main\ntype Inner struct{ a int }\ntype Outer struct{ in Inner }\nfunc f(o Outer){}\nfunc main(){ f({in:{a:1}}) }\n"
	root := Parse(src)
	var outer, inner *Node
	walk(root, func(n *Node) bool {
		if n.Kind != NCompositeLit || !isAnonObjectLit(n) {
			return true
		}
		if n.HasInferredType && n.InferredType.String() == "Outer" {
			outer = n
		}
		if n.HasInferredType && n.InferredType.String() == "Inner" {
			inner = n
		}
		return true
	})
	if outer == nil {
		t.Fatalf("未找到旁挂 Outer 的外层匿名对象字面量节点")
	}
	if inner == nil {
		t.Fatalf("未找到旁挂 Inner 的内层匿名对象字面量节点（内层是否被拍平成散叶？）")
	}
	if inner.Parent != outer {
		t.Errorf("内层节点父不是外层节点：parent=%v", inner.Parent)
	}
	// 只读：嵌套生成不污染树。
	_ = GenerateGoFromTree(root)
	if got := Print(root); got != src {
		t.Errorf("嵌套生成污染了树：\n got=%q\nwant=%q", got, src)
	}
}

// TestAnonLitFieldTypeNameCoercion 验证匿名对象字面量反推的 struct 字段类型也走
// pub 降级口径：顶层大写类型 Inner 声明降级为 p_Inner，字段类型必须引用 p_Inner，
// 否则产物出现 struct{ inner Inner } 而声明已改名，Go 编译报 undefined: Inner。
// 这是 assertGoParity（emitter vs compiler 都走同一 emitter）抓不到的"两边一起错"。
func TestAnonLitFieldTypeNameCoercion(t *testing.T) {
	cases := []struct{ name, src string }{
		{"field-call", "package main\ntype Inner struct { v int }\nfunc makeInner() Inner { return Inner{v: 1} }\nfunc main() {\n\tp := { inner: makeInner(), n: 1 }\n\t_ = p\n}\n"},
		{"field-call-declared-later", "package main\nfunc main() {\n\tp := { inner: makeInner() }\n\t_ = p\n}\ntype Inner struct { v int }\nfunc makeInner() Inner { return Inner{v: 1} }\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := GenerateGoFromTree(Parse(c.src))
			if strings.Contains(got, "inner Inner") {
				t.Errorf("字段类型未随声明降级为 p_Inner（产物含裸 Inner，Go 编译报 undefined）:\n%s", got)
			}
			if !strings.Contains(got, "inner p_Inner") {
				t.Errorf("未找到降级后的字段类型 inner p_Inner:\n%s", got)
			}
		})
	}
}

// TestAnonLitFieldTypeCoercionByShape 验证匿名对象字面量反推的 struct 字段类型，
// 在【各种类型形态】下都随声明的 pub 降级一致改写，且产物是合法 Go。
//
// 这是评审指出的字符串切分边界的回归测试：旧实现 `strings.Split(inner, "; ")`
// 只降级首个空格后的单标识符，导致
//   - []Inner / map[string]Inner / [2]Inner 完全不降级 → undefined: Inner
//   - *Inner 被错降成 &p_Inner → 非法类型
//   - 嵌套匿名 struct 的 '; ' 被当成外层字段分隔符 → 误切、漏降级
//
// 新实现消费 TypeInfo.Fields 结构逐字段递归，本测试逐形态锁定。
//
// 三类测试各司其职：本测试是「独立语义」断言（硬编码锚点 + go/parser 验合法），
// 不依赖 assertGoParity 的「两边一起错」盲区。
func TestAnonLitFieldTypeCoercionByShape(t *testing.T) {
	cases := []struct {
		name    string
		src     string
		wantAll []string // 产物必须包含
		noWant  []string // 产物不得包含
	}{
		{
			name:    "named",
			src:     "package main\ntype Inner struct { v int }\nfunc makeInner() Inner { return Inner{v: 1} }\nfunc main() { p := { inner: makeInner(), n: 1 }; _ = p }\n",
			wantAll: []string{"struct{ inner p_Inner; n int }"},
			noWant:  []string{"inner Inner"},
		},
		{
			name:    "slice",
			src:     "package main\ntype Inner struct { v int }\nfunc main() { var xs []Inner; p := { xs: xs, n: 1 }; _ = p }\n",
			wantAll: []string{"struct{ xs []p_Inner; n int }"},
			noWant:  []string{"[]Inner"},
		},
		{
			name:    "map",
			src:     "package main\ntype Inner struct { v int }\nfunc main() { var m map[string]Inner; p := { m: m, n: 1 }; _ = p }\n",
			wantAll: []string{"struct{ m map[string]p_Inner; n int }"},
			noWant:  []string{"map[string]Inner"},
		},
		{
			name:    "array",
			src:     "package main\ntype Inner struct { v int }\nfunc main() { var a [2]Inner; p := { a: a, n: 1 }; _ = p }\n",
			wantAll: []string{"struct{ a [2]p_Inner; n int }"},
			noWant:  []string{"[2]Inner"},
		},
		{
			name:    "pointer",
			src:     "package main\ntype Inner struct { v int }\nfunc main() { var v Inner; p := { q: &v, n: 1 }; _ = p }\n",
			wantAll: []string{"struct{ q *p_Inner; n int }"},
			noWant:  []string{"&p_Inner;", "*Inner;"}, // &p_Inner 是非法类型；*Inner 未降级
		},
		{
			name:    "nested-anon-struct",
			src:     "package main\ntype Inner struct { v int }\nfunc main() { var cs struct{ a Inner; b int }; p := { c: cs, n: 1 }; _ = p }\n",
			wantAll: []string{"struct{ c struct{ a p_Inner; b int }; n int }"},
			noWant:  []string{"a Inner", "struct{aInner"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := GenerateGoFromTree(Parse(c.src))
			for _, w := range c.wantAll {
				if !strings.Contains(normWS(got), normWS(w)) {
					t.Errorf("产物不含 %q:\n%s", w, got)
				}
			}
			for _, nw := range c.noWant {
				if strings.Contains(normWS(got), normWS(nw)) {
					t.Errorf("产物不应含 %q:\n%s", nw, got)
				}
			}
			// 独立校验：产物必须是合法 Go（抓住 &p_Inner 这类非法类型文本）。
			if _, err := goparser.ParseFile(token.NewFileSet(), "x.go", got, goparser.AllErrors); err != nil {
				t.Errorf("生成产物不是合法 Go: %v\n%s", err, got)
			}
		})
	}
}

// TestAnonStructTypeFieldsStructure 直接锁定 TypeInfo.Fields 的结构化投影：
// 字段类型以 TypeInfo 表达（而非压平文本），嵌套 struct 递归保留字段，
// 这是按字段 pub 降级不误切 '; ' 的结构基础（评审 P1）。
func TestAnonStructTypeFieldsStructure(t *testing.T) {
	src := "package main\ntype Inner struct { v int }\nfunc main() { var cs struct{ a Inner; b int }; _ = cs }\n"
	root := Parse(src)
	found := false
	walk(root, func(n *Node) bool {
		if n.Kind != NStructType {
			return true
		}
		tv := TypeOf(n) // 源码书写的匿名 struct 类型
		if tv.Kind != TStruct {
			return true
		}
		found = true
		if len(tv.Fields) != 2 {
			t.Fatalf("anon struct Fields=%d, want 2: %+v", len(tv.Fields), tv.Fields)
		}
		if tv.Fields[0].Name != "a" || tv.Fields[0].Type.String() != "Inner" {
			t.Errorf("field0=%q/%q, want a/Inner", tv.Fields[0].Name, tv.Fields[0].Type.String())
		}
		if tv.Fields[1].Name != "b" || tv.Fields[1].Type.String() != "int" {
			t.Errorf("field1=%q/%q, want b/int", tv.Fields[1].Name, tv.Fields[1].Type.String())
		}
		return true
	})
	if !found {
		t.Error("未找到 cs 的结构化匿名 struct 类型投影")
	}
}
