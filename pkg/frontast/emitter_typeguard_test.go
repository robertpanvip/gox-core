package frontast

import (
	"strings"
	"testing"
)

// TestEmitterTypeGuardParity 对拍 compiler.transformTypeGuard 的全部已实现形态：
// 简单守卫 / 取反 / 前置 lead / 尾部 tail / selector / 复合类型 / then 不用 recv
// / else 链排除法收窄。断言 token 级等价（忽略空白），与 compiler 测试口径一致。
func TestEmitterTypeGuardParity(t *testing.T) {
	cases := []struct{ name, src string }{
		{"simple", "package main\nfunc f(x int|string) { if x is int { println(x) } }\n"},
		{"negated", "package main\nfunc f(x int|string) { if !(x is int) { println(\"no\") } }\n"},
		{"lead", "package main\nfunc f(x int|string) { flag := true; if flag && x is int { println(x) } }\n"},
		{"tail", "package main\nfunc f(x int|string) { if x is int && x > 0 { println(x) } }\n"},
		{"leadtail", "package main\nfunc f(x int|string) { flag := true; if flag && x is int && x > 0 { println(x) } }\n"},
		{"leadrecv", "package main\nfunc f(x any) { if x != nil && x is int { println(x) } }\n"},
		{"selector", "package main\ntype B struct{ val any }\nfunc f(b B) { if b.val is int { println(b.val) } }\n"},
		{"slicetype", "package main\nfunc f(x any) { if x is []int { println(x) } }\n"},
		{"maptype", "package main\nfunc f(x any) { if x is map[string]int { println(x) } }\n"},
		{"notuserecv", "package main\nfunc f(x int|string) { if x is int { println(1) } }\n"},
		{"multiline", "package main\nfunc f(x any){\nif x is int {\nprintln(x)\n}\n}\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assertGoParity(t, c.src)
		})
	}
}

// TestEmitterTypeGuardElse 覆盖 else 链：末 else 块是否注入排除法 shadow 取决于
// 剩余联合成员是否为单一具体类型、且块内是否真的用到被守卫变量。
func TestEmitterTypeGuardElse(t *testing.T) {
	cases := []struct{ name, src string }{
		{"else-noUseRecv", "package main\nfunc f(x int|string) { if x is int { println(x) } else { println(\"no\") } }\n"},
		{"else-useRecv", "package main\nfunc f(x int|string) { if x is int { println(x) } else { println(x) } }\n"},
		{"else-union3", "package main\nfunc f(x int|string|bool) { if x is int { println(x) } else { println(x) } }\n"},
		{"elseif", "package main\nfunc f(x int|string|bool) { if x is int { println(x) } else if x is string { println(x) } else { println(x) } }\n"},
		{"elseif2", "package main\nfunc f(x int|string) { if x is int { println(x) } else if x is string { println(x) } else { println(x) } }\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assertGoParity(t, c.src)
		})
	}
}

// TestEmitterTypeGuardUniqueNames 相邻守卫的临时变量后缀取各自 if token 行列，互不相同。
func TestEmitterTypeGuardUniqueNames(t *testing.T) {
	src := "package main\nfunc f(x any){\nif x is int {\nprintln(x)\n}\nif x is string {\nprintln(x)\n}\n}\n"
	got := GenerateGoFromTree(Parse(src))
	if !strings.Contains(got, "__gx_v_3_1") || !strings.Contains(got, "__gx_v_6_1") {
		t.Errorf("临时变量后缀应取各自 if 行列，got:\n%s", got)
	}
}

// TestEmitterTypeGuardRoundTripUnchanged 确认降级生成不回写树：Print(Parse(src)) 恒等。
func TestEmitterTypeGuardRoundTripUnchanged(t *testing.T) {
	src := "package main\nfunc f(x int|string) { if x is int { println(x) } else { println(x) } }\n"
	_ = GenerateGoFromTree(Parse(src))
	if got := Print(Parse(src)); got != src {
		t.Errorf("生成后树被污染：\n got=%q\nwant=%q", got, src)
	}
}
