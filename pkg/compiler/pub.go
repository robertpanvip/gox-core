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
	// b 是绑定表（可选）。主回填在 Binder 阶段的 scanPubMarks（原始 token 流，
	// 坐标最准）；此处是运行时兜底——覆盖 pub sig 被 rewriteSignals 展开、
	// 声明 Pos 重置到 sig 关键字位置这类 Binder 阶段之后才漂移的场景。
	// 两处回填幂等（IsPub=true / PubName=upperFirst），同时执行无副作用。
	// 无绑定表的调用点（ScanExports / 单 stage dump）为 nil，回填静默跳过。
	b *Bindings
	// lastEnumDecl genEnum 展开完一个 enum 声明后的摘要，供 transformEnum
	// 构建「GX 声明名 → 常量前缀+成员集」注册表（点号引用改写用）。
	lastEnumDecl *gxEnumDecl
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
		if orig != up {
			s.toks[i].NoLower = true // pub 提升的大写：pubonly emit 禁止降级
		}
		s.recordName(orig, up)
		// 回填绑定的导出镜像（单一权威数据来源）。Pos.Offset 是跨 transform
		// 稳定的身份锚点，声明 token 的大写不移动其位置，故 DeclAt 通常可命中。
		// 例外：pub sig 在 rewriteSignals 阶段被展开时，声明标识符的 Pos 被
		// 重置到 sig 关键字位置，DeclAt 落空——此时用包级前向解析兜底找到
		// BkSignal 绑定（ResolveAt 在 SkGlobal 对未可见声明有前向兜底）。
		if s.b != nil {
			bd := s.b.DeclAt(s.toks[i].Pos)
			if bd == nil {
				bd = s.b.ResolveAt(orig, s.toks[i].Pos)
			}
			if bd != nil && bd.Scope != nil && bd.Scope.Kind == SkGlobal {
				bd.IsPub = true
				bd.PubName = up
			}
		}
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

// isPrivateFieldRef 判断 out[idx] 处的「小写原名」是否其实是「私有 struct 字段引用」，
// 而非对同名 pub 符号的引用。撞名场景（`pub func (s *T) dir()` 与私有字段 `dir`
// 共存）下，编译器靠大小写区分：产物里方法导出为 Dir、字段仍小写 dir，二者不冲突；
// 但源码里两处都写小写 dir，restoreRefs 必须按上下文把「字段引用」排除在还原之外。
//
// 覆盖两种上下文：
//  1. selector 右侧 `s.dir` / `s.dir()`：用 Bindings.SelAt 按 receiver 推断类型
//     解析 selector，命中 BkField（且该字段非 pub）即为私有字段；
//  2. 复合字面量 key `&T{dir: v}` / `T{dir: v}`：下一个有效 token 是 ':'，
//     且 Bindings 中存在同名的私有 BkField 声明时视为字段 key。
//
// 只认「非 pub 的字段绑定」——pub 字段本身会被 restoreRefs 还原成导出名，不属于
// 这里的保护对象；宁可少保护也不能误放行，避免把真正的方法引用卡住。
func isPrivateFieldRef(out []Token, idx int, b *Bindings) bool {
	if b == nil {
		return false
	}
	name := out[idx].Text

	// 上下文 1：selector 右侧。前一个有效 token 是 '.'。
	if dot := prevSig(out, idx-1); dot >= 0 && out[dot].Text == "." {
		// 1a. 简单 receiver `s.dir`：用 SelAt 按 receiver 推断类型解析字段。
		if recv := prevSig(out, dot-1); recv >= 0 && out[recv].Kind == Ident {
			if bd := b.SelAt(name, out[recv].Pos, out[idx].Pos); bd != nil &&
				bd.Kind == BkField && !bd.IsPub {
				return true
			}
		}
		// 1b. 链式 receiver `s.palette.text`：SelAt 只认简单标识符 receiver，
		// 链尾字段名解析不到。此时若该名字存在「私有 BkField 声明」且与某个 pub
		// 符号撞名，保守按字段访问处理（保持小写）。这正是撞名 getter 的场景：
		// 字符 `text` 既是私有字段又与 pub 方法 text() 同名，链式访问的链尾只可能
		// 是字段（方法调用链尾一般显式带 ()，且方法名此时已大写）。
		for _, bd := range b.AllBindings() {
			if bd.Name == name && bd.Kind == BkField && !bd.IsPub {
				return true
			}
		}
	}

	// 上下文 2：复合字面量字段 key `name:`。仅当该名字确实是某个 struct 的
	// 私有字段声明时才保护——避免把 map 字面量 key / label 等误判。
	if nxt := nextSig(out, idx+1); nxt >= 0 && out[nxt].Text == ":" {
		for _, bd := range b.AllBindings() {
			if bd.Name == name && bd.Kind == BkField && !bd.IsPub {
				return true
			}
		}
	}
	return false
}

func restoreRefs(in []Token, names map[string]string, b *Bindings) []Token {
	if len(names) == 0 && (b == nil || len(b.exportNames) == 0) {
		return in
	}
	out := append([]Token{}, in...)
	for i := range out {
		t := &out[i]
		if t.Kind != Ident || !isLowerStart(t.Text) {
			continue
		}
		if isGoKeyword(t.Text) || t.Text == "pub" || t.Text == "enum" {
			continue
		}
		// 私有字段引用（撞名场景）：保持小写，不还原为同名 pub 导出名。
		if isPrivateFieldRef(out, i, b) {
			continue
		}
		// 有 Binder 时完全用它的一次扫描结果：原始 token 流上扫全所有 pub 符号，
		// 包括 enum 三类（类型名 / 拼接成员名 / Parse 函数）——这些靠 DeclAt 在
		// 调用点发现不了。names 表仅在无 Binder 的 stage/ScanExports 路径兜底。
		// 已验证：去掉 names 兜底后 47 个真实 .gx 产物逐字节不变，Binder 表完整。
		up, ok := "", false
		if b != nil {
			up, ok = b.exportNames[t.Text]
		} else {
			up, ok = names[t.Text]
		}
		if !ok {
			continue
		}
		if b != nil {
			// 单一权威：解析到绑定时，用声明自带的 IsPub/PubName 判断。
			// - pub 声明已回填 → IsPub=true → 用 PubName（通常等同 up）
			// - 局部遮蔽 / 同名普通变量 → 绑定非 pub（IsPub=false）→ 不还原
			if bd := b.ResolveAt(t.Text, t.Pos); bd != nil {
				if bd.Scope != nil && bd.Scope.Kind != SkGlobal {
					continue // 非包级 = 局部遮蔽
				}
				if !bd.IsPub {
					// 包级但非 pub 的绑定：与 pub 符号同名的普通变量/类型，
					// 其小写引用应保留原样，不能还原成大写导出名。
					continue
				}
				if bd.PubName != "" {
					up = bd.PubName
				}
			}
			// 解析不到绑定（enum 拼接成员名 / Parse 函数 / JSX 假坐标等）：
			// 用 Binder 导出表的 up 还原，但 JSX 插值需局部值遮蔽兜底。
			if t.IsGen && isLocalValueShadow(b, t.Text) {
				continue
			}
		}
		if t.Text != up {
			t.NoLower = true // 小写引用被 pub 还原为大写：pubonly emit 禁止降级
		}
		t.Text = up
	}
	return out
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
	// 统一跨文件符号分析：裸名导出以 Binder 的一次扫描（scanPubMarks +
	// scanEnumPubExports）为权威来源，与主管线 restoreRefs 用同一套规则，
	// 不再另起 transformEnum/transformPub 的旁路扫描。
	// 两套实现曾对 `pub sig field` 结论不一致：旁路把 sig 关键字误当字段名
	// （产出 sig→Sig 且漏掉 field），Binder 则正确登记 field→Field。
	b := Bind(toks)
	out := make(map[string]string, len(b.exportNames))
	for k, v := range b.exportNames {
		out[k] = v
	}
	// 限定名 key（box.field / Box.field）由字段扫描补齐，供书写方 selector 查表。
	for k, v := range scanFieldExports(toks) {
		out[k] = v
	}
	return out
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
			if f < 0 || f >= close {
				continue
			}
			// `pub sig field T`：pub 修饰的是字段名 field，跳过 sig 关键字。
			if toks[f].is("sig") {
				f = nextSig(toks, f+1)
				if f < 0 || f >= close {
					continue
				}
			}
			if toks[f].Kind != Ident || isGoKeyword(toks[f].Text) {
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
	return transformPubWithBindings(in, names, nil)
}

// transformPubWithBindings 在 transformPub 基础上，把导出的声明回填到 Binding
// （IsPub/PubName）。b 为 nil 时退化为原行为。
func transformPubWithBindings(in []Token, names map[string]string, b *Bindings) []Token {
	s := &stream{toks: append([]Token{}, in...), pubNames: names, b: b}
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
