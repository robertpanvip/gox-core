// Package syntaxapi 承载 GX 语义层与编译管线的公共数据契约（纯数据类型 +
// 词法位置编码），不依赖 token 流构建逻辑，供 compiler / gxcore / CLI / LSP
// 等各层共享，避免相互之间形成对具体实现的耦合。
//
// 本文件从 pkg/syntax 迁入：Type 及其方法、Symbol / NarrowFact / Guard /
// ElseShadow / GXDiagnostic / FuncSig 及其辅助函数。这些类型只含 Pos / Token /
// Type 与标准库依赖，是自包含的数据载体。
package syntaxapi

import (
	"fmt"
	"strings"
)

// Pos 是 1 基的源码位置，Offset 是 0 基字节偏移。
type Pos struct {
	Offset int
	Line   int
	Col    int
}

var NoPos = Pos{}

// Token 是词法单元。字段定义与 syntax 保持一致，供 Guard 中保留原始 token。
// 词法器本体（Lexer/New/AllTokens）仍在 syntax，阶段 C 再迁入本包。
type Token struct {
	Kind    Kind
	Text    string
	Pos     Pos
	Skip    bool
	IsGen   bool
	NoLower bool
}

// Kind 是 token 类别，与 syntax.Kind 取值一致。
type Kind int

const (
	Space Kind = iota
	Newline
	Ident
	Number
	String
	Template
	Rune
	Comment
	Operator
	JSX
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

// Valid 报告位置是否有效（Line > 0）。原 syntax 包内为 unexported 的 valid()，
// 类型迁入本包后导出，供 syntax / compiler 调用。
func (p Pos) Valid() bool { return p.Line > 0 }

// Is 报告 token 是否为指定文本的标识符。原 syntax 包内为 unexported 的 is()，
// 类型迁入本包后导出。
func (t Token) Is(text string) bool { return t.Kind == Ident && t.Text == text }

// Type 是 GX 类型层的最小类型表示。联合用 Members（长度 >=2）表达，
// 非联合用 Name 表达；"any" / "unknown" 是特殊名字，表示无约束或未能推断。
type Type struct {
	Name    string
	Members []Type
}

func (t Type) IsUnion() bool { return len(t.Members) >= 2 }

func (t Type) String() string {
	if !t.IsUnion() {
		if t.Name == "" {
			return "unknown"
		}
		return t.Name
	}
	parts := make([]string, 0, len(t.Members))
	for _, m := range t.Members {
		parts = append(parts, m.String())
	}
	return strings.Join(parts, "|")
}

func (t Type) Has(member string) bool {
	if t.Name == "any" {
		return true
	}
	if t.IsUnion() {
		for _, m := range t.Members {
			if m.String() == member {
				return true
			}
		}
		return false
	}
	return t.Name == member
}

func (t Type) Accepts(value string, untyped bool) bool {
	if t.Name == "any" {
		return true
	}
	if value == "" {
		return false
	}
	candidates := []Type{t}
	if t.IsUnion() {
		candidates = t.Members
	}
	for _, c := range candidates {
		if assignableTo(c.String(), value, untyped) {
			return true
		}
	}
	return false
}

func assignableTo(target, value string, untyped bool) bool {
	if target == value || target == "any" {
		return true
	}
	if !untyped {
		return false
	}
	if value == "int-lit" {
		return isIntegerType(target) || isFloatType(target) || isComplexType(target)
	}
	if value == "neg-int-lit" {
		if isUnsignedType(target) {
			return false
		}
		return isSignedIntegerType(target) || isFloatType(target) || isComplexType(target)
	}
	if value == "float-lit" {
		return isFloatType(target) || isComplexType(target)
	}
	if value == "rune-lit" {
		return isIntegerType(target) || isFloatType(target) || target == "rune"
	}
	if value == "string-lit" {
		return isStringType(target)
	}
	if value == "bool-lit" {
		return target == "bool"
	}
	return false
}

func isIntegerType(s string) bool { return isSignedIntegerType(s) || isUnsignedType(s) }

func isSignedIntegerType(s string) bool {
	switch s {
	case "int", "int8", "int16", "int32", "int64", "rune":
		return true
	}
	return false
}

func isUnsignedType(s string) bool {
	switch s {
	case "uint", "uint8", "uint16", "uint32", "uint64", "uintptr", "byte":
		return true
	}
	return false
}

func isFloatType(s string) bool   { return s == "float32" || s == "float64" }
func isComplexType(s string) bool { return s == "complex64" || s == "complex128" }
func isStringType(s string) bool  { return s == "string" }

func (t Type) Without(member string) Type {
	if !t.IsUnion() {
		return t
	}
	var rest []Type
	for _, m := range t.Members {
		if m.String() != member {
			rest = append(rest, m)
		}
	}
	switch len(rest) {
	case 0:
		return Type{Name: "never"}
	case 1:
		return rest[0]
	default:
		return Type{Members: rest}
	}
}

// Symbol 是变量声明的符号：名字、声明类型、声明下标与可见作用域（token 下标区间）。
type Symbol struct {
	Name      string
	Type      Type
	DeclIdx   int
	ScopeFrom int
	ScopeTo   int
}

// NarrowFact 表示在 token 下标 [From, To) 内，变量 Var 的有效类型被收窄为 Type。
type NarrowFact struct {
	Var      string
	Type     Type
	From     int
	To       int
	Shadowed bool
}

// Guard 是一个已识别的 is 守卫，供 desugar 生成 comma-ok 断言使用。
type Guard struct {
	Pos          Pos
	EndPos       Pos
	Recv         string
	RecvPos      Pos
	Target       Type
	TypeToks     []Token
	ThenUsesRecv bool
	RecvToks     []Token
	TailToks     []Token
	LeadToks     []Token
	Negated      bool
	CondUsesRecv bool
}

// ElseShadow 描述一个 else 分支可注入的 shadow。
type ElseShadow struct {
	Recv    string
	RecvPos Pos
	Narrow  Type
}

// GXDiagnostic 是 GX 语义层产出的一条诊断，位置为 GX 源码坐标（1 基）。
type GXDiagnostic struct {
	Pos     Pos
	Code    string
	Message string
}

// AppendDiag 追加一条 GX 诊断到 diags；diags 为 nil 时静默。
func AppendDiag(diags *[]GXDiagnostic, pos Pos, code, msg string) {
	if diags != nil {
		*diags = append(*diags, GXDiagnostic{Pos: pos, Code: code, Message: msg})
	}
}

func (d GXDiagnostic) String() string {
	return fmt.Sprintf("%d:%d: %s: %s", d.Pos.Line, d.Pos.Col, d.Code, d.Message)
}

// FuncSig 是一个函数声明的签名记录。
type FuncSig struct {
	Name     string
	Params   []Type
	Results  []Type
	BodyFrom int
	BodyTo   int
}
