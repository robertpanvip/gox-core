package compiler

import (
	"strings"
	"testing"
)

// TestEmitterSigReadWrite 验证用户钦定范式：遍历节点时按类型即时改写，
// sig 读加 ()、写改 name(v)，且输入树不变。
func TestEmitterSigReadWrite(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{
			name: "sig 变量读加 ()",
			src:  "package p\nsig n = 0\nfunc f() int { return n }\n",
			want: "n()",
		},
		{
			name: "sig 变量写改 n(v)",
			src:  "package p\nsig n = 0\nfunc f() { n = 5 }\n",
			want: "n(5)",
		},
		{
			name: "sig 字段读 p.f()",
			src:  "package p\ntype T struct { sig count int }\nfunc f(t T) int { return t.count }\n",
			want: "t.count()",
		},
		{
			name: "sig 字段写 p.f(v)",
			src:  "package p\ntype T struct { sig count int }\nfunc f(t T) { t.count = 7 }\n",
			want: "t.count(7)",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := Parse(tc.src)
			before := Print(root)
			got := GenerateGoFromTree(root)
			if !strings.Contains(got, tc.want) {
				t.Errorf("生成结果不含 %q:\n%s", tc.want, got)
			}
			if Print(root) != before || before != tc.src {
				t.Errorf("输入树被改写: %q", Print(root))
			}
			// sourcemap 与生成同源：结果非空、来源可查。
			if got == "" {
				t.Error("生成结果为空")
			}
		})
	}
}

// TestEmitterReadOnlyInvariant 验证 emitter 不修改树：任意源码 Generate 后 Print 仍恒等。
func TestEmitterReadOnlyInvariant(t *testing.T) {
	srcs := []string{
		"package p\nsig n = 0\nfunc f(){ n = n + 1 }\n",
		"package p\ntype T struct { sig c int }\nfunc f(t T){ t.c = t.c + 1 }\n",
		"package p\nfunc f(){ switch x { case 1: a(); default: b() } }\n",
	}
	for _, src := range srcs {
		root := Parse(src)
		_ = GenerateGoFromTree(root)
		if got := Print(root); got != src {
			t.Errorf("emitter 改写了树: got %q want %q", got, src)
		}
	}
}

// TestEmitterCustomRule 验证规则可扩展：加一条"把 return 1 改成 return 2"的规则。
func TestEmitterCustomRule(t *testing.T) {
	src := "package p\nfunc f() int { return 1 }\n"
	root := Parse(src)
	ctx := NewEmitCtx(root)
	e := NewEmitter(ctx)
	e.AddRule(func(n *Node, out *strings.Builder, _ *EmitCtx) bool {
		if n.Kind == NLit && n.Text() == "1" {
			out.WriteString("2")
			return true
		}
		return false
	})
	got := e.Emit(root)
	if !strings.Contains(got, "return 2") {
		t.Errorf("自定义规则未生效: %s", got)
	}
	if Print(root) != src {
		t.Error("自定义规则改写了输入树")
	}
}

// TestEmitterJsxArrowFuncSigWrite 验证 JSX 插值里的箭头函数按"函数"降级：
// 函数体中的 sig 写必须命中 emitSigAssign（name(s) / count(count()+10)），
// 而非被 token 流逐 token 误补成非法的 `name() = s`。
// 覆盖 func(...){} 与 ()=> 两种箭头形态，并确保 sigh 读、外部函数大小写仍正确。
func TestEmitterJsxArrowFuncSigWrite(t *testing.T) {
	header := "package p\nimport scene \"github.com/robertpanvip/gox-core/runtime/scene\"\nimport \"fmt\"\nsig name = \"op\"\nsig count = 0\n"
	cases := []struct {
		name      string
		expr      string
		want      string
		forbidden string
	}{
		{
			name:      "func 字面量简单写",
			expr:      `func(s string) { name = s }`,
			want:      "name(s)",
			forbidden: "name() = s",
		},
		{
			name:      "func 字面量复合写",
			expr:      `func(e scene.EventContext) { count = count + 10 }`,
			want:      "count(count() + 10)",
			forbidden: "count() = count() + 10",
		},
		{
			name:      "箭头 lambda 写+sig 读",
			expr:      `(e) => { name = fmt.sprint(count) }`,
			want:      "name(fmt.Sprint(count()))",
			forbidden: "name() =",
		},
		{
			name:      "箭头块体多语句",
			expr:      `(e) => { name = s; count = count + 1 }`,
			want:      "name(s); count(count() + 1)",
			forbidden: "name() =",
		},
		{
			name:      "箭头块体嵌套 if",
			expr:      `(e) => { if count > 0 { count = count - 1 } }`,
			want:      "if count() > 0 { count(count() - 1) }",
			forbidden: "count() =",
		},
		{
			name:      "箭头块体 return",
			expr:      `(e) => { name = s; return }`,
			want:      "name(s); return",
			forbidden: "name() =",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := header + "func f() any { return <div onClick={" + tc.expr + "}>x</div> }\n"
			root := Parse(src)
			got := GenerateGoFromTree(root)
			if !strings.Contains(got, tc.want) {
				t.Errorf("生成结果不含 %q:\n%s", tc.want, got)
			}
			if strings.Contains(got, tc.forbidden) {
				t.Errorf("生成结果含非法形态 %q:\n%s", tc.forbidden, got)
			}
			if Print(root) != src {
				t.Errorf("输入树被改写:\ngot %q\nwant %q", Print(root), src)
			}
		})
	}
}

// TestEmitterJsxHandlerParamTypeOptional 验证 onclick 等事件处理器不写参数类型时，
// 编译器自动补 handler 首参类型（原生元素默认 scene.EventContext）：
//   - 箭头函数 e => / (e) => / func(e){} 单参无类型 → func(e scene.EventContext)
//   - 多参时只有首参用契约类型，其余补 any（保证生成合法 Go）
//   - 已显式声明类型的参数保持原样
//   - 函数体内嵌套回调 lambda 不继承 handler 首参类型（首参仍 any）
func TestEmitterJsxHandlerParamTypeOptional(t *testing.T) {
	header := "package p\nimport scene \"github.com/robertpanvip/gox-core/runtime/scene\"\n"
	cases := []struct {
		name      string
		expr      string
		want      string
		forbidden string
	}{
		{
			name:      "箭头单参无括号",
			expr:      `e => { scene.println(e) }`,
			want:      "func(e scene.EventContext)",
			forbidden: "func(e any)",
		},
		{
			name:      "箭头单参带括号",
			expr:      `(e) => { scene.println(e) }`,
			want:      "func(e scene.EventContext)",
			forbidden: "func(e any)",
		},
		{
			name:      "箭头多参只补首参",
			expr:      `(e, x) => { scene.println(e) }`,
			want:      "func(e scene.EventContext,x any)",
			forbidden: "func(e scene.EventContext,x scene.EventContext)",
		},
		{
			name:      "普通函数字面量单参无类型",
			expr:      `func(e) { scene.println(e) }`,
			want:      "func(e scene.EventContext)",
			forbidden: "func(e)",
		},
		{
			name:      "普通函数字面量多参",
			expr:      `func(e, x) { scene.println(e) }`,
			want:      "func(e scene.EventContext, x any)",
			forbidden: "func(e, x)",
		},
		{
			name:      "显式类型保持原样",
			expr:      `func(e scene.EventContext) { scene.println(e) }`,
			want:      "func(e scene.EventContext)",
			forbidden: "",
		},
		{
			name:      "嵌套回调不继承 handler 类型",
			expr:      `e => { items.map(x => x + 1) }`,
			want:      "func(e scene.EventContext)",
			forbidden: "func(e scene.EventContext) { items.Map(func(x scene.EventContext)",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := header + "func f() any { return <div onClick={" + tc.expr + "}>x</div> }\n"
			got := GenerateGoFromTree(Parse(src))
			if !strings.Contains(got, tc.want) {
				t.Errorf("生成结果不含 %q:\n%s", tc.want, got)
			}
			if tc.forbidden != "" && strings.Contains(got, tc.forbidden) {
				t.Errorf("生成结果含非法/错误形态 %q:\n%s", tc.forbidden, got)
			}
		})
	}
}
