package frontast

import (
	"strings"
	"testing"
)

// TestEmitterUnionErase 验证联合类型在所有位置擦除为 any。
func TestEmitterUnionErase(t *testing.T) {
	cases := []struct {
		name, src string
		want      []string
	}{
		{"返回位", "package p\nfunc f() int|string { return 1 }\n", []string{"func f() any { return 1 }"}},
		{"var位", "package p\nvar x int|string = 1\n", []string{"var x any = 1"}},
		{"struct字段", "package p\ntype S struct { x int|string }\n", []string{"x any"}},
		// 小写 type 名经 pub 降级为 p_Num（pub pass 已实现，见 emitter_pub_test）。
		{"类型别名", "package p\ntype Num = int|string\n", []string{"type p_Num = any"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := Parse(tc.src)
			before := Print(root)
			got := GenerateGoFromTree(root)
			for _, w := range tc.want {
				if !strings.Contains(normWS(got), normWS(w)) {
					t.Errorf("不含 %q:\n%s", w, got)
				}
			}
			if strings.Contains(got, "|") {
				t.Errorf("残留 | 联合符:\n%s", got)
			}
			if Print(root) != before || before != tc.src {
				t.Errorf("树被改写: %q", Print(root))
			}
		})
	}
}

// TestEmitterUnionGuard 验证函数参数联合守卫注入（token 级对拍 compiler）。
func TestEmitterUnionGuard(t *testing.T) {
	cases := []string{
		"package p\nfunc f(x int|string) any { return x }\n",
		"package p\nfunc f(a, b string|int) any { return a }\n",
		"package p\nfunc f(x []byte|*T) any { return x }\n",
	}
	for _, src := range cases {
		assertGoParity(t, src)
	}
	// 守卫关键片段（函数名/参数名/成员文本/panic 消息）。
	got := GenerateGoFromTree(Parse(cases[0]))
	for _, w := range []string{
		"switch x.(type)",
		"case int, string",
		"panic(\"gx: f: x expects int|string, got a non-matching type\")",
	} {
		if !strings.Contains(got, w) {
			t.Errorf("不含守卫片段 %q:\n%s", w, got)
		}
	}
}

// TestEmitterUnionParity 全形态对拍（忽略空白/注释）。
func TestEmitterUnionParity(t *testing.T) {
	// 注：含小写 type 声明的用例（Num/S）暂不做 compiler 全产物对拍——compiler 会
	// 做 pub 私有化（p_Num/p_S），该 pass 尚未搬成 emitRule，属下一个语法闭环。
	cases := []string{
		"package p\nfunc f(x int|string) any { return x }\n",
		"package p\nfunc f(a, b string|int) any { return a }\n",
		"package p\nfunc f() int|string { return 1 }\n",
		"package p\nvar x int|string = 1\n",
		"package p\nfunc f(x []byte|*T) any { return x }\n",
	}
	for _, src := range cases {
		assertGoParity(t, src)
	}
}
