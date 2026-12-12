package frontast

import (
	"testing"
)

func findVarNamed(t *testing.T, root *Node, name string) *Node {
	t.Helper()
	var found *Node
	walk(root, func(n *Node) bool {
		if found != nil {
			return false
		}
		if n.Kind == NVar && n.Name == name {
			found = n
			return false
		}
		return true
	})
	if found == nil {
		t.Fatalf("未找到 var %s", name)
	}
	return found
}

func findFuncNamed(t *testing.T, root *Node, name string) *Node {
	t.Helper()
	var found *Node
	walk(root, func(n *Node) bool {
		if found != nil {
			return false
		}
		if n.Kind == NFunc && n.Name == name {
			found = n
			return false
		}
		return true
	})
	if found == nil {
		t.Fatalf("未找到 func %s", name)
	}
	return found
}

// var x = fn()：核心诉求——非字面量初值沿调用链递归推断。
func TestInferVarFromCall(t *testing.T) {
	cases := []struct {
		name, src, want string
	}{
		{"explicit-callee", "package p\nfunc g() int { return 1 }\nvar x = g()\n", "int"},
		{"implicit-callee", "package p\nfunc g() { return 42 }\nvar x = g()\n", "int"},
		{"string-callee", "package p\nfunc g() { return \"hi\" }\nvar x = g()\n", "string"},
		{"chain-2", "package p\nfunc a() { return b() }\nfunc b() { return \"hi\" }\nvar x = a()\n", "string"},
		{"chain-3", "package p\nfunc c() { return b() }\nfunc b() { return a() }\nfunc a() { return 42 }\nvar x = c()\n", "int"},
		{"recursive-fib", "package p\nfunc fib(n int) { if n < 2 { return n }; return fib(n-1) + fib(n-2) }\nvar x = fib(5)\n", "int"},
		{"binary-call", "package p\nfunc g() int { return 1 }\nvar x = g() + 2\n", "int"},
		{"compare-call", "package p\nfunc g() int { return 1 }\nvar x = g() > 0\n", "bool"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := Parse(c.src)
			if got := Print(root); got != c.src {
				t.Fatalf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
			x := findVarNamed(t, root, "x")
			ti := TypeOf(x)
			if ti.String() != c.want {
				t.Errorf("TypeOf(x)=%q want %q (%+v)", ti.String(), c.want, ti)
			}
			if !ti.Inferred {
				t.Errorf("var x = fn() 应标记 Inferred: %+v", ti)
			}
			// 声明名叶的 Binding.Type 也应是推断结果。
			v, _ := x.View.(*VarView)
			if v == nil || len(v.Names) == 0 || v.Names[0].Bind == nil {
				t.Fatalf("var x 未绑定: %+v", v)
			}
			if got := v.Names[0].Bind.Type.String(); got != c.want {
				t.Errorf("Bind.Type=%q want %q", got, c.want)
			}
		})
	}
}

// 省略返回类型的函数必须把推断结果回填到 FuncView.InferredReturn 与函数名 Bind.Type。
func TestInferFuncReturnBackfill(t *testing.T) {
	cases := []struct {
		name, src, want string
	}{
		{"literal", "package p\nfunc f() { return 42 }\n", "int"},
		{"param", "package p\nfunc f(s string) { return s }\n", "string"},
		{"chained", "package p\nfunc f() { return g() }\nfunc g() { return \"hi\" }\n", "string"},
		{"method-field", "package p\ntype P struct{ v int }\nfunc (p P) get() { return p.v }\n", "int"},
		{"multi", "package p\nfunc pair() { return 1, \"a\" }\n", "int,string"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := Parse(c.src)
			f := findFuncNamed(t, root, func() string {
				if c.name == "method-field" {
					return "get"
				}
				if c.name == "multi" {
					return "pair"
				}
				return "f"
			}())
			fv, _ := f.View.(*FuncView)
			if fv == nil || !known(fv.InferredReturn) {
				t.Fatalf("FuncView.InferredReturn 未回填: %+v", fv)
			}
			if got := fv.InferredReturn.String(); got != c.want {
				t.Errorf("InferredReturn=%q want %q", got, c.want)
			}
			if fv.Name == nil || fv.Name.Bind == nil || fv.Name.Bind.Type.String() != c.want {
				t.Errorf("函数名 Bind.Type 未回填: %+v", fv.Name)
			}
			if got := TypeOf(f).String(); got != c.want {
				t.Errorf("TypeOf(func)=%q want %q", got, c.want)
			}
		})
	}
}

// 多返回值：return a, b 与 var x, y = pair() 都按位推断。
func TestInferMultiReturnValues(t *testing.T) {
	src := "package p\nfunc pair() { return 1, \"a\" }\nvar x, y = pair()\n"
	root := Parse(src)
	if got := Print(root); got != src {
		t.Fatalf("round-trip 有损\n got=%q\nwant=%q", got, src)
	}
	v := findVarNamed(t, root, "x")
	vv, _ := v.View.(*VarView)
	if vv == nil || len(vv.Names) != 2 {
		t.Fatalf("VarView.Names 应含 x,y: %+v", vv)
	}
	// 多变量声明本身是聚合类型 int,string；每个声明名叶按位拿到自己的类型。
	if got := TypeOf(v).String(); got != "int,string" {
		t.Errorf("TypeOf(var)=%q want int,string", got)
	}
	for i, wt := range []string{"int", "string"} {
		leaf := vv.Names[i]
		if got := TypeOf(leaf).String(); got != wt {
			t.Errorf("Names[%d]=%q want %q", i, got, wt)
		}
		if got := leaf.Bind.Type.String(); got != wt {
			t.Errorf("Names[%d].Bind.Type=%q want %q", i, got, wt)
		}
	}
}

// 遮蔽：局部 := 的名字不应继承外层 sig 的 Signal 类型。
func TestInferShadowing(t *testing.T) {
	src := "package p\nsig n = 1\nfunc g() string { return \"s\" }\nfunc f() { n := g(); var x = n }\n"
	root := Parse(src)
	x := findVarNamed(t, root, "x")
	ti := TypeOf(x)
	if ti.Kind == TGeneric || ti.Signal || ti.String() != "string" {
		t.Errorf("遮蔽后 x 应为 string，得到 %+v", ti)
	}
}

// sig 包装：sig 声明的初值是调用时，递归推断出的类型仍包成 Signal[T]。
func TestInferSigFromCall(t *testing.T) {
	src := "package p\nfunc g() int { return 1 }\nsig x = g()\n"
	root := Parse(src)
	x := findVarNamed(t, root, "x")
	ti := TypeOf(x)
	if ti.Kind != TGeneric || ti.Name != "Signal" || !ti.Signal || len(ti.Elem) != 1 || ti.Elem[0].String() != "int" {
		t.Errorf("sig x = g() 应为 Signal[int]，得到 %+v", ti)
	}
}

// 更贴近真实用法的边界：带参调用、方法调用、多分支、声明顺序倒置。
func TestInferEdgeCases(t *testing.T) {
	cases := []struct {
		name, src, want string
	}{
		{"call-with-args", "package p\nfunc add(a, b int) { return a + b }\nvar x = add(1, 2)\n", "int"},
		{"method-call", "package p\ntype P struct{ v int }\nfunc (p P) get() { return p.v }\nvar p P\nvar x = p.get()\n", "int"},
		{"multi-branch", "package p\nfunc f(flag bool) { if flag { return 1 }; return 2 }\nvar x = f(true)\n", "int"},
		{"callee-declared-later", "package p\nvar x = f()\nfunc f() { return \"later\" }\n", "string"},
		{"nested-call", "package p\nfunc g() { return 1 }\nfunc f() { return g() }\nvar x = f()\n", "int"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := Parse(c.src)
			if got := Print(root); got != c.src {
				t.Fatalf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
			x := findVarNamed(t, root, "x")
			if got := TypeOf(x).String(); got != c.want {
				t.Errorf("TypeOf(x)=%q want %q (%+v)", got, c.want, TypeOf(x))
			}
		})
	}
}

// 所有推断语料都必须 round-trip 无损。
func TestInferRoundTripAll(t *testing.T) {
	cases := []string{
		"package p\nvar x = fn()\n",
		"package p\nfunc a() { return b() }\nfunc b() { return a() }\nvar x = a()\n",
		"package p\nfunc f() { return 1, \"a\", true }\nvar a, b, c = f()\n",
		"package p\nfunc f() { return !true }\n",
		"package p\nfunc f() { return &x }\nvar x int\n",
		"package p\nfunc f() { return xs[0] }\nvar xs []int\n",
		"package p\nfunc f() { return x.(int) }\nvar x any\n",
	}
	for _, src := range cases {
		if got := Print(Parse(src)); got != src {
			t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, src)
		}
	}
}
