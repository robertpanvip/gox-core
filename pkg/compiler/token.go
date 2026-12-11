// Package compiler 把 .gx 源码转译为等价的、可直接 go build 的标准 Go 源码。
//
// GX = Go 语法 + 语法糖（pub / enum / JSX / 外部符号小写调用 / is 类型守卫 /
// 联合类型擦除 / 模板字符串 / 参数默认值 / Lambda / 对象字面量 / 对象解构 / Signal 响应式 /
// 错误传播 f()?）。其中错误传播 x := f()? 从 (T, error) 取 T、有错即 return 当前函数零值+error，
// 纯编译期 desugar、零运行时依赖；? 独占错误传播，GX 不支持三元 ?:。
// 转译分两段：先由 analyze 建立 GX 语义层（符号表 / 联合类型 / is 收窄 / GX 原生诊断），
// 再由各 desugar 层在 token 流上改写（每一层保留原始位置，emit 时产出 sourcemap 原始数据）。
// 类型合法性由 GX 语义层主责；go/types（buildcheck）只兜底检查降级代码的合法性，如 TS 之于 JS。
package compiler

import "unicode"

// Kind 是 token 类别。Space/Newline 作为 token 保留，使输出无损还原未改写的源码格式。
type Kind int

const (
	Space    Kind = iota // 横向空白（空格/Tab）
	Newline              // \n 或 \r\n
	Ident                // 标识符 / 关键字
	Number               // 数字字面量
	String               // 字符串字面量（含引号）
	Template             // 模板字符串字面量（含反引号，内部有 ${...} 插值）
	Rune                 // rune 字面量
	Comment              // 行注释或块注释
	Operator             // 运算符 / 标点
	JSX                  // 一个完整 JSX 元素的原文
	EOF
)

func (k Kind) String() string {
	switch k {
	case Space:
		return "space"
	case Newline:
		return "newline"
	case Ident:
		return "ident"
	case Number:
		return "number"
	case String:
		return "string"
	case Template:
		return "template"
	case Rune:
		return "rune"
	case Comment:
		return "comment"
	case Operator:
		return "operator"
	case JSX:
		return "jsx"
	case EOF:
		return "eof"
	}
	return "?"
}

// Pos 是 1 基的源码位置，Offset 是 0 基字节偏移。
type Pos struct {
	Offset int
	Line   int
	Col    int
}

var NoPos = Pos{}

func (p Pos) valid() bool { return p.Line > 0 }

// Token 是词法单元。Skip 供各转换层标记「删除」；Origin 供生成 token 标注来源。
type Token struct {
	Kind    Kind
	Text    string
	Pos     Pos
	Skip    bool
	IsGen   bool // 由转换层生成（sourcemap 仍按 Pos 映射）
	NoLower bool // 大写来自 pub 提升（声明/引用还原），pubonly emit 阶段禁止降级

	// 为何需要 NoLower：管线中途 pub 声明 foo 会被提升成 Foo、其引用经 restoreRefs
	// 也改写为 Foo；此时原始书写名已丢失，emit 若只按文本查 caseMap，会把 pub 提升的
	// Foo 与「无 pub 大写声明 Foo」混为一谈而误降。提升处打标记后，emit 按标记跳过，
	// 使两者文本同为 Foo 仍能正确分流（依据符号 IsPub，而非文本猜测）。
}

func (t Token) is(text string) bool { return t.Kind == Ident && t.Text == text }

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
