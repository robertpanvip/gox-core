package compiler

import "testing"

// E4 对拍：树驱动默认值补全 rewriteDefaultsByTree 必须与 expandDefaults 字节一致。
// 复用 b01/itoaQuick（定义在 exprast_union_parity_test.go，同包）。
// 逐 token 指纹比对全部属性——补全 token 的 Pos/IsGen 会影响后续 sourcemap 与
// emit，任何差异都不可接受。

func parityDefaultRewrite(t *testing.T, src string) {
	t.Helper()
	toks := New(src).AllTokens()
	clean, defs := stripDefaults(toks)
	if len(defs) == 0 {
		return // 无默认值：两条路径都直通
	}
	ast := ParseDefaultCalls(clean, defs)
	gotTree := rewriteDefaultsByTree(clean, ast)
	gotLegacy := expandDefaults(clean, defs)

	ft := unionTokenFingerprint(gotTree)
	fl := unionTokenFingerprint(gotLegacy)
	if ft != fl {
		t.Errorf("树驱动默认值补全与 expandDefaults 不一致\n--- tree ---\n%s\n--- legacy ---\n%s",
			unionTokensDump(gotTree), unionTokensDump(gotLegacy))
	}
}

func TestDefaultTreeRewriteParity(t *testing.T) {
	cases := []string{
		// 基本：尾部一个默认值
		`package main
func greet(name string, punct string = "!") string { return name + punct }
func main() { println(greet("hi")) }
`,
		// 尾部多个默认值，调用点补全多个
		`package main
func f(a int, b int = 2, c int = 3) int { return a + b + c }
func main() { println(f(1)) }
`,
		// 实参数刚好 = 形参数（不补）
		`package main
func f(a int, b int = 2) int { return a }
func main() { println(f(1, 9)) }
`,
		// 部分前置必填 + 尾部默认（补最后几位）
		`package main
func f(a int, b int, c int = 3, d int = 4) int { return a }
func main() { println(f(1, 2)) }
`,
		// 默认值是表达式（含 GX 语法）
		`package main
func f(a int, b int = 1 + 2) int { return a }
func main() { println(f(0)) }
`,
		// selector 调用不误补
		`package main
type S struct{}
func (S) f(a int, b int = 2) int { return a }
func main() { var s S; println(s.f(1)) }
`,
		// 多个调用点交错
		`package main
func f(a int, b int = 2) int { return a }
func main() { println(f(1)); println(f(3)) }
`,
		// 无默认值声明（直通）
		`package main
func f(a int) int { return a }
func main() { println(f(1)) }
`,
	}
	for i, src := range cases {
		t.Run("case#"+itoaQuick(i), func(t *testing.T) {
			parityDefaultRewrite(t, src)
		})
	}
}
