package compiler

// pub 可见性转换：gx 统一小写书写，pub 标记的首字母在转译时大写。
//
// 作用域：紧随 pub 的标识符；对 func 会跳过接收者找方法名；
// 对 var/const 分组声明会大写组内每一行的首个标识符。

type stream struct {
	toks []Token
	// pubNames 记录「小写原名 → 大写导出名」，供小写形式的引用处还原。
	// 全大写书写的引用原样保留，不进此表。
	pubNames map[string]string
}

// ns 返回 i 之后第一个非空白/注释 token 的下标。
func (s *stream) ns(i int) int {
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

// recordName 记录一处「小写原名 → 大写导出名」映射。
func (s *stream) recordName(lower, upper string) {
	if s.pubNames != nil && lower != upper {
		if _, exists := s.pubNames[lower]; !exists {
			s.pubNames[lower] = upper
		}
	}
}

func (s *stream) upper(i int) {
	if i < len(s.toks) && s.toks[i].Kind == Ident && s.toks[i].Text != "_" {
		orig := s.toks[i].Text
		up := upperFirst(orig)
		s.toks[i].Text = up
		s.recordName(orig, up)
	}
}

// skipParens 给定 '(' 下标，返回匹配 ')' 之后的下标。
func (s *stream) skipParens(open int) int {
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

// upperGroup 处理 `pub var (` / `pub const (` 分组：每行首标识符大写。
func (s *stream) upperGroup(open int) int {
	depth := 0
	lineStart := true
	closed := len(s.toks)
	for i := open; i < len(s.toks); i++ {
		t := s.toks[i]
		if t.Text == "(" {
			depth++
			if i == open {
				lineStart = true
				continue
			}
		}
		if t.Text == ")" {
			depth--
			if depth == 0 {
				closed = i
				break
			}
		}
		if t.Kind == Newline {
			lineStart = true
			continue
		}
		if t.Kind == Space || t.Kind == Comment {
			continue
		}
		if lineStart {
			lineStart = false
			if t.Kind == Ident && t.Text != "_" && !isGoKeyword(t.Text) {
				s.upper(i)
			}
		}
	}
	return closed
}

var goKeywords = map[string]bool{
	"break": true, "default": true, "func": true, "interface": true, "select": true,
	"case": true, "defer": true, "go": true, "map": true, "struct": true,
	"chan": true, "else": true, "goto": true, "package": true, "switch": true,
	"const": true, "fallthrough": true, "if": true, "range": true, "type": true,
	"continue": true, "for": true, "import": true, "return": true, "var": true,
}

func isGoKeyword(s string) bool { return goKeywords[s] }

// applyPubAt 对 k 处的声明关键字施加 pub 语义。
func (s *stream) applyPubAt(k int) {
	if k >= len(s.toks) || s.toks[k].Kind != Ident {
		return
	}
	switch s.toks[k].Text {
	case "func":
		j := s.ns(k + 1)
		if j < len(s.toks) && s.toks[j].Text == "(" {
			j = s.ns(s.skipParens(j))
		}
		if j < len(s.toks) && s.toks[j].Kind == Ident {
			s.upper(j)
		}
	case "type":
		s.upper(s.ns(k + 1))
	case "var", "const":
		j := s.ns(k + 1)
		if j < len(s.toks) && s.toks[j].Text == "(" {
			s.upperGroup(j)
		} else {
			s.upper(j)
		}
	case "enum":
		// 由 enum 转换层负责（pub enum → 类型名与成员均导出）
	default:
		if !isGoKeyword(s.toks[k].Text) {
			s.upper(k)
		}
	}
}

// restoreRefs 把引用处的「小写 pub 原名」还原为大写导出名。
//
// gx 约定一切标识符小写书写；pub 声明的名字在生成 Go 时被大写，
// 因此所有对它们的引用（函数调用、类型引用、字段/方法访问）也要同步大写。
// names 由 pub/enum 两层收集；已是大写或不在表中的标识符一律不动。
// 与 pub 同名的局部变量（及其函数体内的引用）不还原（M-5）。
//
// P2：遮蔽判断改走 bindings.ResolveAt —— 解析到非包级（SkGlobal）绑定即为
// 局部遮蔽（BkLocal/BkParam/局部 var），自动跳过；删去 collectLocalShadows。
// isLocalValueShadow 判断 name 是否在某个函数/块作用域内被声明为局部值
// （局部变量、形参、range 变量）。只认真正的值绑定，排除 struct 字段——
// pub struct 字段会进裸名 names 表，若把它当遮蔽会误伤 selector 还原。
//
// 用途：JSX 插值由 lexExprScene 重新词法化，token 的 Pos 被重置为 JSX 根位置
// （IsGen=true），ResolveAt 用这个假坐标查不到函数体内的局部变量。对这类 token
// 用「名字是否为某处局部值」做遮蔽兜底，避免局部变量与 pub struct 字段同名时被
// 误还原成大写（如局部 text → Text，恰好又有 Token.Text 字段 → 隐蔽语义错误）。
func isLocalValueShadow(b *Bindings, name string) bool {
	for _, bd := range b.AllBindings() {
		if bd.Name != name || bd.Scope == nil {
			continue
		}
		if bd.Scope.Kind == SkGlobal || bd.Scope.Kind == SkStruct {
			continue
		}
		switch bd.Kind {
		case BkLocal, BkVar, BkParam, BkRangeVar:
			return true
		}
	}
	return false
}

func restoreRefs(in []Token, names map[string]string, b *Bindings) []Token {
	if len(names) == 0 {
		return in
	}
	out := append([]Token{}, in...)
	// declAt：绑定声明处的当前 token（按稳定 Pos.Offset 索引）。用于区分
	// 「pub 符号的裸引用」与「恰好和 pub/枚举名同名的普通变量」——后者声明
	// 仍是小写（未被 transformPub 大写），不能还原，否则会撞上生成的类型名。
	var declAt map[int]Token
	if b != nil {
		declAt = make(map[int]Token, len(in))
		for _, t := range in {
			declAt[t.Pos.Offset] = t
		}
	}
	for i := range out {
		t := &out[i]
		if t.Kind != Ident || !isLowerStart(t.Text) {
			continue
		}
		if isGoKeyword(t.Text) || t.Text == "pub" || t.Text == "enum" {
			continue
		}
		up, ok := names[t.Text]
		if !ok {
			continue
		}
		// 解析到局部绑定（非包级）→ 该名字在此处被遮蔽，不还原。
		if b != nil {
			if bd := b.ResolveAt(t.Text, t.Pos); bd != nil {
				if bd.Scope != nil && bd.Scope.Kind != SkGlobal {
					continue
				}
				// 包级且是普通值绑定（var/const/func/sig…）：若声明处 token
				// 仍是小写，说明这是一个和 pub/枚举名同名的普通变量，不是类型
				// 裸引用——不还原。pub 变量的声明已被 transformPub 大写，其
				// 裸引用仍照常还原（声明处 token 非小写开头，不命中此分支）。
				if isPlainValueBindingKind(bd.Kind) {
					if dt, exists := declAt[bd.DeclPos.Offset]; exists && isLowerStart(dt.Text) {
						continue
					}
				}
			}
			// JSX 插值 token 的 Pos 是假坐标，上面查不到。用局部值遮蔽兜底。
			if t.IsGen && isLocalValueShadow(b, t.Text) {
				continue
			}
		}
		t.Text = up
	}
	return out
}

// isPlainValueBindingKind 判断绑定是否为「普通值声明」——这类声明若与 pub/枚举名
// 同名，其小写裸引用应保留为变量，不能还原成大写导出名（否则与生成类型/常量撞名）。
// 不含 BkType：类型名不参与值遮蔽，且 enum 类型名本就不进绑定表。
func isPlainValueBindingKind(k BindingKind) bool {
	switch k {
	case BkVar, BkConst, BkFunc, BkSignal, BkComputed, BkParam, BkLocal, BkRangeVar:
		return true
	}
	return false
}

// ScanExports 扫描一份 .gx 源码，返回其 pub 导出表「小写原名 → 导出名」。
//
// 这是 pkg/module 建立 GX 模块导出符号表的入口：只需 lex + enum/pub 两个阶段
// （导出名由声明处的大写结果决定），不跑 sig/JSX/类型等无关阶段，速度快、
// 耦合低。导出名严格来自被导入方，供导入方还原时精确查表，不做 upperFirst 猜测。
//
// 除顶层符号外，还收集 struct 的 pub 字段导出，用限定名「Type.field → Field」
// 表示（Type 同时存原名与导出名两种 key，兼容书写方用小写/大写类型名引用）。
// 这样 lib.box{value:9} 的字段能严格按被导入方 pub 声明还原，不做猜测。
func ScanExports(src string) map[string]string {
	toks := New(src).AllTokens()
	names := map[string]string{}
	// 字段级导出必须在 transformPub 之前扫原始 token（pub 与字段原名还在）。
	for k, v := range scanFieldExports(toks) {
		names[k] = v
	}
	// enum 也可以 pub：其类型名/成员名的导出映射由 transformEnum 记录。
	toks = transformEnum(toks, names)
	toks = transformPub(toks, names)
	_ = toks // 仅需 names 副作用
	return names
}

// scanFieldExports 扫描所有 `type X struct { pub field ... }`，为 pub 字段生成
// 限定名导出映射。字段导出名与 transformPub 一致（upperFirst）。
// 生成两种类型名 key（原名 X 与导出名 UpperX），兼容书写方用任一种引用类型。
func scanFieldExports(toks []Token) map[string]string {
	out := map[string]string{}
	for i := 0; i < len(toks); i++ {
		if !toks[i].is("type") {
			continue
		}
		j := nextSig(toks, i+1)
		if j < 0 || toks[j].Kind != Ident {
			continue
		}
		typeName := toks[j].Text
		k := nextSig(toks, j+1)
		if k < 0 || !toks[k].is("struct") {
			continue
		}
		br := nextSig(toks, k+1)
		if br < 0 || toks[br].Text != "{" {
			continue
		}
		close := matchDelim(toks, br, "{", "}")
		if close <= br {
			continue
		}
		typeUp := upperFirst(typeName)
		for p := br + 1; p < close; p++ {
			if !toks[p].is("pub") {
				continue
			}
			f := nextSig(toks, p+1)
			if f < 0 || f >= close || toks[f].Kind != Ident || isGoKeyword(toks[f].Text) {
				continue
			}
			field, up := toks[f].Text, upperFirst(toks[f].Text)
			out[typeName+"."+field] = up
			out[typeUp+"."+field] = up
		}
		i = close
	}
	return out
}

// transformPub 删除 pub token 并大写其目标标识符。
// names 收集「小写原名 → 大写导出名」，供引用处统一还原。
func transformPub(in []Token, names map[string]string) []Token {
	s := &stream{toks: append([]Token{}, in...), pubNames: names}
	out := make([]Token, 0, len(s.toks))
	for i := 0; i < len(s.toks); i++ {
		t := s.toks[i]
		if t.is("pub") {
			k := s.ns(i + 1)
			s.applyPubAt(k)
			continue // 丢弃 pub 本身
		}
		out = append(out, t)
	}
	return out
}
