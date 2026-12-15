// Package gxsymbol 是 GX 源码符号扫描的**唯一实现**（跨文件复用整改阶段 1）。
//
// 桌面 internal/lsp 与 WASM pkg/goxlsp 曾各维护一份 BuildSymbolMap，导致 let 声明、
// 未闭合 [] 推断、enum 关键字成员等规则分叉。本包以桌面版（更完整、修过崩溃边界）
// 为基底，两端改为薄适配。纯 Go 实现，不依赖 lsp 协议或 os/exec，可在 wasm 内使用。
package gxsymbol

import (
	"regexp"
	"strings"
)

// Symbol 是一个源码符号定义（位置为 0 基行/列）。
type Symbol struct {
	Name     string
	Kind     int // LSP SymbolKind（12 func, 5 type, 10 enum, 13 var/sig/let, 20 enum member）
	Line     int
	Col      int
	Detail   string
	Doc      string
	EnumType string // 成员所属枚举的常量前缀（如 "Color"）；空表示非枚举成员
}

// IsEnumMember 报告该符号是否为枚举成员。
func (s Symbol) IsEnumMember() bool { return s.EnumType != "" }

// SymbolMap 保存一份 GX 源码的符号表。
type SymbolMap struct {
	Symbols []Symbol
	byName  map[string][]Symbol
}

var (
	reFunc   = regexp.MustCompile(`\bpub\s+func\s+([a-zA-Z_][\w]*)|^func\s+([a-zA-Z_][\w]*)`)
	reType   = regexp.MustCompile(`\bpub\s+type\s+([a-zA-Z_][\w]*)|^type\s+([a-zA-Z_][\w]*)`)
	reEnum   = regexp.MustCompile(`^\s*(?:pub\s+)?enum\s+([a-zA-Z_][\w]*)(?:\s+(int|string))?`)
	reVar    = regexp.MustCompile(`^\s*(?:pub\s+)?(?:var|const)\s+([a-zA-Z_][\w]*)`)
	reLet    = regexp.MustCompile(`^\s*(?:pub\s+)?let\s+([a-zA-Z_][\w]*)`)
	reAssign = regexp.MustCompile(`^\s*([a-zA-Z_][\w]*)\s*:=`)
	reMember = regexp.MustCompile(`^\s*([a-zA-Z_][\w]*)`)
	// T4.3：sig 声明 sig name [Type] = expr；Type 可省略（从 expr 推断）。
	reSignal = regexp.MustCompile(`^\s*sig\s+([a-zA-Z_][\w]*)(\s+[\w\[\]]+)?\s*=`)
	reFloat  = regexp.MustCompile(`^-?\d+\.\d+$`)
	reInt    = regexp.MustCompile(`^-?\d+$`)
)

// InferLitType 从简单字面量/构造式推断类型文本，供 sig/let hover 显示 Signal[T]。
// 只做高置信推断，推不出返回 ""（hover 显示 Signal 即可，不瞎猜）。
// 未闭合 `[]` 推不出时返回 ""——历史 bug：旧版返回 e 会把 "[]" 当类型显示，
// 且 e[:-1] 越界曾导致 LSP 进程崩溃。
func InferLitType(expr string) string {
	e := strings.TrimSpace(expr)
	switch {
	case e == "true" || e == "false":
		return "bool"
	case strings.HasPrefix(e, `"`) || strings.HasPrefix(e, "`"):
		return "string"
	case strings.HasPrefix(e, "[]"):
		if i := strings.IndexByte(e, '{'); i > 0 {
			return e[:i] // []int / []Row
		}
		return ""
	case strings.HasPrefix(e, "map["):
		if i := strings.IndexByte(e, ']'); i > 0 {
			return e[:i+1] // map[K]
		}
	case reFloat.MatchString(e):
		return "float64"
	case reInt.MatchString(e):
		return "int"
	}
	return ""
}

// findEnumMemberLine 从 from 行往后找 enum 成员 short 实际所在的行。多行 enum 的
// 成员散落在声明行之后，声明行找不到时用本函数补位，避免把坐标记成 (行, -1)。
func findEnumMemberLine(lines []string, from int, short string) (int, int) {
	for i := from; i < len(lines) && i < from+128; i++ {
		s := strings.TrimRight(lines[i], "\r")
		if c := strings.Index(s, short); c >= 0 {
			return i, c
		}
	}
	return -1, -1
}

// BuildSymbolMap 从 GX 源码抽取符号定义（含枚举成员的三拼写索引）。轻量扫描，不求语法精确。
func BuildSymbolMap(src string) *SymbolMap {
	m := &SymbolMap{byName: map[string][]Symbol{}}
	add := func(name string, kind int, line, col int, detail, doc string) Symbol {
		s := Symbol{Name: name, Kind: kind, Line: line, Col: col, Detail: detail, Doc: doc}
		m.Symbols = append(m.Symbols, s)
		m.byName[name] = append(m.byName[name], s)
		return s
	}
	indexAlias := func(alias string, s Symbol) {
		if alias != "" && alias != s.Name {
			m.byName[alias] = append(m.byName[alias], s)
		}
	}

	lines := SplitLines(src)
	enumPrefix := ""
	enumMemberBase := 0
	var enumSeg strings.Builder
	addMember := func(seg string, line int) {
		for _, part := range strings.Split(seg, ",") {
			part = strings.TrimSpace(part)
			if part == "" || strings.HasPrefix(part, "//") {
				continue
			}
			if r := reMember.FindStringSubmatch(part); r != nil {
				short := r[1]
				if IsGoKeyword(short) {
					continue
				}
				memberLine, memberCol := line, strings.Index(lines[line], short)
				if memberCol < 0 {
					memberLine, memberCol = findEnumMemberLine(lines, line+1, short)
				}
				if memberCol < 0 {
					memberLine, memberCol = line, 0
				}
				sym := add(short, 20, memberLine, memberCol, "enum member", "枚举成员 "+short)
				sym.EnumType = enumPrefix
				m.Symbols[len(m.Symbols)-1] = sym
				m.byName[short][len(m.byName[short])-1] = sym
				full := enumPrefix + UpperFirst(short)
				indexAlias(full, sym)             // ColorGreen
				indexAlias(LowerFirst(full), sym) // colorGreen（跨包）
			}
		}
	}
	for i, rawLine := range lines {
		line := strings.TrimRight(rawLine, "\r")
		trimmed := strings.TrimLeft(line, " \t")
		col := len(line) - len(trimmed)
		// 跳过整行注释：reFunc/reType/reVar 用 \bpub 等非锚定正则，若不跳过
		// `// pub func ghost()` 会被抽成真符号。
		if strings.HasPrefix(trimmed, "//") {
			continue
		}

		if enumPrefix != "" {
			enumSeg.WriteString(" ")
			enumSeg.WriteString(trimmed)
			if ci := strings.Index(enumSeg.String(), "}"); ci >= 0 {
				seg := enumSeg.String()[:ci]
				if oi := strings.Index(seg, "{"); oi >= 0 {
					seg = seg[oi+1:]
				}
				addMember(seg, enumMemberBase)
				enumSeg.Reset()
				enumPrefix = ""
			}
			continue
		}

		if r := reEnum.FindStringSubmatch(line); r != nil {
			name := r[1]
			pub := strings.Contains(line[:strings.Index(line, "enum")], "pub")
			typeName := name
			if pub {
				typeName = UpperFirst(name)
			}
			prefix := UpperFirst(typeName)
			add(name, 10, i, col+strings.Index(line, name), "enum", "枚举 "+name)
			if oi := strings.Index(line, "{"); oi >= 0 {
				if ci := strings.Index(line, "}"); ci > oi {
					memberLine := i
					seg := line[oi+1 : ci]
					enumPrefix = prefix
					enumMemberBase = memberLine
					addMember(seg, memberLine)
					enumPrefix = ""
				} else {
					enumPrefix = prefix
					enumMemberBase = i
					enumSeg.Reset()
					enumSeg.WriteString(line[oi+1:])
				}
			} else {
				enumPrefix = prefix
				enumMemberBase = i
				enumSeg.Reset()
			}
			continue
		}
		if r := reFunc.FindStringSubmatch(trimmed); r != nil {
			name := r[1]
			if name == "" {
				name = r[2]
			}
			add(name, 12, i, col+strings.Index(trimmed, name), "func", "函数 "+name)
			continue
		}
		if r := reType.FindStringSubmatch(trimmed); r != nil {
			name := r[1]
			if name == "" {
				name = r[2]
			}
			add(name, 5, i, col+strings.Index(trimmed, name), "type", "类型 "+name)
			continue
		}
		// T4.3：sig 声明——Detail 带 Signal[T]，hover 直接展示响应式类型。
		if r := reSignal.FindStringSubmatch(line); r != nil {
			name := r[1]
			typ := strings.TrimSpace(r[2])
			if typ == "" {
				if eq := strings.IndexByte(line, '='); eq >= 0 {
					typ = InferLitType(line[eq+1:])
				}
			}
			detail := "Signal"
			if typ != "" {
				detail = "Signal[" + typ + "]"
			}
			add(name, 13, i, col+strings.Index(line, name), detail, "sig "+name)
			continue
		}
		if r := reVar.FindStringSubmatch(trimmed); r != nil {
			add(r[1], 13, i, col+strings.Index(trimmed, r[1]), "var", "变量 "+r[1])
		}
		// let 声明（派生信号）：与 var/const 同级，缺了它 {doubled} 的补全/hover 落空。
		if r := reLet.FindStringSubmatch(trimmed); r != nil {
			typ := ""
			if eq := strings.IndexByte(trimmed, '='); eq >= 0 {
				typ = InferLitType(trimmed[eq+1:])
			}
			detail := "let"
			if typ != "" {
				detail = typ + " (推导)"
			}
			add(r[1], 13, i, col+strings.Index(trimmed, r[1]), detail, "let 变量 "+r[1])
		}
		if r := reAssign.FindStringSubmatch(trimmed); r != nil {
			detail := ":="
			if eq := strings.Index(trimmed, ":="); eq >= 0 && eq+2 < len(trimmed) {
				if typ := InferLitType(trimmed[eq+2:]); typ != "" {
					detail = typ + " (推导)"
				}
			}
			add(r[1], 13, i, col+strings.Index(trimmed, r[1]), detail, "局部变量 "+r[1])
		}
	}
	return m
}

// DeclAt 返回声明位置恰好为 (line,col) 的符号。
func (m *SymbolMap) DeclAt(line, col int) *Symbol {
	for i := range m.Symbols {
		if m.Symbols[i].Line == line && m.Symbols[i].Col == col {
			return &m.Symbols[i]
		}
	}
	return nil
}

// Lookup 按名称返回符号（含别名索引）。
func (m *SymbolMap) Lookup(name string) []Symbol {
	return m.byName[name]
}

// At 返回覆盖 (line,col) 的符号（取同名首个）。
func (m *SymbolMap) At(lines []string, line, col int) *Symbol {
	if line < 0 || line >= len(lines) || col < 0 {
		return nil
	}
	s := lines[line]
	if col > len(s) {
		return nil
	}
	start := col
	for start > 0 && IdentByte(s[start-1]) {
		start--
	}
	end := col
	for end < len(s) && IdentByte(s[end]) {
		end++
	}
	if start == end {
		return nil
	}
	if syms := m.byName[s[start:end]]; len(syms) > 0 {
		sym := syms[0]
		return &sym
	}
	return nil
}

// Names 返回所有唯一符号名与别名（供 completion）。
func (m *SymbolMap) Names() []string {
	seen := map[string]bool{}
	var out []string
	for name := range m.byName {
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

// ByName 返回名称索引（含 enum 展开别名）。用于 completion 枚举所有拼写；
// 返回内部 map 的只读视图，调用方不得修改。
func (m *SymbolMap) ByName() map[string][]Symbol {
	return m.byName
}

// IdentByte 判断字节是否属于标识符（字母/数字/下划线/UTF-8 多字节）。
func IdentByte(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' ||
		c >= '0' && c <= '9' || c >= 0x80
}

// IdentStart 判断字节是否为标识符首字符（字母/下划线/UTF-8 多字节，数字不是）。
func IdentStart(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

// IsBuiltinIdent 判断是否为 Go/GX 内建符号（函数/类型/常量），不可重命名。
func IsBuiltinIdent(s string) bool {
	switch s {
	case "append", "cap", "close", "complex", "copy", "delete", "imag", "len",
		"make", "new", "panic", "print", "println", "real", "recover",
		"true", "false", "iota", "nil":
		return true
	}
	return IsBuiltinTypeName(s)
}

// IsBuiltinTypeName 是内建类型名名单。
func IsBuiltinTypeName(s string) bool {
	switch s {
	case "int", "int8", "int16", "int32", "int64",
		"uint", "uint8", "uint16", "uint32", "uint64", "uintptr",
		"byte", "rune", "float32", "float64", "complex64", "complex128",
		"string", "bool", "any", "error":
		return true
	}
	return false
}

// IsGoKeyword 判断是否为 Go/GX 关键字（enum 成员过滤用）。
func IsGoKeyword(s string) bool {
	switch s {
	case "break", "default", "func", "interface", "select", "case", "defer", "go",
		"map", "struct", "chan", "else", "goto", "package", "switch", "const",
		"fallthrough", "if", "range", "type", "continue", "for", "import",
		"return", "var", "pub", "enum":
		return true
	}
	return false
}

// SplitLines 按 \n 切分源码行（保留行内容，调用方自行处理 \r）。
func SplitLines(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	out = append(out, s[start:])
	return out
}

// UpperFirst / LowerFirst 大写/小写首字母（rune 安全）。
//
// 语义边界：本包是符号扫描的唯一实现，被 LSP（桌面/WASM）与 gxcore 依赖，
// 处于 syntaxapi 之外的独立依赖分支。UpperFirst/LowerFirst 为保守 ASCII 转换，
// LowerFirst 与 syntaxapi.LowerFirstASCII 逐字等价；UpperFirst 为 ASCII 大写
// （区别于 syntaxapi.UpperFirst 的 Unicode 无条件大写）。刻意不委托 syntaxapi，
// 以保持符号扫描包的底层独立性与既有行为，避免引入反向依赖。
func UpperFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	if r[0] >= 'a' && r[0] <= 'z' {
		r[0] -= 'a' - 'A'
	}
	return string(r)
}

func LowerFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	if r[0] >= 'A' && r[0] <= 'Z' {
		r[0] += 'a' - 'A'
	}
	return string(r)
}
