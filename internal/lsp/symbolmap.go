package lsp

import (
	"regexp"
	"strings"
)

// Symbol 是一个源码符号定义（位置为 0 基行/列）。
type Symbol struct {
	Name     string
	Kind     int // LSP SymbolKind
	Line     int
	Col      int
	Detail   string
	Doc      string
	EnumType string // 成员所属枚举的常量前缀（如 "Color"）；空表示非枚举成员
}

// IsEnumMember 报告该符号是否为枚举成员。
func (s Symbol) IsEnumMember() bool { return s.EnumType != "" }

// SymbolMap 保存一份 gx 源码的符号表。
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
)

// inferLitType 从简单字面量/构造式推断类型文本，供 sig hover 显示 Signal[T]（T4.3）。
// 只做高置信推断，推不出返回 ""（hover 显示 Signal 即可，不瞎猜）。
func inferLitType(expr string) string {
	e := strings.TrimSpace(expr)
	switch {
	case e == "true" || e == "false":
		return "bool"
	case strings.HasPrefix(e, `"`) || strings.HasPrefix(e, "`"):
		return "string"
	case strings.HasPrefix(e, "[]"):
		// 用户可能打到一半（如 `x := []` 尚未输入 `{`），IndexByte 返回 -1
		// 会让 e[:-1] 越界 panic 并带走整个 LSP 进程；推不出就返回空串。
		if i := strings.IndexByte(e, '{'); i > 0 {
			return e[:i] // []int / []Row
		}
		return ""
	case strings.HasPrefix(e, "map["):
		if i := strings.IndexByte(e, ']'); i > 0 {
			return e[:i+1] // map[K]
		}
	case regexp.MustCompile(`^-?\d+\.\d+$`).MatchString(e):
		return "float64"
	case regexp.MustCompile(`^-?\d+$`).MatchString(e):
		return "int"
	}
	return ""
}

// findEnumMemberLine 从 from 行往后找 enum 成员 short 实际所在的行（成员名在词法上
// 出现在一行里）。多行 enum 的成员散落在声明行之后，声明行找不到时用本函数补位，
// 避免把坐标记成 (声明行, -1)。返回 (行, 列)；找不到返回 (-1, -1)。
func findEnumMemberLine(lines []string, from int, short string) (int, int) {
	for i := from; i < len(lines) && i < from+128; i++ {
		s := strings.TrimRight(lines[i], "\r")
		if c := strings.Index(s, short); c >= 0 {
			return i, c
		}
	}
	return -1, -1
}

// BuildSymbolMap 从 gx 源码抽取符号定义（含枚举成员的三拼写索引）。轻量扫描，不求语法精确。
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

	lines := strings.Split(src, "\n")
	enumPrefix := ""    // 非空表示正处于 enum 块中，值为常量前缀
	enumMemberBase := 0 // enum 声明所在行
	var enumSeg strings.Builder
	addMember := func(seg string, line int) {
		for _, part := range strings.Split(seg, ",") {
			part = strings.TrimSpace(part)
			if part == "" || strings.HasPrefix(part, "//") {
				continue
			}
			if r := reMember.FindStringSubmatch(part); r != nil {
				short := r[1]
				if isGoKeywordLocal(short) {
					continue
				}
				// 多行 enum 的成员散落在声明行之后，声明行里找不到 → 往后找成员真实所在行。
				memberLine, memberCol := line, strings.Index(lines[line], short)
				if memberCol < 0 {
					memberLine, memberCol = findEnumMemberLine(lines, line+1, short)
				}
				if memberCol < 0 { // 兜底，避免非法负列
					memberLine, memberCol = line, 0
				}
				sym := add(short, 20, memberLine, memberCol,
					"enum member", "枚举成员 "+short)
				sym.EnumType = enumPrefix
				m.Symbols[len(m.Symbols)-1] = sym
				m.byName[short][len(m.byName[short])-1] = sym
				full := enumPrefix + upperFirstLocal(short)
				indexAlias(full, sym)                  // ColorGreen
				indexAlias(lowerFirstLocal(full), sym) // colorGreen（跨包）
			}
		}
	}
	for i, rawLine := range lines {
		line := strings.TrimRight(rawLine, "\r")
		trimmed := strings.TrimLeft(line, " \t")
		col := len(line) - len(trimmed)
		// 跳过整行注释：reFunc/reType/reVar 用 \bpub 等非锚定正则，若不跳过
		// `// pub func ghost()` 会被抽成真符号，补全/大纲/F12 跳到注释行。
		if strings.HasPrefix(trimmed, "//") {
			continue
		}

		if enumPrefix != "" {
			enumSeg.WriteString(" ")
			enumSeg.WriteString(trimmed)
			if ci := strings.Index(enumSeg.String(), "}"); ci >= 0 {
				// 首行已把 '{' 之后的内容写入 enumSeg，这里直接取 '}' 之前的部分。
				// 若同一行还含 '{'（如 enum x { a, b } 跨到该行才闭合），再剥掉它。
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
				typeName = upperFirstLocal(name)
			}
			prefix := upperFirstLocal(typeName)
			add(name, 10, i, col+strings.Index(line, name), "enum", "枚举 "+name)
			// 单行 enum { ... }：当场解析成员；多行 enum { ：进入累积状态
			if oi := strings.Index(line, "{"); oi >= 0 {
				if ci := strings.Index(line, "}"); ci > oi {
					memberLine := i
					seg := line[oi+1 : ci]
					enumPrefix = prefix
					enumMemberBase = memberLine
					addMember(seg, memberLine)
					enumPrefix = ""
				} else {
					// 有 '{' 无 '}'：多行 enum，记录已出现的成员文本
					enumPrefix = prefix
					enumMemberBase = i
					enumSeg.Reset()
					enumSeg.WriteString(line[oi+1:])
				}
			} else {
				// 无 '{'（罕见的宽松写法）：同样进入累积状态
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
				// 从 = 右侧表达式推断元素类型。
				if eq := strings.IndexByte(line, '='); eq >= 0 {
					typ = inferLitType(line[eq+1:])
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
		// let 声明（派生信号，如 let doubled = count * 2）：与 var/const 同级。
		// 缺了它 {doubled} 的 definition/hover 全部落空。
		if r := reLet.FindStringSubmatch(trimmed); r != nil {
			typ := ""
			if eq := strings.IndexByte(trimmed, '='); eq >= 0 {
				typ = inferLitType(trimmed[eq+1:])
			}
			detail := "let"
			if typ != "" {
				detail = typ + " (推导)"
			}
			add(r[1], 13, i, col+strings.Index(trimmed, r[1]), detail, "let 变量 "+r[1])
		}
		if r := reAssign.FindStringSubmatch(trimmed); r != nil {
			// T4.1：从 := 右侧字面量推断类型填 Detail，hover 展示推导类型。
			typ := ""
			if eq := strings.Index(trimmed, ":="); eq >= 0 && eq+2 < len(trimmed) {
				typ = inferLitType(trimmed[eq+2:])
			}
			detail := ":="
			if typ != "" {
				detail = typ + " (推导)"
			}
			add(r[1], 13, i, col+strings.Index(trimmed, r[1]), detail, "局部变量 "+r[1])
		}
	}
	return m
}

// DeclAt 返回声明位置恰好落在 (line,col) 的符号（按位置，不按名字）。
// P3：语义解析由 gxcore 精确边定位到声明后，用本方法取该声明的富展示文本
// （Detail/Doc），避免退回 At() 的「按名字取首个」近似。
func (m *SymbolMap) DeclAt(line, col int) *Symbol {
	for i := range m.Symbols {
		s := &m.Symbols[i]
		if s.Line == line && s.Col == col {
			return s
		}
	}
	return nil
}

// Lookup 返回名为 name 的所有定义（含枚举成员的三种拼写）。
func (m *SymbolMap) Lookup(name string) []Symbol {
	return m.byName[name]
}

// At 返回恰好覆盖 line:col 的符号（标识符粒度近似：按名字长度匹配）。
func (m *SymbolMap) At(lines []string, line, col int) *Symbol {
	if line < 0 || line >= len(lines) || col < 0 {
		return nil
	}
	s := lines[line]
	if col > len(s) {
		return nil
	}
	start := col
	for start > 0 && isIdentByte(s[start-1]) {
		start--
	}
	end := col
	for end < len(s) && isIdentByte(s[end]) {
		end++
	}
	if start == end {
		return nil
	}
	word := s[start:end]
	if syms := m.byName[word]; len(syms) > 0 {
		sym := syms[0]
		return &sym
	}
	return nil
}

func isIdentByte(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c >= 0x80
}

// isIdentStart 判断字节是否是标识符首字符（字母/下划线/UTF-8 多字节），
// 数字不是——光标落在数字字面量上时 wordAtPos 会返回纯数字词，rename 应报
// "no identifier found"（对标 gopls rename/basic.txt）。
func isIdentStart(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

// isBuiltinIdent 判断标识符是否为 Go/GX 内建符号（函数/类型/常量），这些无源码
// 声明、不可重命名（对标 gopls "built in and cannot be renamed"）。GX 复用 Go
// 内建集：append/cap/close/complex/copy/delete/imag/len/make/new/panic/print/
// println/real/recover + 内建类型 + true/false/iota/nil。
func isBuiltinIdent(s string) bool {
	switch s {
	case "append", "cap", "close", "complex", "copy", "delete", "imag", "len",
		"make", "new", "panic", "print", "println", "real", "recover",
		"true", "false", "iota", "nil":
		return true
	}
	return isBuiltinTypeName(s)
}

// isBuiltinTypeName 是内建类型名名单，与 internal/check.rules.go / pkg/compiler
// 的 isBuiltinType 保持一致。
func isBuiltinTypeName(s string) bool {
	switch s {
	case "int", "int8", "int16", "int32", "int64",
		"uint", "uint8", "uint16", "uint32", "uint64", "uintptr",
		"byte", "rune", "float32", "float64", "complex64", "complex128",
		"string", "bool", "any", "error":
		return true
	}
	return false
}

// splitLines 按 \n 切分源码行（保留行内容，去掉 \r 由调用方处理）。
func splitLines(s string) []string {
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

// Names 返回所有唯一符号名与枚举成员的三种拼写（供 completion）。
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

// ---- 本地小工具（避免符号表依赖 compiler 包）----

func upperFirstLocal(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	if r[0] >= 'a' && r[0] <= 'z' {
		r[0] -= 'a' - 'A'
	}
	return string(r)
}

func lowerFirstLocal(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	if r[0] >= 'A' && r[0] <= 'Z' {
		r[0] += 'a' - 'A'
	}
	return string(r)
}

func isGoKeywordLocal(s string) bool {
	switch s {
	case "break", "default", "func", "interface", "select", "case", "defer", "go",
		"map", "struct", "chan", "else", "goto", "package", "switch", "const",
		"fallthrough", "if", "range", "type", "continue", "for", "import",
		"return", "var", "pub", "enum":
		return true
	}
	return false
}
