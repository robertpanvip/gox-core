// align_full_test.go —— 第88发：compiler 全缺口迁移的真实对拍守护。
//
// 覆盖本轮补齐的全部环节，均以 gxsyntax.Compile 产物为基准（忽略空白 token）：
//  1. 函数参数默认值：声明剥离 + 调用点补缺（stripDefaults / expandDefaultsByTree）。
//  2. struct 字段默认值：声明剥离 + 具名字面量补全 + genD mask/applyDefaults。
//  3. sig 字段构造三档包装（普通字面量 P{name:...}）。
//  4. 指针 props 补 &（adaptPtrCompositeArgs）。
//  5. For 具名类型别名 key 的 comparable（零装箱快路径）。
//  6. ReconcileImports：scene/list/strconv 别名统一 + nocollections pragma。
//  7. 诊断：7 类码对齐；InvalidGo 闸门。
package frontast

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/gxsyntax"
)

// ---------------------------------------------------------------------------
// 1. 函数参数默认值
// ---------------------------------------------------------------------------

func TestAlignDefaultParams(t *testing.T) {
	for _, c := range defaultParamsCases {
		t.Run(c.name, func(t *testing.T) { assertGoParity(t, c.src) })
	}
}

// ---------------------------------------------------------------------------
// 2+3. struct 字段默认值 / genD / sig 字段构造
// ---------------------------------------------------------------------------

func TestAlignFieldDefaults(t *testing.T) {
	for _, c := range fieldDefaultsParityCases {
		t.Run(c.name, func(t *testing.T) { assertGoParity(t, c.src) })
	}
}

func TestAlignExplicitSigValue(t *testing.T) {
	for _, c := range explicitSigValueCases {
		t.Run(c.name, func(t *testing.T) { assertGoParity(t, c.src) })
	}
}

// ---------------------------------------------------------------------------
// 4. 指针 props 补 &
func TestAlignPtrArgs(t *testing.T) {
	cases := []string{
		"package main\ntype CardProps struct { title string; width int }\nfunc Card(props *CardProps) int { return 1 }\nfunc main() { _ = Card(CardProps{title:\"x\", width:2}) }\n",
		"package main\ntype P struct { a string }\nfunc f(p *P) int { return 1 }\nfunc main() { _ = f(P{a:\"x\"}); _ = f(&P{a:\"y\"}) }\n",
		"package main\ntype P struct { a string }\nfunc f(p P) int { return 1 }\nfunc main() { _ = f(P{a:\"x\"}) }\n",
	}
	for _, src := range cases {
		assertGoParity(t, src)
	}
}

// ---------------------------------------------------------------------------
// 5. For 具名类型别名 key 的 comparable（零装箱快路径）
// ---------------------------------------------------------------------------

func TestAlignForNamedKeyComparable(t *testing.T) {
	cases := []string{
		"package main\nimport \"github.com/robertpanvip/gox-core/runtime/scene\"\ntype ID int\ntype User struct { id ID; name string }\nfunc f(users []User) { _ = <For each={users} key={(u User) => u.id}>{(u User) => <li>{u.name}</li>}</For> }\n",
		"package main\nimport \"github.com/robertpanvip/gox-core/runtime/scene\"\ntype ID = int\ntype User struct { id ID; name string }\nfunc f(users []User) { _ = <For each={users} key={(u User) => u.id}>{(u User) => <li>{u.name}</li>}</For> }\n",
	}
	for _, src := range cases {
		assertGoParity(t, src)
		got := GenerateGoFromTree(Parse(src))
		if !strings.Contains(got, "ForGetterOfSignalTyped") {
			t.Errorf("具名别名 key 应走零装箱 Typed 快路径，got=%q", got)
		}
	}
}

// ---------------------------------------------------------------------------
// 6. ReconcileImports + pragma
// ---------------------------------------------------------------------------

func TestAlignImportAlias(t *testing.T) {
	cases := []string{
		"package main\nimport L \"github.com/robertpanvip/gox-core/runtime/list\"\nfunc f() int { xs := []int{1,2,3}; return xs.len() }\n",
		"package main\nimport S \"github.com/robertpanvip/gox-core/runtime/scene\"\nfunc f() string { return <div>x</div> }\n",
		"package main\nimport \"github.com/robertpanvip/gox-core/runtime/scene\"\nfunc f() string { return <div>x</div> }\n",
		"package main\nimport st \"strconv\"\nfunc f() string { return `${st.itoa(1)}` }\n",
		"package main\nimport S \"github.com/robertpanvip/gox-core/runtime/signal\"\nsig n = 1\nlet d = S.computed(() => n)\nfunc f(){ _ = d }\n",
		"package main\n// gx:nocollections\nfunc f() int { xs := []int{1,2,3}; return xs.len() }\n",
	}
	for _, src := range cases {
		assertGoParity(t, src)
	}
}

// ---------------------------------------------------------------------------
// 7. 诊断码对齐
// ---------------------------------------------------------------------------

func TestAlignDiagnostics(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string // 期望出现的诊断码；空表示无诊断
	}{
		{"explicit-sig-call", "package main\nsig count = 0\nfunc f(){ _ = count() }\n", "no-explicit-sig-call"},
		{"raw-api", "package main\nimport \"github.com/robertpanvip/gox-core/runtime/signal\"\nfunc f(){ _ = Signal.New(1) }\n", "no-raw-signal-api"},
		// 小写成员是 GX 官方语法糖，不得误报（widgets/examples 里大量使用，
		// 误报会导致生产切换后组件库全部构建失败）。
		{"computed-sugar", "package main\nsig n = 0\nfunc f(){ _ = Signal.computed(() => n) }\n", ""},
		{"effect-sugar", "package main\nsig n = 0\nfunc f(){ Signal.effect(() => { _ = n }) }\n", ""},
		{"cross-thread", "package main\nsig count = 0\nfunc f(){ go func(){ count = 1 }() }\n", "signal-cross-thread"},
		{"unterminated-string", "package main\nfunc f(){ s := \"abc }\n", "unterminated-string"},
		{"unterminated-comment", "package main\n/* unclosed comment\nfunc f(){}\n", "unterminated-comment"},
		{"field-method", "package main\ntype P struct { run func() }\nfunc (p P) run() {}\n", "field-method-call-ambiguity"},
		{"stranded-is-or", "package main\nfunc f(v int){ if v is int || v is string {} }\n", "stranded-is"},
		{"stranded-is-union", "package main\nfunc f(v any){ if v is int|string {} }\n", "stranded-is"},
		{"clean-sig", "package main\nsig n = 0\nfunc f(){ _ = n }\n", ""},
		{"clean-guard", "package main\nfunc f(v any){ if v is int {} }\n", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			diags := Diagnose(Parse(c.src))
			if c.want == "" {
				if len(diags) != 0 {
					t.Errorf("不应有诊断，got=%v", diags)
				}
				return
			}
			found := false
			for _, d := range diags {
				if d.Code == c.want {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("期望诊断码 %q，got=%v", c.want, diags)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// 8. InvalidGo 闸门
// ---------------------------------------------------------------------------

func TestInvalidGoGate(t *testing.T) {
	clean := GenerateGoResult(Parse("package main\nfunc main(){}\n"))
	if clean.InvalidGo {
		t.Errorf("合法源码不应标 InvalidGo")
	}
	bad := GenerateGoResult(Parse("package main\nfunc f(){ s := \"abc }\n"))
	if !bad.InvalidGo {
		t.Errorf("未闭合字符串产物应标 InvalidGo")
	}
	if !strings.Contains(bad.GoSource, "package main") {
		t.Errorf("InvalidGo 时 GoSource 应保留")
	}
}

// 保留对 gxsyntax.Compile 的引用（对拍基准），确保包可用。
var _ = gxsyntax.Compile

// ---------------------------------------------------------------------------
// 9. 泛型实例化类型 T[A] 的 emit（widgets/theme.gx 等组件库真实缺口）
// ---------------------------------------------------------------------------

func TestAlignGenericInstantiation(t *testing.T) {
	cases := []string{
		"package p\ntype Context[T any] struct{ v T }\nfunc f() *Context[int] { return nil }\n",
		"package p\nfunc f() Context[int] { var x Context[int]; return x }\n",
		"package p\nvar x *Context[Theme]\n",
		"package p\nfunc f(a Context[int]) {}\n",
		"package p\nfunc f() Pair[int, string] { var x Pair[int, string]; return x }\n",
	}
	for i, src := range cases {
		got := GenerateGoFromTree(Parse(src))
		if !strings.Contains(got, "[") || strings.Contains(got, ".]") {
			t.Errorf("case %d 泛型实例化 emit 错误:\n%s", i, got)
		}
		// 产物必须是合法 Go（对齐 InvalidGo 闸门口径）。
		if _, err := gxsyntax.Compile("check.go", got); err != nil {
			t.Errorf("case %d emit 产物非法: %v\n%s", i, err, got)
		}
	}
}
