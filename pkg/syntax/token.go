// Package compiler 把 .gx 源码转译为等价的、可直接 go build 的标准 Go 源码。
//
// GX = Go 语法 + 语法糖（pub / enum / JSX / 外部符号小写调用 / is 类型守卫 /
// 联合类型擦除 / 模板字符串 / 参数默认值 / Lambda / 对象字面量 / 对象解构 / Signal 响应式 /
// 错误传播 f()?）。其中错误传播 x := f()? 从 (T, error) 取 T、有错即 return 当前函数零值+error，
// 纯编译期 desugar、零运行时依赖；? 独占错误传播，GX 不支持三元 ?:。
// 转译分两段：先由 analyze 建立 GX 语义层（符号表 / 联合类型 / is 收窄 / GX 原生诊断），
// 再由各 desugar 层在 token 流上改写（每一层保留原始位置，emit 时产出 sourcemap 原始数据）。
// 类型合法性由 GX 语义层主责；go/types（buildcheck）只兜底检查降级代码的合法性，如 TS 之于 JS。
package syntax

import (
	"unicode"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// 词法数据类型已迁入 pkg/syntaxapi，这里用类型别名保持全仓零改动兼容。
// 阶段 F 删除本包后，调用方只需把 import 从 syntax 换成 syntaxapi。
type (
	Kind  = syntaxapi.Kind
	Pos   = syntaxapi.Pos
	Token = syntaxapi.Token
)

const (
	Space    = syntaxapi.Space
	Newline  = syntaxapi.Newline
	Ident    = syntaxapi.Ident
	Number   = syntaxapi.Number
	String   = syntaxapi.String
	Template = syntaxapi.Template
	Rune     = syntaxapi.Rune
	Comment  = syntaxapi.Comment
	Operator = syntaxapi.Operator
	JSX      = syntaxapi.JSX
	EOF      = syntaxapi.EOF
)

var NoPos = syntaxapi.NoPos

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToLower(r[0])
	return string(r)
}

// ---------- token 构造 helper（供 jsx/enum 生成使用）----------

func tokIdent(s string, p Pos) Token  { return Token{Kind: Ident, Text: s, Pos: p, IsGen: true} }
func tokString(s string, p Pos) Token { return Token{Kind: String, Text: s, Pos: p, IsGen: true} }
func tokOp(s string, p Pos) Token     { return Token{Kind: Operator, Text: s, Pos: p, IsGen: true} }
func tokNewline(p Pos) Token          { return Token{Kind: Newline, Text: "\n", Pos: p, IsGen: true} }
func tokSpace(s string, p Pos) Token  { return Token{Kind: Space, Text: s, Pos: p, IsGen: true} }

// replaceRange 把 out 的 [from, to) 区间替换为 toks，返回新切片。
// from == to 时等价于在 from 处插入 toks。各 desugar 层按区间起点降序调用它，
// 保证前面的替换不影响尚未处理区间的下标。表达式与原内联写法完全一致。
func replaceRange(out []Token, from, to int, toks []Token) []Token {
	return append(out[:from], append(toks, out[to:]...)...)
}

// replaceRangeInPlace 与 replaceRange 语义相同，但在调用方预留的、容量足够的
// buf 上原地替换，避免每轮重新分配整个 token 流。契约：
//   - buf[:n] 是当前有效 token 流，n 为其逻辑长度；
//   - cap(buf) 必须 >= n - (to - from) + len(toks)，否则 panic（调用方按最大
//     替换次数预留容量）；
//   - toks 不得与 buf 共享底层数组（原地搬移会覆写 buf[from:] 之后的内容）。
//
// 尾部 [to, n) 移到 [from+len(toks), ...]，再写入 toks。
// 返回新的逻辑长度；数据落在同一个 buf 底层数组上。
func replaceRangeInPlace(buf []Token, n, from, to int, toks []Token) int {
	tail := n - to
	newN := from + len(toks) + tail
	// 尾部可能右移（净增长）或左移（净变短）。用内建 copy：它保证 memmove
	// 语义、自动按重叠方向选择复制顺序。切勿手写单向循环——左移时倒序会
	// 覆写尚未读取的源（守门测试 TestReplaceRangeInPlaceDescending 覆盖）。
	copy(buf[from+len(toks):newN], buf[to:n])
	copy(buf[from:], toks)
	return newN
}

// intSliceContains 判断下标 k 是否在 segs 中。供 sig 字段链等处复用，
// 避免各处重复手写线性查找闭包。
func intSliceContains(segs []int, k int) bool {
	for _, s := range segs {
		if s == k {
			return true
		}
	}
	return false
}
