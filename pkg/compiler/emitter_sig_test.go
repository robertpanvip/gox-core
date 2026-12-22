package compiler

import (
	"strings"
	"testing"
)

// TestEmitterSigDecl 验证 sig 声明降级 + import 注入：所有 sig 都降级为可调用的
// Signal[T] 值，使后续裸读调用化（n()）与 struct sig 字段语义一致。
//   - 无类型有初值 → var n = Signal.New(e)；
//   - 有类型有初值 → var n = Signal.New[T](e)；
//   - 无类型无初值 → var n = Signal.New[any](*new(any))；
//   - 有类型无初值 → var n = Signal.New[T](*new(T))。
func TestEmitterSigDecl(t *testing.T) {
	cases := []struct {
		name, src string
		want      []string
		notWant   []string
	}{
		{
			name: "无类型New",
			src:  "package p\nsig n = 0\n",
			want: []string{
				`import Signal "github.com/robertpanvip/gox-core/runtime/signal"`,
				"var n = Signal.New(0)",
			},
			notWant: []string{"sig "},
		},
		{
			name: "带类型Signal.New泛型",
			src:  "package p\nsig n int = 1\n",
			want: []string{"var n = Signal.New[int](1)"},
		},
		{
			name: "无初值any零值",
			src:  "package p\nsig n\n",
			want: []string{"var n = Signal.New[any](*new(any))"},
		},
		{
			name: "多sig单次import",
			src:  "package p\nsig a = 1\nsig b = 2\n",
			want: []string{"var a = Signal.New(1)", "var b = Signal.New(2)"},
		},
		{
			name: "右侧sig读补调用",
			src:  "package p\nsig a = 1\nsig b = a\n",
			want: []string{"var b = Signal.New(a())"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := Parse(tc.src)
			before := Print(root)
			got := GenerateGoFromTree(root)
			for _, w := range tc.want {
				if !strings.Contains(normWS(got), normWS(w)) {
					t.Errorf("生成结果不含 %q:\n%s", w, got)
				}
			}
			for _, nw := range tc.notWant {
				if strings.Contains(got, nw) {
					t.Errorf("生成结果不应含 %q:\n%s", nw, got)
				}
			}
			// 多 sig 只注入一次 import。
			if strings.Count(got, "runtime/signal") > 1 {
				t.Errorf("Signal import 注入多次:\n%s", got)
			}
			if Print(root) != before || before != tc.src {
				t.Errorf("输入树被改写: %q", Print(root))
			}
		})
	}
}

// TestEmitterSigDeclWithImport 验证源码已有 import 时，Signal import 插在 package 后、
// 原 import 保留在后（对齐 compiler 注入顺序）。
func TestEmitterSigDeclWithImport(t *testing.T) {
	assertGoParity(t, "package p\nimport \"fmt\"\nsig n = 1\n")
}

// TestEmitterSigDeclParity 对照 compiler 产物（忽略纯空白）。
func TestEmitterSigDeclParity(t *testing.T) {
	cases := []string{
		"package p\nsig n = 0\nfunc f() int { return n }\n",
		"package p\nsig n int = 1\nfunc f() int { return n }\n",
		"package p\nsig n\nfunc f() { n = 1 }\n",
		"package p\nsig name string = \"a\"\n",
		"package p\nsig a = 1\nsig b = 2\n",
		"package p\nsig a = 1\nsig b = a\n",
	}
	for _, src := range cases {
		assertGoParity(t, src)
	}
}
