package frontast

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
