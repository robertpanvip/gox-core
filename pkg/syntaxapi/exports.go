package syntaxapi

// exports.go — ScanExports 从 pkg/syntax 迁入（删 syntax 阶段 E-3）。
// 精简实现：只构建「书写名 → 导出名」表，不做 Binding 的 IsPub/PubName 回填
// （ScanExports 的消费者只读导出名表，回填对输出无影响）。
// 依赖仅 lexer + 标准库，零 desugar/emit。规则与 syntax.scanPubMarks /
// scanEnumPubExports / scanFieldExports 逐字一致，由对拍测试守门。

import "unicode"

func expUpperFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}
func expLowerFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToLower(r[0])
	return string(r)
}

var expGoKeywords = map[string]bool{
	"break": true, "default": true, "func": true, "interface": true, "select": true,
	"case": true, "defer": true, "go": true, "map": true, "struct": true,
	"chan": true, "else": true, "goto": true, "package": true, "switch": true,
	"const": true, "fallthrough": true, "if": true, "range": true, "type": true,
	"continue": true, "for": true, "import": true, "return": true, "var": true,
}

func expIsGoKeyword(s string) bool { return expGoKeywords[s] }

// expStream 是轻量 token 游标，只保留 ScanExports 需要的方法。
type expStream struct {
	toks []Token
	out  map[string]string // 「小写原名 → 大写导出名」
}

func (s *expStream) ns(i int) int {
	for i < len(s.toks) {
		k := s.toks[i].Kind
		if k == Space || k == Newline || k == Comment {
			i++
			continue
		}
		return i
	}
	return i
}
func (s *expStream) add(lower, upper string) {
	if lower == "" || lower == upper {
		return
	}
	if _, exists := s.out[lower]; !exists {
		s.out[lower] = upper
	}
}
func (s *expStream) skipParens(open int) int {
	depth := 0
	for i := open; i < len(s.toks); i++ {
		switch s.toks[i].Text {
		case "(":
			depth++
		case ")":
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return open + 1
}
func (s *expStream) findBraceClose(open int) int {
	depth := 0
	for i := open; i < len(s.toks); i++ {
		switch s.toks[i].Text {
		case "{":
			depth++
		case "}":
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return len(s.toks) - 1
}
func (s *expStream) collectMemberNames(open, close int) []string {
	var names []string
	var seg []Token
	depth := 0
	flush := func() {
		idx := 0
		for idx < len(seg) {
			k := seg[idx].Kind
			if k == Space || k == Newline || k == Comment {
				idx++
				continue
			}
			break
		}
		if idx < len(seg) && seg[idx].Kind == Ident {
			names = append(names, seg[idx].Text)
		}
		seg = nil
	}
	for i := open + 1; i < close; i++ {
		t := s.toks[i]
		switch t.Text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		}
		if depth == 0 && (t.Text == "," || t.Kind == Newline) {
			flush()
			continue
		}
		seg = append(seg, t)
	}
	flush()
	return names
}

// scanEnumPubExports 登记 `pub enum` 的三类导出符号。
func (s *expStream) scanEnumPubExports(enumIdx int) {
	toks := s.toks
	nameIdx := s.ns(enumIdx + 1)
	if nameIdx >= len(toks) || toks[nameIdx].Kind != Ident || expIsGoKeyword(toks[nameIdx].Text) {
		return
	}
	name := toks[nameIdx].Text
	typeUp := expUpperFirst(name)
	s.add(name, typeUp)
	parseName := "Parse" + typeUp
	s.add(expLowerFirst(parseName), parseName)
	braceIdx := s.ns(nameIdx + 1)
	if braceIdx < len(toks) && toks[braceIdx].Kind == Ident &&
		(toks[braceIdx].Text == "int" || toks[braceIdx].Text == "string") {
		braceIdx = s.ns(braceIdx + 1)
	}
	if braceIdx >= len(toks) || toks[braceIdx].Text != "{" {
		return
	}
	closeIdx := s.findBraceClose(braceIdx)
	for _, m := range s.collectMemberNames(braceIdx, closeIdx) {
		cn := typeUp + expUpperFirst(m)
		s.add(expLowerFirst(cn), cn)
	}
}

// scanPubMarks 构建导出名表（规则对齐 syntax.Bindings.scanPubMarks）。
func (s *expStream) scanPubMarks() {
	toks := s.toks
	mark := func(t Token) { s.add(t.Text, expUpperFirst(t.Text)) }
	for i := 0; i < len(toks); i++ {
		if !toks[i].Is("pub") {
			continue
		}
		k := s.ns(i + 1)
		if k >= len(toks) {
			continue
		}
		switch toks[k].Text {
		case "func":
			j := s.ns(k + 1)
			if j < len(toks) && toks[j].Text == "(" {
				j = s.ns(s.skipParens(j))
			}
			if j < len(toks) && toks[j].Kind == Ident {
				mark(toks[j])
			}
		case "type":
			mark(toks[s.ns(k+1)])
		case "var", "const":
			j := s.ns(k + 1)
			if j < len(toks) && toks[j].Text == "(" {
				lineStart := true
				for p := j + 1; p < len(toks); p++ {
					t := toks[p]
					if t.Text == ")" {
						break
					}
					if t.Kind == Newline {
						lineStart = true
						continue
					}
					if t.Kind == Space || t.Kind == Comment {
						continue
					}
					if lineStart && t.Kind == Ident && !expIsGoKeyword(t.Text) {
						mark(t)
						lineStart = false
					}
				}
			} else {
				mark(toks[j])
			}
		case "enum":
			s.scanEnumPubExports(k)
		case "sig":
			mark(toks[s.ns(k+1)])
		default:
			if toks[k].Kind == Ident && !expIsGoKeyword(toks[k].Text) {
				mark(toks[k])
			}
		}
	}
}

func expNextSig(toks []Token, i int) int {
	for i < len(toks) {
		k := toks[i].Kind
		if k == Space || k == Newline || k == Comment {
			i++
			continue
		}
		return i
	}
	return -1
}
func expMatchDelim(toks []Token, open int, l, r string) int {
	d := 0
	for i := open; i < len(toks); i++ {
		switch toks[i].Text {
		case l:
			d++
		case r:
			d--
			if d == 0 {
				return i
			}
		}
	}
	return -1
}

// scanFieldExports 扫描 `type X struct { pub field }` 的限定名导出映射。
func expScanFieldExports(toks []Token) map[string]string {
	out := map[string]string{}
	for i := 0; i < len(toks); i++ {
		if !toks[i].Is("type") {
			continue
		}
		j := expNextSig(toks, i+1)
		if j < 0 || toks[j].Kind != Ident {
			continue
		}
		typeName := toks[j].Text
		k := expNextSig(toks, j+1)
		if k < 0 || !toks[k].Is("struct") {
			continue
		}
		br := expNextSig(toks, k+1)
		if br < 0 || toks[br].Text != "{" {
			continue
		}
		close := expMatchDelim(toks, br, "{", "}")
		if close <= br {
			continue
		}
		typeUp := expUpperFirst(typeName)
		for p := br + 1; p < close; p++ {
			if !toks[p].Is("pub") {
				continue
			}
			f := expNextSig(toks, p+1)
			if f < 0 || f >= close {
				continue
			}
			if toks[f].Is("sig") {
				f = expNextSig(toks, f+1)
				if f < 0 || f >= close {
					continue
				}
			}
			if toks[f].Kind != Ident || expIsGoKeyword(toks[f].Text) {
				continue
			}
			field, up := toks[f].Text, expUpperFirst(toks[f].Text)
			out[typeName+"."+field] = up
			out[typeUp+"."+field] = up
		}
		i = close
	}
	return out
}

// ScanExports 返回源码的「书写名 → 导出名」表。
func ScanExports(src string) map[string]string {
	toks := New(src).AllTokens()
	s := &expStream{toks: toks, out: map[string]string{}}
	s.scanPubMarks()
	for k, v := range expScanFieldExports(toks) {
		s.out[k] = v
	}
	return s.out
}
