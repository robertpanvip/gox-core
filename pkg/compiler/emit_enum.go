// emit_enum.go —— GX enum 枚举降级（对齐 syntax.transformEnum/genEnumCode）。
//
// enum Color { red, green } → type p_Color int + const 组（iota）+ String() + parseColor()。
// enum 名/成员/类型引用在 pre-pass 建注册表，声明生成与引用改写共享，避免按名字猜。
//
// 严格只读：不改树，生成文本全部旁路输出；Print(Parse(src))==src 不变。
package compiler

import (
	"strconv"
	"strings"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// enumInfo 是单个 enum 的降级计划（pre-pass 计算，emit 与引用改写共享）。
type enumInfo struct {
	name       string // 源码书写名
	typeName   string // 降级类型名（p_Color / Color）
	constPre   string // 常量前缀（通常同 typeName）
	parseName  string // parse 函数名（parseColor / ParseColor）
	underlying string // int / string
	members    []EnumMemberInfo
	isPub      bool
	lowered    bool // 无 pub 且书写大写 → 类型引用需降为 p_ 前缀
}

// collectEnums 从所有 NEnum 节点建降级注册表。
func (c *EmitCtx) collectEnums(root *Node) {
	if root == nil {
		return
	}
	var infos []enumInfo
	walk(root, func(n *Node) bool {
		if n.Kind == NEnum {
			infos = append(infos, makeEnumInfo(n))
		}
		return true
	})
	for _, info := range infos {
		// 裸类型名引用改写（Color → p_Color，pub 时升序 Color）。
		c.enumTypes[info.name] = info.typeName
		if info.lowered {
			c.enumTypes[lowerFirstStr(info.name)] = info.typeName
		}
		for _, m := range info.members {
			cn := info.constPre + upperFirst(m.Name)
			// 点号引用 Color.Red → 常量名。
			c.enumMembers[info.name+"."+m.Name] = cn
			if info.lowered {
				c.enumMembers[lowerFirstStr(info.name)+"."+m.Name] = cn
			}
			// 拼接常量名 ColorRed → 常量名（pub 时保留、私有加 p_）。
			written := info.name + upperFirst(m.Name)
			if written != cn {
				c.enumConsts[written] = cn
			}
		}
		// parse 函数名拼接引用。
		c.enumConsts[lowerFirstStr(info.parseName)] = info.parseName
	}
}

// makeEnumInfo 按 syntax.genEnum 规则计算单个 enum 的降级计划。
func makeEnumInfo(n *Node) enumInfo {
	name := n.Name
	if name == "" {
		name = "enum"
	}
	under := n.EnumUnderlying
	if under != "string" {
		under = "int"
	}
	base := name
	lowered := false
	if n.IsPub {
		base = upperFirst(name)
	} else if isUpperStartName(name) {
		base = "p_" + name
		lowered = true
	}
	parsePre := "parse"
	if n.IsPub {
		parsePre = "Parse"
	}
	return enumInfo{
		name: name, typeName: base, constPre: base,
		parseName:  parsePre + upperFirst(name),
		underlying: under, members: n.EnumMembers, isPub: n.IsPub, lowered: lowered,
	}
}

// lowerFirstStr 首字母小写（rune 级，对齐 syntax.lowerFirst）。
func lowerFirstStr(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = toLowerRune(r[0])
	return string(r)
}

func toLowerRune(r rune) rune {
	if r >= 'A' && r <= 'Z' {
		return r + ('a' - 'A')
	}
	return r
}

// enumMemberConst 若 selector 是 enum 成员引用（Color.Red），返回改写后的常量名。
func (e *Emitter) enumMemberConst(n *Node) string {
	v, ok := n.View.(*SelectorView)
	if !ok || v.Base == nil || v.Field == nil {
		return ""
	}
	// base 可能是标识符（Color / color）或包限定，这里只认裸标识符。
	base := v.Base.Name
	if base == "" {
		return ""
	}
	key := base + "." + v.Field.Name
	if cn, ok := e.ctx.enumMembers[key]; ok {
		return cn
	}
	return ""
}

// ---------- 声明生成 ----------

// emitEnum 生成 enum 的 type + const + String() + Parse()（对齐 genEnumCode）。
func (e *Emitter) emitEnum(n *Node, b *strings.Builder) {
	info := makeEnumInfo(n)
	isInt := info.underlying == "int"
	if isInt {
		e.ctx.needImport(strconvImportLine)
	}

	// type <T> <underlying>
	b.WriteString("type ")
	b.WriteString(info.typeName)
	b.WriteString(" ")
	b.WriteString(info.underlying)
	b.WriteString("\nconst (\n")

	// 常量组：int 用 iota / 重复 lastExpr；string 用显式值（空值 → ""）。
	lastExpr := "iota"
	for _, m := range info.members {
		cn := info.constPre + upperFirst(m.Name)
		b.WriteString(cn)
		b.WriteString(" ")
		b.WriteString(info.typeName)
		val := strings.TrimSpace(m.Value)
		if !isInt {
			if val == "" {
				val = `""`
			}
			b.WriteString(" = ")
			b.WriteString(e.emitEnumValue(val, info))
			b.WriteString("\n")
			continue
		}
		if val != "" {
			lastExpr = val
		}
		b.WriteString(" = ")
		b.WriteString(e.emitEnumValue(lastExpr, info))
		b.WriteString("\n")
	}
	b.WriteString(")\n")

	// String()
	b.WriteString("func (x ")
	b.WriteString(info.typeName)
	b.WriteString(") String() string {")
	if !isInt {
		b.WriteString(" return string(x) }\n")
	} else {
		b.WriteString("\nswitch x {\n")
		for i, m := range info.members {
			if duplicateEnumValue(info, i) {
				continue
			}
			cn := info.constPre + upperFirst(m.Name)
			b.WriteString("case ")
			b.WriteString(cn)
			b.WriteString(":\nreturn ")
			b.WriteString(strconv.Quote(m.Name))
			b.WriteString("\n")
		}
		b.WriteString("}\nreturn strconv.Itoa(int(x))\n}\n")
	}

	// Parse()
	b.WriteString("func ")
	b.WriteString(info.parseName)
	b.WriteString("(s string) (")
	b.WriteString(info.typeName)
	b.WriteString(", bool) {\nswitch s {\n")
	seen := map[string]bool{}
	for _, m := range info.members {
		var key string
		if !isInt {
			v := strings.TrimSpace(m.Value)
			if v != "" {
				key = v
			} else {
				key = strconv.Quote(m.Name)
			}
		} else {
			key = strconv.Quote(m.Name)
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		cn := info.constPre + upperFirst(m.Name)
		b.WriteString("case ")
		b.WriteString(key)
		b.WriteString(":\nreturn ")
		b.WriteString(cn)
		b.WriteString(", true\n")
	}
	zero := "0"
	if !isInt {
		zero = `""`
	}
	b.WriteString("}\nreturn ")
	b.WriteString(zero)
	b.WriteString(", false\n}\n")
}

// emitEnumValue 输出常量值表达式；其中的成员引用按注册表改写（Color.Red → 常量名）。
func (e *Emitter) emitEnumValue(expr string, info enumInfo) string {
	return e.rewriteEnumExpr(expr, info)
}

// rewriteEnumExpr 改写值表达式里的 enum 引用（点号 + 拼接名 + 裸类型名）。
func (e *Emitter) rewriteEnumExpr(expr string, info enumInfo) string {
	toks := compilerLexSignificant(expr)
	// 若表达式里没有任何需要改写的 token，直接原样返回，保留源码的空格布局
	// （如 `1 << iota` 无 enum 引用/大写裸标识符，不应被压成 `1<<iota`，
	//  自检「位标志 enum」即因此失败）。只有确实发生改写时才走下面的无空格拼接。
	needed := false
	for i := 0; i < len(toks); i++ {
		if i+2 < len(toks) && toks[i+1] == "." {
			if _, ok := e.ctx.enumMembers[toks[i]+"."+toks[i+2]]; ok {
				needed = true
				break
			}
		}
		t := toks[i]
		if _, ok := e.ctx.enumConsts[t]; ok {
			needed = true
			break
		}
		if _, ok := e.ctx.enumTypes[t]; ok {
			needed = true
			break
		}
		if isUpperStartName(t) && !enumExprKeyword(t) {
			needed = true
			break
		}
	}
	if !needed {
		return strings.TrimSpace(expr)
	}
	var sb strings.Builder
	for i := 0; i < len(toks); i++ {
		// 点号引用 X.Y
		if i+2 < len(toks) && toks[i+1] == "." {
			key := toks[i] + "." + toks[i+2]
			if cn, ok := e.ctx.enumMembers[key]; ok {
				sb.WriteString(cn)
				i += 2
				continue
			}
		}
		t := toks[i]
		if cn, ok := e.ctx.enumConsts[t]; ok {
			t = cn
		} else if tn, ok := e.ctx.enumTypes[t]; ok {
			t = tn
		} else if isUpperStartName(t) && !enumExprKeyword(t) {
			// syntax.pubonly 对 enum 值表达式里大写开头的裸标识符（如 RW=Read|Write
			// 中的 Read/Write——它们不在 Bindings，pubonly 按名字兜底）一律加 p_ 前缀，
			// 不论 enum 是否 pub（pub enum Mask 的 AB=A|B 同样得到 p_A|p_B）。
			t = "p_" + t
		}
		sb.WriteString(t)
	}
	return sb.String()
}

// enumExprKeyword 判断值表达式里的 token 是否为不该私有化的关键字/内建名。
func enumExprKeyword(t string) bool {
	switch t {
	case "iota", "int", "string", "true", "false", "nil":
		return true
	}
	return false
}

// duplicateEnumValue 判断第 i 个成员的值是否与更早成员重复（简化：仅识别完全相同的表达式文本）。
// 对齐 compiler 去重的目的（避免 String() 重复 case）；复杂常量求值属边界。
func duplicateEnumValue(info enumInfo, i int) bool {
	if i <= 0 || info.underlying != "int" {
		return false
	}
	cur := strings.TrimSpace(info.members[i].Value)
	if cur == "" {
		// 省略值 = iota，通常唯一；不做去重。
		return false
	}
	for j := 0; j < i; j++ {
		if strings.TrimSpace(info.members[j].Value) == cur {
			return true
		}
	}
	return false
}

// compilerLexSignificant 用 syntax.Lexer tokenize 并返回显著 token 文本（去 trivia/EOF）。
func compilerLexSignificant(text string) []string {
	toks := syntaxapi.New(text).AllTokens()
	var out []string
	for _, t := range toks {
		if t.Kind == syntaxapi.EOF || t.Kind == syntaxapi.Space || t.Kind == syntaxapi.Newline || t.Kind == syntaxapi.Comment {
			continue
		}
		if t.Text == "" {
			continue
		}
		out = append(out, t.Text)
	}
	return out
}
