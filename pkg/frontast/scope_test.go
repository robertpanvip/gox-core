package frontast

import (
	"strings"
	"testing"
)

// TestScopeShadowing 验证核心断言：函数里的 n 按词法作用域解析，
// 遮蔽（参数/局部变量/块/for/if/lambda）时不再误判为外层 sig。
func TestScopeShadowing(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string // 生成的 func 行应包含的子串
		not  string // 不应包含（误加 () 的痕迹）
	}{
		{
			name: "无遮蔽_sig_仍调用化",
			src:  "package p\nsig n = 0\nfunc f() { n = 5 }\n",
			want: "n(5)",
		},
		{
			name: "参数遮蔽",
			src:  "package p\nsig n = 0\nfunc f(n int) { n = 5 }\n",
			want: "func f(n int) { n = 5 }",
			not:  "n()",
		},
		{
			name: "局部短声明遮蔽",
			src:  "package p\nsig n = 0\nfunc f() { n := 1; n = 5 }\n",
			want: "n := 1; n = 5",
			not:  "n()",
		},
		{
			name: "内层块遮蔽_外层仍sig",
			src:  "package p\nsig n = 0\nfunc f() { { n := 1 }; n = 5 }\n",
			want: "{ n := 1 }; n(5)",
		},
		{
			name: "for-init遮蔽",
			src:  "package p\nsig n = 0\nfunc f() { for n := 0; n < 3; n++ {} }\n",
			want: "for n := 0; n < 3; n++",
			not:  "n()",
		},
		{
			name: "if-init遮蔽",
			src:  "package p\nsig n = 0\nfunc f(x int) { if n := x; n > 0 { n = 1 } }\n",
			want: "if n := x; n > 0 { n = 1 }",
			not:  "n()",
		},
		{
			name: "lambda参数遮蔽",
			src:  "package p\nsig n = 0\nfunc f() { g := func(n int) int { return n }; _ = g; n = 5 }\n",
			want: "func(n int) int { return n }",
			not:  "return n()",
		},
		{
			name: "闭包捕获外层sig",
			src:  "package p\nsig n = 0\nfunc f() int { h := func() int { return n }; return h() }\n",
			want: "func() int { return n() }",
		},
		{
			name: "命名返回值遮蔽",
			src:  "package p\nsig n = 0\nfunc f() (n int) { n = 5; return }\n",
			want: "n = 5",
			not:  "n(5)",
		},
		{
			name: "接收者普通字段遮蔽顶层sig",
			src:  "package p\nsig count = 0\ntype T struct { count int }\nfunc (t T) get() int { return t.count }\n",
			want: "return t.count",
			not:  "t.count()",
		},
		{
			name: "链式sig字段",
			src:  "package p\ntype Inner struct { sig v int }\ntype Outer struct { in Inner }\nfunc f(o Outer) { o.in.v = 3 }\n",
			want: "o.in.v(3)",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := Parse(tc.src)
			if got := Print(root); got != tc.src {
				t.Fatalf("round-trip 不一致: got %q want %q", got, tc.src)
			}
			got := GenerateGoFromTree(root)
			if !strings.Contains(got, tc.want) {
				t.Errorf("生成不含 %q:\n%s", tc.want, got)
			}
			if tc.not != "" && strings.Contains(got, tc.not) {
				t.Errorf("生成不该含 %q:\n%s", tc.not, got)
			}
			if Print(root) != tc.src {
				t.Error("生成改写了输入树")
			}
		})
	}
}

// TestScopeBindingFacts 直接验证绑定事实：声明叶 / 引用叶的 Bind、Kind、Type、Sig。
func TestScopeBindingFacts(t *testing.T) {
	src := "package p\nsig n = 0\ntype T struct { sig count int; plain int }\nfunc f(n int, t T) int { t.count = 7; t.plain = 1; return n }\n"
	root := Parse(src)
	r := Resolve(root)

	findIdent := func(name string, afterFrom int) *Node {
		var found *Node
		walk(root, func(n *Node) bool {
			if n.Kind == NIdent && n.Name == name && n.From >= afterFrom {
				found = n
			}
			return true
		})
		return found
	}

	// 参数 n 的声明叶：BParam，非 sig，类型 int。
	paramN := findIdent("n", 0)
	// 取函数体内 return n 的 n（最后一个 n）——用 From 更大的。
	var retN *Node
	walk(root, func(n *Node) bool {
		if n.Kind == NIdent && n.Name == "n" && n.Bind != nil && n.Bind.Kind == BParam {
			retN = n // 参数声明叶与 return 引用都绑到 param binding
		}
		return true
	})
	if paramN == nil || paramN.Bind == nil {
		t.Fatal("参数 n 无绑定")
	}
	if paramN.Bind.Kind != BParam || paramN.Bind.IsSig() {
		t.Errorf("参数 n 应为 BParam 非 sig, got %s sig=%v", paramN.Bind.Kind, paramN.Bind.Sig)
	}
	if got := r.TypeOfRef(paramN).String(); got != "int" {
		t.Errorf("参数 n 类型应为 int, got %q", got)
	}
	_ = retN

	// sig 字段 count：绑定到 BField 且 Sig=true；plain 字段 Sig=false。
	var countField, plainField *Binding
	for _, b := range r.fieldTable["T"] {
		if b.Name == "count" {
			countField = b
		}
		if b.Name == "plain" {
			plainField = b
		}
	}
	if countField == nil || !countField.Sig {
		t.Error("T.count 应为 sig 字段")
	}
	if plainField == nil || plainField.Sig {
		t.Error("T.plain 应为普通字段")
	}
	if got := r.TypeOfRef(&Node{Bind: countField}).String(); !strings.Contains(got, "Signal") {
		t.Errorf("sig 字段类型应含 Signal, got %q", got)
	}
}

// TestScopeSelectorByType 验证 selector 按 receiver 类型精确判定：
// 同名 count 在 struct A 是 sig 字段（改写），在 struct B 是普通字段（保持）——
// 不再按字段名全局匹配，这是「遍历到节点知道它对应什么类型」的直接证据。
func TestScopeSelectorByType(t *testing.T) {
	src := "package p\ntype A struct { sig count int }\ntype B struct { count int }\nfunc f(a A, b B) { a.count = 1; b.count = 2 }\n"
	root := Parse(src)
	if got := Print(root); got != src {
		t.Fatalf("round-trip 不一致: %q", got)
	}
	got := GenerateGoFromTree(root)
	if !strings.Contains(got, "a.count(1)") {
		t.Errorf("A.count 是 sig 字段，应生成 a.count(1):\n%s", got)
	}
	if !strings.Contains(got, "b.count = 2") {
		t.Errorf("B.count 是普通字段，应保持 b.count = 2:\n%s", got)
	}
}

// TestScopeRoots 验证文件作用域可见性：顶层 sig 在函数中可见，未声明名 Bind 为 nil。
func TestScopeRoots(t *testing.T) {
	src := "package p\nsig g = 1\nfunc f() int { return g + missing }\n"
	root := Parse(src)
	r := Resolve(root)
	var gRef, missing *Node
	walk(root, func(n *Node) bool {
		if n.Kind == NIdent && n.Name == "g" && n.Bind != nil && !r.IsDeclName(n) {
			gRef = n
		}
		if n.Kind == NIdent && n.Name == "missing" {
			missing = n
		}
		return true
	})
	if gRef == nil || !gRef.Bind.IsSig() {
		t.Error("顶层 sig g 在函数中应可解析为 sig")
	}
	if missing != nil && missing.Bind != nil {
		t.Errorf("未声明名 missing 不应有绑定, got %s", missing.Bind.Kind)
	}
}
