package typecheck

// 语义 token / 补全项惰性文档 / 参数提示——GX 文档文本的语法级三件套核心层。
// Tokens 直接对文档文本（.gx 或生成 Go）扫描：词法层走 go/scanner（GX 语法在
// token 级是 Go 的超集），类别判定用语境规则（package/import/type/var/const/func
// 后的标识符 + 后随 '(' 视为函数）。DocOf 复用 Lookup 虚拟 FS，带 ParseComments
// 解析声明；ParamHints 走持久类型图，只对"字面量实参且形参具名"给提示。

import (
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"go/types"
	"sort"
	"strings"
)

// STok 是一个语法 token：Line/Col 1 基，Len 字节长度，Type 取 Legend() 中的名字。
type STok struct {
	Line int
	Col  int
	Len  int
	Type string
}

// Legend 固定 token 类型表；EncodeTokens 的下标语义与之对齐。
//
// 全部使用 LSP 3.17 标准 token type 名（IDE 会按名字映射到各自独立的主题色）：
// class/struct/interface/enum/enumMember/property 等让 JSX 标签、结构体名、
// 内置类型、枚举名/成员、JSX 属性在编辑器里不再糊成同一种 variable 色。
// 前 12 项保持原顺序，避免任何下游按索引硬编码的回归。
func Legend() []string {
	return []string{
		"namespace", "type", "function", "method", "variable", "parameter",
		"constant", "string", "number", "keyword", "comment", "operator",
		"class", "struct", "interface", "enum", "enumMember", "property",
	}
}

// rawTok 是 go/scanner 扫描结果 + 源码位置（1 基行/列，字节长度 + 绝对字节偏移）。
type rawTok struct {
	line, col, len_ int
	tok             token.Token
	off             int
}

// Tokens 对 src 做语法级分类扫描；无有效 token 返回 false。
//
// 发射契约（2026-12-05 修订）：LSP 只发 keyword / string / number / comment 四类。
// 标识符、运算符、括号一律不发 token——WebStorm 内置 LSP 会把 semanticTokens
// 作为覆盖层盖在插件词法高亮之上，而其对 identifier 类 token 的映射
// （class→CLASS_NAME、variable→LOCAL_VARIABLE、interface→INTERFACE_NAME、
// type→IDENTIFIER…）在默认主题下都接近普通文字色，会把 idea-plugin
// GoxLexer/GoxSyntaxHighlighter 的细粒度配色（JSX 标签红、属性蓝、函数声明蓝、
// 调用紫、类型青绿、括号青/琥珀/粉）全部糊掉。用户实测 div / ${name} / {text}
// "没高亮" 即此根因。细粒度着色统一由插件词法器提供（Color Scheme | GoX 可调），
// LSP 保留四类的原因：与其他 LSP 客户端（无插件词法器的编辑器）兼容，且颜色
// 与插件词法器一致、不产生覆盖冲突。
func Tokens(src string) ([]STok, bool) {
	var sc scanner.Scanner
	fset := token.NewFileSet()
	f := fset.AddFile("tokens.go", fset.Base(), len(src))
	sc.Init(f, []byte(src), func(token.Position, string) {}, scanner.ScanComments)
	var raws []rawTok
	for {
		pos, tk, lit := sc.Scan()
		if tk == token.EOF {
			break
		}
		p := fset.Position(pos)
		raws = append(raws, rawTok{p.Line, p.Column, len(lit), tk, p.Offset})
	}
	if len(raws) == 0 {
		return nil, false
	}
	// go/token 的 Column 与 len(lit) 都是字节单位；LSP semantic tokens 要求
	// UTF-16 code unit。按行把字节偏移换算成 UTF-16 偏移，含中文注释的行才不会
	// 让后续 token 整体水平错位（用户实测中文注释后 enum/func 被切色）。
	lines := strings.Split(src, "\n")
	utf16Col := func(line1, col1 int) int {
		if line1 < 1 || line1 > len(lines) {
			return col1 - 1
		}
		row := lines[line1-1]
		byteCol := col1 - 1
		if byteCol > len(row) {
			byteCol = len(row)
		}
		return utf16Len(row[:byteCol])
	}

	// go/scanner 不认识 GX 自定义关键字（pub/enum/sig/let/is 被当 IDENT）；
	// 按文本补一层识别，交给 keyword 类别。
	gxKeywords := map[string]bool{"pub": true, "enum": true, "sig": true, "let": true, "is": true}

	out := make([]STok, 0, len(raws))
	emit := func(line1, col1, byteLen int, typ string) {
		if line1 < 1 || line1 > len(lines) {
			return
		}
		row := lines[line1-1]
		byteCol := col1 - 1
		if byteCol < 0 {
			byteCol = 0
		}
		if byteCol >= len(row) {
			return
		}
		end := byteCol + byteLen
		if end > len(row) {
			end = len(row)
		}
		u16 := utf16Len(row[byteCol:end])
		if u16 == 0 {
			return
		}
		out = append(out, STok{
			Line: line1,
			Col:  utf16Col(line1, col1) + 1, // STok 保持 1 基，EncodeTokens 再转 0 基
			Len:  u16,
			Type: typ,
		})
	}
	// emitSpan 按 '\n' 把 [from,to) 绝对偏移区间逐行发射（跨行字符串/注释需要）。
	// 注意 c 是「当前列」（已前进），emit 的起始列必须回退段长：c-段长。
	emitSpan := func(from, fromLine, fromCol, to int, typ string) {
		p, l, c, s := from, fromLine, fromCol, from
		for p < to {
			if src[p] == '\n' {
				if p > s {
					emit(l, c-(p-s), p-s, typ)
				}
				l++
				c = 1
				s = p + 1
			} else {
				c++
			}
			p++
		}
		if to > s {
			emit(l, c-(to-s), to-s, typ)
		}
	}

	for _, r := range raws {
		switch {
		case r.tok == token.COMMENT:
			emit(r.line, r.col, r.len_, "comment")
		case r.tok == token.STRING:
			text := src[r.off : r.off+r.len_]
			// 模板字符串：含 ${...} 的 raw string 必须拆分——整块 string token
			// 会把插值区域一起盖成字符串色，用户实测 `${name}` 的 name "没高亮"。
			if len(text) > 0 && text[0] == '`' && strings.Contains(text, "${") {
				splitTemplate(src, r, emitSpan, emit)
			} else {
				emit(r.line, r.col, r.len_, "string")
			}
		case r.tok == token.CHAR || r.tok == token.INT || r.tok == token.FLOAT:
			emit(r.line, r.col, r.len_, "number")
		default:
			// 关键字：Go 关键字按 token 判定；GX 关键字（pub/enum/sig/let/is）
			// 是 IDENT，按实际文本识别。必须取行内真实文本，不能依赖 lit
			//（ IDENT 的 lit 是有的，但统一走文本以防拼接 token）。
			if r.tok.IsKeyword() {
				emit(r.line, r.col, r.len_, "keyword")
				break
			}
			if r.tok == token.IDENT {
				if lineText := lineOf(lines, r.line); lineText != "" {
					c := r.col - 1
					if c >= 0 && c+r.len_ <= len(lineText) && gxKeywords[lineText[c:c+r.len_]] {
						emit(r.line, r.col, r.len_, "keyword")
					}
				}
			}
			// 其余（标识符/运算符/括号）不发射：见函数头注释。
		}
	}
	return out, true
}

// lineOf 取 1 基行号的行文本；越界返回空串。
func lineOf(lines []string, line1 int) string {
	if line1 < 1 || line1 > len(lines) {
		return ""
	}
	return lines[line1-1]
}

// splitTemplate 把含 ${...} 的模板字符串拆成 LSP token：
// 静态段（含首尾反引号）→ string；插值内的字符串/数字字面量 → string/number。
// 插值内的标识符、运算符、括号不发射（插件词法器着色：变量、调用、内置类型
// 各有细粒度颜色；LSP 若发会以粗粒度色覆盖）。
func splitTemplate(src string, r rawTok, emitSpan func(from, fromLine, fromCol, to int, typ string), emit func(line, col, n int, typ string)) {
	start, end := r.off, r.off+r.len_
	line, col := r.line, r.col
	isDigit := func(c byte) bool { return c >= '0' && c <= '9' }
	isLetter := func(c byte) bool { return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80 }
	isAlnum := func(c byte) bool { return isDigit(c) || isLetter(c) }

	// scanInterp 从 `${` 之后扫描插值表达式，返回结束位置（`}` 之后）与行列。
	var scanInterp func(pos, l, c int) (int, int, int)
	scanInterp = func(pos, l, c int) (int, int, int) {
		depth := 0
		for pos < end {
			ch := src[pos]
			switch {
			case ch == '\n':
				pos++
				l++
				c = 1
			case ch == '{':
				depth++
				pos++
				c++
			case ch == '}':
				pos++
				c++
				if depth == 0 {
					return pos, l, c
				}
				depth--
			case ch == '"' || ch == '\'':
				s, sl, sc := pos, l, c
				q := ch
				pos++
				c++
				for pos < end && src[pos] != q {
					if src[pos] == '\\' && pos+1 < end {
						pos++
						c++
					}
					if pos < end && src[pos] == '\n' {
						break
					}
					pos++
					c++
				}
				if pos < end && src[pos] == q {
					pos++
					c++
				}
				emitSpan(s, sl, sc, pos, "string")
			case ch == '`':
				s, sl, sc := pos, l, c
				pos++
				c++
				for pos < end && src[pos] != '`' {
					if src[pos] == '\n' {
						l++
						c = 1
					} else {
						c++
					}
					pos++
				}
				if pos < end {
					pos++
					c++
				}
				emitSpan(s, sl, sc, pos, "string")
			case isDigit(ch):
				s, sl, sc := pos, l, c
				for pos < end && (isAlnum(src[pos]) || src[pos] == '.') {
					pos++
					c++
				}
				emitSpan(s, sl, sc, pos, "number")
			case isLetter(ch):
				// 标识符不发射（插件词法器着色）。
				for pos < end && isAlnum(src[pos]) {
					pos++
					c++
				}
			case ch == '/' && pos+1 < end && src[pos+1] == '/':
				s, sl, sc := pos, l, c
				for pos < end && src[pos] != '\n' {
					pos++
					c++
				}
				emitSpan(s, sl, sc, pos, "comment")
			default:
				pos++
				c++
			}
		}
		return pos, l, c
	}

	chunkStart, chunkLine, chunkCol := start, line, col
	pos, l, c := start, line, col
	for pos < end {
		ch := src[pos]
		if ch == '$' && pos+1 < end && src[pos+1] == '{' {
			emitSpan(chunkStart, chunkLine, chunkCol, pos, "string")
			pos, l, c = scanInterp(pos+2, l, c+2)
			chunkStart, chunkLine, chunkCol = pos, l, c
			continue
		}
		if ch == '\n' {
			emitSpan(chunkStart, chunkLine, chunkCol, pos, "string")
			pos++
			l++
			c = 1
			chunkStart, chunkLine, chunkCol = pos, l, c
			continue
		}
		pos++
		c++
	}
	emitSpan(chunkStart, chunkLine, chunkCol, end, "string")
	_ = emit // 保留参数位以便未来扩展（当前全部走 emitSpan 逐行发射）
}

// utf16Len 返回 s 的 UTF-16 code unit 数（BMP 字符算 1，星平面算 2）。
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// EncodeTokens 转 LSP 编码 [deltaLine, deltaStart, length, typeIdx, modifiers]。
//
// 关键：STok.Line/Col 来自 go/token，是 1 基；LSP semantic tokens 的
// deltaLine/deltaStart 必须是 0 基 UTF-16 字符偏移。若把 1 基值直接当 0 基用，
// 所有 token 会整体偏移 +1 行 +1 列，IDE 端会把 `enum` 切成 e / num、
// `func` 切成 f / unc（用户实测到的高亮错乱）。这里统一先转 0 基再算 delta。
func EncodeTokens(toks []STok) []int {
	idx := map[string]int{}
	for i, n := range Legend() {
		idx[n] = i
	}
	out := make([]int, 0, len(toks)*5)
	pline, pcol := 0, 0
	for _, t := range toks {
		ti, ok := idx[t.Type]
		if !ok {
			ti = idx["operator"]
		}
		// go/token 1 基 -> LSP 0 基
		line := t.Line - 1
		if line < 0 {
			line = 0
		}
		col := t.Col - 1
		if col < 0 {
			col = 0
		}
		ds := col - pcol
		if line != pline {
			ds = col // 新行：deltaStart 是相对行首的绝对偏移
		}
		out = append(out, line-pline, ds, t.Len, ti, 0)
		pline, pcol = line, col
	}
	return out
}

// DocOf 取包内符号声明的 doc 注释首段；file/line 为包内源坐标（1 基）。
func DocOf(pkg, name string, lookup Lookup) (doc, file string, line int, ok bool) {
	files, found := lookup(pkg)
	if !found {
		return "", "", 0, false
	}
	for _, fd := range files {
		fs := token.NewFileSet()
		f, err := parser.ParseFile(fs, fd.Name, fd.Src, parser.ParseComments)
		if err != nil {
			continue
		}
		var d *ast.CommentGroup
		var nd ast.Node
		for _, decl := range f.Decls {
			switch x := decl.(type) {
			case *ast.FuncDecl:
				if x.Name != nil && x.Name.Name == name {
					d, nd = x.Doc, x
				}
			case *ast.GenDecl:
				for _, sp := range x.Specs {
					switch v := sp.(type) {
					case *ast.ValueSpec:
						for _, n := range v.Names {
							if n.Name == name {
								if v.Doc != nil {
									d, nd = v.Doc, v
								} else {
									d, nd = x.Doc, x
								}
							}
						}
					case *ast.TypeSpec:
						if v.Name.Name == name {
							if v.Doc != nil {
								d, nd = v.Doc, v
							} else {
								d, nd = x.Doc, x
							}
						}
					}
				}
			}
			if nd != nil {
				break
			}
		}
		if nd == nil {
			continue
		}
		p := fs.Position(nd.Pos())
		doc := ""
		if d != nil {
			doc = firstPara(d.Text())
		}
		return doc, fd.Name, p.Line, true
	}
	return "", "", 0, false
}

func firstPara(text string) string {
	ls := strings.Split(strings.TrimSpace(text), "\n")
	out := []string{}
	for _, l := range ls {
		t := strings.TrimSpace(l)
		if t == "" && len(out) > 0 {
			break
		}
		if strings.HasPrefix(t, "@") {
			break
		}
		out = append(out, t)
	}
	return strings.Join(out, "\n")
}

// Hint 是参数提示：Line/Col 为检查源（生成 Go）1 基坐标。
type Hint struct {
	Line  int
	Col   int
	Label string
}

// ParamHints 扫描调用实参：形参具名 + 实参是基本字面量 + 字面量不是参数默认值形态时提示。
// 可变参数的额外实参不提示。依赖语法完整，源码坏时返回 false。
func (in *Importer) ParamHints(src string) ([]Hint, bool) {
	_, info, file, ok := in.checkWithInfo(src)
	if !ok || info == nil || file == nil {
		return nil, false
	}
	var out []Hint
	ast.Inspect(file, func(n ast.Node) bool {
		c, is := n.(*ast.CallExpr)
		if !is || len(c.Args) == 0 {
			return true
		}
		sg := sigOfFunc(info.TypeOf(c.Fun))
		if sg == nil {
			return true
		}
		pl := sg.Params()
		nFixed := pl.Len()
		if sg.Variadic() {
			nFixed--
		}
		for i := 0; i < nFixed && i < len(c.Args); i++ {
			p := pl.At(i)
			if p.Name() == "" {
				continue
			}
			bl, isLit := c.Args[i].(*ast.BasicLit)
			if !isLit {
				continue
			}
			pp := in.fset.Position(bl.Pos())
			out = append(out, Hint{Line: pp.Line, Col: pp.Column, Label: p.Name() + ":"})
		}
		return true
	})
	sort.Slice(out, func(i, j int) bool {
		if out[i].Line != out[j].Line {
			return out[i].Line < out[j].Line
		}
		return out[i].Col < out[j].Col
	})
	if len(out) > 200 {
		out = out[:200]
	}
	return out, true
}

func sigOfFunc(t types.Type) *types.Signature {
	for {
		switch x := t.(type) {
		case *types.Signature:
			return x
		case *types.Pointer:
			t = x.Elem()
		case *types.Named:
			t = x.Underlying()
		default:
			return nil
		}
	}
}
