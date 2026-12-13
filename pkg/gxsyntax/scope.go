package gxsyntax

import "strconv"

// Scope 收集「本文件小写声明的符号」，供外部符号还原时防误伤。
//
// GX 书写约定：外部 Go 符号按真实拼写照抄即可（NewRequest、Method）。
// 全大写缩写（URL、StatusOK）直接写大写，转译器原样保留；也兼容「首字母
// 小写」的旧写法（newRequest、uRL、method），selector 右侧的小写名由
// upperFirst 还原。全程无需 importer、无类型推导。要排除的是「自己声明的
// 私有字段/变量/方法」——它们同样是小写书写，生成 Go 时保持小写，不能还原。
//
// Scope 在 pub 转换之后收集：pub 声明的名字此时已大写，不会被误收为私有名。

// ImportOrigin 标记一条 import 的来源。
//   - ImportGo: 外部/运行时 Go 包，维持 upperFirst 兼容旧写法。
//   - ImportGX: 本地 GX 模块，符号大小写严格由被导入方 pub 决定。
type ImportOrigin uint8

const (
	ImportGo ImportOrigin = iota
	ImportGX
)

// ImportInfo 是单条 import 的解析结果。
//   - Pkg: 源码中 selector 左侧使用的包名/别名；
//   - Path: import 路径（未加引号）；
//   - Origin: Go / GX；
//   - Exports: 仅 GX 来源有效——「书写方使用的名字 → 被导入方导出名」。
//     由被导入方 pub 表严格给出，不做 upperFirst 猜测。
type ImportInfo struct {
	Pkg     string
	Path    string
	Origin  ImportOrigin
	Exports map[string]string
}

type Scope struct {
	imports       map[string]ImportInfo // import 包名 / 别名 → 解析结果（升级自 map[string]bool）
	private       map[string]bool       // 本文件小写声明的名字（参数/局部变量/私有字段/私有方法/私有类型等）
	privateFields map[string]bool       // 仅 struct 字段与方法名——真正可能出现在 selector 右侧的私有符号（L-7）
}

func (s *Scope) HasImport(name string) bool { _, ok := s.imports[name]; return ok }

// ImportOf 返回 import 的解析结果；第二个返回值表示是否存在该 import。
func (s *Scope) ImportOf(name string) (ImportInfo, bool) {
	info, ok := s.imports[name]
	return info, ok
}
func (s *Scope) IsPrivate(name string) bool      { return s.private[name] }
func (s *Scope) IsPrivateField(name string) bool { return s.privateFields[name] }

// collectScope 在 pub 转换之后调用；此时 pub 名已大写，天然排除。
// 单文件模式（无模块上下文）下所有 import 视为 Go 来源，行为与改造前一致。
func collectScope(toks []Token) *Scope { return collectScopeWithImports(toks, nil) }

// collectScopeWithImports 收集作用域，并按 imports（import 路径 → ImportInfo）为
// 每条 import 打上来源标签。imports 为 nil 或某路径未命中时，默认按 Go 来源处理，
// 保证单文件转译零回归。Pkg 一律以源码实际使用的包名/别名覆盖。
func collectScopeWithImports(toks []Token, imports map[string]ImportInfo) *Scope {
	s := &Scope{imports: map[string]ImportInfo{}, private: map[string]bool{}, privateFields: map[string]bool{}}
	for _, sp := range collectImportSpecs(toks) {
		info, ok := imports[sp.path]
		if !ok {
			info = ImportInfo{Path: sp.path, Origin: ImportGo}
		}
		info.Pkg = sp.pkg
		s.imports[sp.pkg] = info
	}
	s.collectPrivate(toks)
	return s
}

type importSpec struct {
	alias string // 显式别名，可能为空
	path  string // import 路径（未加引号）
	pkg   string // 实际包名（别名或由路径推断）
}

// collectImportSpecs 解析 import 声明，拿到别名、路径与实际包名。
func collectImportSpecs(toks []Token) []importSpec {
	var specs []importSpec
	add := func(alias, lit string) {
		realPath, err := strconv.Unquote(lit)
		if err != nil {
			realPath = stringsTrim(lit, "\"`")
		}
		pkg := alias
		if pkg == "" {
			pkg = pkgNameFromPath(lit)
		}
		if realPath == "" || pkg == "_" || pkg == "." {
			return
		}
		specs = append(specs, importSpec{alias: alias, path: realPath, pkg: pkg})
	}
	for i := 0; i < len(toks); i++ {
		if !toks[i].is("import") {
			continue
		}
		j := i + 1
		for j < len(toks) {
			k := toks[j].Kind
			if k == Space || k == Newline || k == Comment {
				j++
				continue
			}
			break
		}
		if j < len(toks) && toks[j].Text == "(" {
			j++
			alias := ""
			for j < len(toks) && toks[j].Text != ")" {
				t := toks[j]
				switch {
				case t.Kind == Newline:
					j++
					continue
				case t.Kind == Ident && alias == "":
					alias = t.Text
				case t.Kind == String:
					add(alias, t.Text)
					alias = ""
				}
				j++
			}
			continue
		}
		alias := ""
		for j < len(toks) && toks[j].Kind != Newline && !toks[j].is("import") {
			t := toks[j]
			if t.Kind == Ident && alias == "" {
				alias = t.Text
			}
			if t.Kind == String {
				add(alias, t.Text)
				break
			}
			j++
		}
	}
	return specs
}

// ScanPackageName 返回源码的 package 声明名；找不到返回空串。
// 供 pkg/module 按 package 分组 .gx 文件复用。
func ScanPackageName(src string) string {
	toks := New(src).AllTokens()
	for i := 0; i < len(toks); i++ {
		if !toks[i].is("package") {
			continue
		}
		j := i + 1
		for j < len(toks) && (toks[j].Kind == Space || toks[j].Kind == Newline || toks[j].Kind == Comment) {
			j++
		}
		if j < len(toks) && toks[j].Kind == Ident {
			return toks[j].Text
		}
	}
	return ""
}

// ScanImports 返回源码中所有 import 路径（未加引号、已解析别名/去引号）。
// 供 pkg/module 建立依赖图复用——import 语法的健壮解析只在本包维护一份。
func ScanImports(src string) []string {
	specs := collectImportSpecs(New(src).AllTokens())
	out := make([]string, 0, len(specs))
	for _, sp := range specs {
		out = append(out, sp.path)
	}
	return out
}

// stringsTrim 是 strings.Trim 的小副本，避免为此再引入 strings 包（本文件只用这一处）。
func stringsTrim(s, cutset string) string {
	for len(s) > 0 && containsRune(cutset, rune(s[0])) {
		s = s[1:]
	}
	for len(s) > 0 && containsRune(cutset, rune(s[len(s)-1])) {
		s = s[:len(s)-1]
	}
	return s
}

func containsRune(s string, r rune) bool {
	for _, c := range s {
		if c == r {
			return true
		}
	}
	return false
}

// collectPrivate 扫描所有「小写声明」位置。pub 名此时已大写，自动排除。
func (s *Scope) collectPrivate(toks []Token) {
	add := func(t Token) {
		if t.Kind == Ident && isLowerStart(t.Text) && !isGoKeyword(t.Text) {
			s.private[t.Text] = true
		}
	}
	// addField 登记真正会出现在 selector 右侧的私有符号（struct 字段/方法名）：
	// 同时进 private（对外的 IsPrivate 视图）与 privateFields（selector 精确保护）。
	// 局部变量/参数名即使与某外部结构体字段同名，也不进 privateFields，
	// 不保护 selector（L-7）。
	addField := func(t Token) {
		if t.Kind == Ident && isLowerStart(t.Text) && !isGoKeyword(t.Text) {
			s.private[t.Text] = true
			s.privateFields[t.Text] = true
		}
	}
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		switch t.Text {
		case "func":
			s.collectFuncDecls(toks, i, add, addField)
		case "var", "const", "type":
			j := nextSig(toks, i+1)
			if j < 0 {
				continue
			}
			if toks[j].Text == "(" {
				s.collectGroupNames(toks, j, add)
				continue
			}
			// 包级 var/const/type 的名字不进私有表：它们不会出现在 selector 右侧，
			// 若收录反而会误保护「同名的外部结构体字段」。真正要保护的是 struct 字段。
			if t.is("type") {
				if st := nextSig(toks, j+1); st >= 0 && toks[st].is("struct") {
					if br := nextSig(toks, st+1); br >= 0 && toks[br].Text == "{" {
						s.collectStructFields(toks, br, addField)
					}
				}
			}
		case "struct":
			// 匿名 struct（对象字面量降级产物等）：收集其字段名，
			// 避免 transformExternal 把 x.inner 误当外部字段大写。
			if br := nextSig(toks, i+1); br >= 0 && toks[br].Text == "{" {
				s.collectStructFields(toks, br, addField)
			}
		case ":=":
			p := prevSig(toks, i-1)
			for p >= 0 {
				if p < len(toks) {
					add(toks[p])
				}
				q := prevSig(toks, p-1)
				if q >= 0 && toks[q].Text == "," {
					p = prevSig(toks, q-1)
				} else {
					break
				}
			}
		}
	}
}

// collectFuncDecls 收集接收者名、方法名、参数名。
// 方法名（有接收者时的函数名）同时登记到 privateFields——它是 selector 右侧
// 的私有符号（p.helper() 不应被外部还原大写）；普通函数名与参数不登记。
func (s *Scope) collectFuncDecls(toks []Token, fi int, add, addField func(Token)) {
	j := nextSig(toks, fi+1)
	if j < 0 {
		return
	}
	isMethod := false
	if toks[j].Text == "(" {
		s.collectParenIdents(toks, j, add) // 接收者 (p point)
		close := matchDelim(toks, j, "(", ")")
		j = nextSig(toks, close+1)
		isMethod = true
	}
	if j < 0 {
		return
	}
	add(toks[j]) // 函数名 / 方法名
	if isMethod && toks[j].Kind == Ident {
		addField(toks[j]) // 私有方法名：selector 右侧保护
	}
	k := nextSig(toks, j+1)
	if k >= 0 && toks[k].Text == "(" {
		s.collectParenIdents(toks, k, add) // 参数
	}
}

// collectParenIdents 按逗号/换行的分段，收集每段首个标识符（参数/接收者名）。
func (s *Scope) collectParenIdents(toks []Token, open int, add func(Token)) {
	close := matchDelim(toks, open, "(", ")")
	if close <= open {
		return
	}
	first := true
	for i := open + 1; i < close; i++ {
		t := toks[i]
		if t.Kind == Space || t.Kind == Comment {
			continue
		}
		if t.Kind == Newline || t.Text == "," {
			first = true
			continue
		}
		if first {
			add(t)
			first = false
		}
	}
}

// collectGroupNames 收集 var ( ... ) / const ( ... ) 每行首个标识符。
func (s *Scope) collectGroupNames(toks []Token, open int, add func(Token)) {
	close := matchDelim(toks, open, "(", ")")
	if close <= open {
		return
	}
	lineStart := true
	for i := open + 1; i < close; i++ {
		t := toks[i]
		if t.Kind == Newline {
			lineStart = true
			continue
		}
		if t.Kind == Space || t.Kind == Comment {
			continue
		}
		if lineStart {
			add(t)
			lineStart = false
		}
	}
}

// collectStructFields 收集 struct { ... } 顶层字段名。
// 每个行首以及顶层逗号之后的标识符都是字段名——覆盖 `a, b int` 这种
// 多名字共享类型的写法（H-4：漏收 b 会导致 t.b 被外部符号改写误大写）。
// 嵌套结构（depth>0）内的逗号/标识符跳过，不误收嵌套字段。
func (s *Scope) collectStructFields(toks []Token, open int, add func(Token)) {
	close := matchDelim(toks, open, "{", "}")
	if close <= open {
		return
	}
	depth, expectName := 0, true
	for i := open + 1; i <= close; i++ {
		t := toks[i]
		switch t.Text {
		case "{", "[", "(":
			depth++
		case "}", "]", ")":
			depth--
		}
		if depth > 0 {
			continue
		}
		if t.Kind == Newline || t.Text == ";" || t.Text == "," {
			expectName = true
			continue
		}
		if t.Kind == Space || t.Kind == Comment {
			continue
		}
		if expectName {
			add(t)
			expectName = false
		}
	}
}

func matchDelim(toks []Token, open int, l, r string) int {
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
	return open
}
