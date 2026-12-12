package compiler

import (
	"strings"
	"testing"
)

// E4 对拍：树驱动擦除 rewriteUnionsByTree 必须与 transformUnion 字节一致。
// 覆盖 var/const/type 声明、函数参数/返回值/接收者、struct 字段、多成员、
// 限定/复合成员、泛型、pub 字段、匿名函数、分组声明，以及位运算/无类型初始化
// 等不应被碰的形态。
//
// 注意：这里逐 token 比较全部属性（含 Pos/IsGen），而非仅拼接文本——因为
// runUnion 后续 insertUnionGuards 依赖擦除后的 token 下标与 Pos 锚点，任何
// token 数量或属性差异都会在守卫插入阶段放大。

func unionTokenFingerprint(toks []Token) string {
	var sb strings.Builder
	for _, t := range toks {
		// Kind 用数值，Pos 用 Offset/Line/Col，属性用 0/1，分隔符隔离以免粘连。
		sb.WriteString(strings.Join([]string{
			itoaQuick(int(t.Kind)),
			t.Text,
			itoaQuick(t.Pos.Offset),
			itoaQuick(t.Pos.Line),
			itoaQuick(t.Pos.Col),
			b01(t.Skip), b01(t.IsGen), b01(t.NoLower),
		}, "|"))
		sb.WriteByte(';')
	}
	return sb.String()
}

func b01(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

func itoaQuick(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func parityUnionRewrite(t *testing.T, src string) {
	t.Helper()
	toks := New(src).AllTokens()
	ast := ParseUnionExprs(toks)
	gotTree := rewriteUnionsByTree(toks, ast)
	gotLegacy := transformUnion(toks)

	ft := unionTokenFingerprint(gotTree)
	fl := unionTokenFingerprint(gotLegacy)
	if ft != fl {
		t.Errorf("树驱动联合擦除与 transformUnion 不一致\n--- tree ---\n%s\n--- legacy ---\n%s",
			unionTokensDump(gotTree), unionTokensDump(gotLegacy))
	}
	// 无联合时两条路径都应直通（同一底层切片，指纹自然相等；显式断言节点数）。
	if len(ast.Nodes()) == 0 && len(gotTree) != len(toks) {
		t.Errorf("无联合时不应改变 token 数量: got %d want %d", len(gotTree), len(toks))
	}
}

func unionTokensDump(toks []Token) string {
	var sb strings.Builder
	for _, t := range toks {
		if t.Skip {
			continue
		}
		sb.WriteString(t.Text)
	}
	return sb.String()
}

func TestUnionTreeRewriteParity(t *testing.T) {
	cases := []string{
		// var 声明 + 多成员
		`package main
var x int | string
func main() {}
`,
		// 函数参数与返回值
		`package main
func f(v int | string) int | float64 { return 0 }
func main() {}
`,
		// type 别名 + 限定/复合成员
		`package main
type Num = int | float64 | pkg.Type | []byte | *T
func main() {}
`,
		// struct 字段（含 pub）
		`package main
type S struct {
    a int | string
    pub b bool | int
}
func main() {}
`,
		// 分组声明
		`package main
var (
    a int | string
    b bool | int
)
func main() {}
`,
		// 泛型类型别名 / 泛型函数参数
		`package main
type Box[T any] = T | int
func g[T any](v T | string) {}
func main() {}
`,
		// 方法接收者参数联合
		`package main
type S struct{}
func (s S) m(v int | string) {}
func main() {}
`,
		// 匿名函数参数联合
		`package main
func main() {
    f := func(v int | string) {}
    _ = f
}
`,
		// 不应碰：函数体位运算
		`package main
func main() { a := 1 | 2; println(a) }
`,
		// 不应碰：无类型初始化（含 | 表达式）
		`package main
func main() { x := 1 | 2; _ = x }
`,
		// 不应碰：显式类型 + 初始化（类型段有 |）
		`package main
func main() { var x int | string = nil; _ = x }
`,
		// 完全无联合
		`package main
var x int
func main() { println(x) }
`,
		// 多个联合交错
		`package main
var a int | string
var b bool | int
func f(x int | string, y bool | int) (int | string) { return 0 }
func main() {}
`,
	}
	for i, src := range cases {
		t.Run("case#"+itoaQuick(i), func(t *testing.T) {
			parityUnionRewrite(t, src)
		})
	}
}
