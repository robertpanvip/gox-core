// astanalysis.go —— AST 驱动的 GX 语义查询层。
//
// 目标：替代 syntax.AnalyzeSemantics（token 流语义层）。所有语义值都从
// compiler 的只读 AST 树取得——名字解析靠 Parse 阶段挂在标识符叶上的
// Node.Bind，类型靠 infer.go 的递归推断与 TypeOf 投影，函数签名靠 FuncView，
// 守卫靠 NTypeGuard 节点，诊断靠 Diagnose。token 下标仅供对外查询接口兼容
// （TypeAt/FuncSigAtTok 用），内部通过一张轻量 offset→idx 表换算。
//
// 本文件实现 syntaxapi.Analyzer 契约；等价性由 analysis_contract_test.go
// 的 golden 快照对拍保证（阶段 0 冻结的基准）。
package compiler

import (
	"strconv"
	"strings"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// AstAnalysis 是 AST 驱动的语义查询结果。持有根树与可选的 token 坐标桥接表。
type AstAnalysis struct {
	root *Node
	src  string // 源码文本（供 GX 行列→字节偏移换算）

	// syms 是按声明偏移排序的符号副本（供 Symbols 与按名查找）。
	syms []syntaxapi.Symbol
	// symByName[name] 收集同名符号的所有声明（按偏移排序），供遮蔽查找。
	symByName map[string][]syntaxapi.Symbol

	// sigs 是函数签名索引（按声明顺序）。
	sigs []syntaxapi.FuncSig
	// sigByName[name] 是首个同名函数签名。
	sigByName map[string]syntaxapi.FuncSig

	// namedTypes 是命名类型别名表：type U = A|B → U: 联合。
	namedTypes map[string]syntaxapi.Type

	// guards / elseShadows 按源码坐标定位。
	guards      map[posKey]syntaxapi.Guard
	elseShadows map[posKey]syntaxapi.ElseShadow

	// diags 是语义诊断（AST Diagnose + 返回类型推断不匹配）。
	diags []syntaxapi.GXDiagnostic

	// imports 是跨文件 import 来源表（path → ImportInfo）。供 import-case /
	// import-field-case 大小写诊断（对齐 syntax.transformExternal / transformCompositeFields）。
	// nil 表示单文件模式，不做跨文件大小写检查。
	imports map[string]syntaxapi.ImportInfo

	// offIdx 把字节偏移映射到最近的 token 下标，兼容 TypeAt/FuncSigAtTok 接口。
	// offsets 按升序，idxAt(off) 返回 offsets 中 <= off 的最大者的 idx。
	offsets []int
	idxOf   []int
}

type posKey struct{ line, col int }

func keyOf(p syntaxapi.Pos) posKey { return posKey{p.Line, p.Col} }

// NewAstAnalysis 从源码建立 AST 语义查询。token 坐标表由源码构造，语义值全走 AST。
func NewAstAnalysis(src string) *AstAnalysis {
	return NewAstAnalysisFromTree(Parse(src), src)
}

// NewAstAnalysisFromTree 从已解析的树建立语义查询；src 仅用于建立坐标桥接表。
func NewAstAnalysisFromTree(root *Node, src string) *AstAnalysis {
	return newAstAnalysis(root, src, nil)
}

// NewAstAnalysisWithImports 携带跨文件 import 来源表建立语义查询，启用
// import-case / import-field-case 大小写诊断（对齐 syntax 跨文件管线）。
func NewAstAnalysisWithImports(root *Node, src string, imports map[string]syntaxapi.ImportInfo) *AstAnalysis {
	return newAstAnalysis(root, src, imports)
}

func newAstAnalysis(root *Node, src string, imports map[string]syntaxapi.ImportInfo) *AstAnalysis {
	a := &AstAnalysis{
		root:        root,
		src:         src,
		symByName:   map[string][]syntaxapi.Symbol{},
		sigByName:   map[string]syntaxapi.FuncSig{},
		namedTypes:  map[string]syntaxapi.Type{},
		guards:      map[posKey]syntaxapi.Guard{},
		elseShadows: map[posKey]syntaxapi.ElseShadow{},
		imports:     imports,
	}
	a.buildOffsetIndex(src)
	if root == nil {
		return a
	}
	// 顺序关键：先建命名类型表（占位），符号/签名收集时才能展开类型别名。
	a.collectNamedTypes(root)
	a.collectSymbols(root)
	a.collectSigs(root)
	a.collectGuards(root)
	a.collectDiagnostics(root)
	a.collectImportCaseDiags(root)
	return a
}

// buildOffsetIndex 建立字节偏移→token 下标的桥接表。这里只做纯文本扫描
// （不借 syntax 词法器的语义），只为兼容 token 下标的对外查询接口。语义值
// 仍全部来自 AST。阶段 C 词法器搬入 syntaxapi 后可改为复用其 Lexer。
func (a *AstAnalysis) buildOffsetIndex(src string) {
	// 每个非 trivia 起点记一个 token；下标与 token 流口径对齐（含 trivia 也计数，
	// 使 idxAt 行为接近 syntax.AllTokens）。这里用 UTF-8 字节扫描，空格/换行/
	// 注释作为独立 token 计入，保证 TypeAt(name, idx) 的 idx 语义一致。
	i := 0
	for i < len(src) {
		start := i
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			for i < len(src) && (src[i] == ' ' || src[i] == '\t' || src[i] == '\r' || src[i] == '\n') {
				i++
			}
		case c == '/' && i+1 < len(src) && (src[i+1] == '/' || src[i+1] == '*'):
			if src[i+1] == '/' {
				for i < len(src) && src[i] != '\n' {
					i++
				}
			} else {
				i += 2
				for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
					i++
				}
				if i+1 < len(src) {
					i += 2
				} else {
					i = len(src)
				}
			}
		case c == '"' || c == '\'' || c == '`':
			q := c
			i++
			for i < len(src) {
				if src[i] == '\\' && q != '`' {
					i += 2
					continue
				}
				if src[i] == q {
					i++
					break
				}
				i++
			}
		default:
			// 标识符 / 数字 / 运算符：按连续同类块切分（足够定位，不求精确词法）。
			isWord := isIdentByte(c)
			i++
			for i < len(src) {
				cs := src[i]
				if isWord {
					if isIdentByte(cs) || cs >= '0' && cs <= '9' {
						i++
						continue
					}
				} else if !isIdentByte(cs) && !(cs >= '0' && cs <= '9') && cs != ' ' && cs != '\t' && cs != '\r' && cs != '\n' {
					i++
					continue
				}
				break
			}
		}
		a.offsets = append(a.offsets, start)
		a.idxOf = append(a.idxOf, len(a.offsets)-1)
	}
}

// idxAt 返回覆盖（最接近）字节偏移 off 的 token 下标，等价于 syntax.idxNear。
func (a *AstAnalysis) idxAt(off int) int {
	if len(a.offsets) == 0 {
		return -1
	}
	// 二分找最后一个 <= off 的起点。
	lo, hi, best := 0, len(a.offsets)-1, -1
	for lo <= hi {
		mid := (lo + hi) / 2
		if a.offsets[mid] <= off {
			best = mid
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	if best < 0 {
		return 0
	}
	return a.idxOf[best]
}

// idxNearGx 用 GX 行列找最近的字节偏移，再换算 token 下标。
func (a *AstAnalysis) idxNearGx(line, col int) int {
	off := a.offsetOfGx(line, col)
	if off < 0 {
		return -1
	}
	return a.idxAt(off)
}

// offsetOfGx 把 GX 行列换算成字节偏移（按源码行切分，列按字节）。
func (a *AstAnalysis) offsetOfGx(line, col int) int {
	src := a.src
	if line <= 0 || col <= 0 {
		return -1
	}
	cur := 1
	off := 0
	for off < len(src) && cur < line {
		if src[off] == '\n' {
			cur++
		}
		off++
	}
	if cur != line {
		return -1
	}
	return off + col - 1
}

// ---- 类型文本转换 ----

// typeFromText 把规范类型文本转成 syntaxapi.Type。联合以 | 切分（顶层），
// 与 syntaxapi.Type.String() 的可读形态互逆。
func typeFromText(s string) syntaxapi.Type {
	s = strings.TrimSpace(s)
	if s == "" {
		return syntaxapi.Type{Name: "unknown"}
	}
	// 顶层 '|' 切分（忽略 struct{...} 内部）。
	var parts []string
	depth := 0
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '{', '[', '(':
			depth++
		case '}', ']', ')':
			depth--
		case '|':
			if depth == 0 {
				parts = append(parts, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	parts = append(parts, strings.TrimSpace(s[start:]))
	if len(parts) >= 2 {
		t := syntaxapi.Type{}
		for _, p := range parts {
			t.Members = append(t.Members, syntaxapi.Type{Name: compactType(p)})
		}
		return t
	}
	return syntaxapi.Type{Name: compactType(s)}
}

// compactType 去掉类型文本中的空白（对齐 syntax.typeFromTokens 的紧凑输出，
// 如 struct { X int } → struct{Xint}）。
func compactType(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// typeInfoToType 把 compiler.TypeInfo 投影为 syntaxapi.Type。
func typeInfoToType(ti TypeInfo) syntaxapi.Type {
	if ti.Unknown || ti.String() == "" {
		return syntaxapi.Type{Name: "unknown"}
	}
	return typeFromText(ti.String())
}

// ---- 符号表 ----

// isVarBindKind 报告 Bind 是否属于变量类符号（与 syntax.collectSymbols 口径
// 一致：只收参数/接收者/var/const/sig/命名返回，不含函数/类型/字段/import）。
func isVarBindKind(k BindKind) bool {
	switch k {
	case BVar, BSig, BParam, BRecv, BResult, BConst:
		return true
	}
	return false
}

// collectSymbols 遍历标识符叶，收集变量类符号。声明类型经命名别名展开。
// 符号携带声明所在最内层块（或函数体）的 token 下标范围，供 declaredTypeAt
// 按坐标做块作用域遮蔽查找（对齐 syntax.collectSymbols 的 scopeOf 口径）。
func (a *AstAnalysis) collectSymbols(root *Node) {
	seen := map[string]bool{} // Name|DeclOffset 去重（引用叶与声明叶共享同一 Bind）
	// 块栈：栈顶是当前声明所处的最内层作用域块。
	var scopeStack []*Node
	var walk func(*Node)
	walk = func(n *Node) {
		if n == nil {
			return
		}
		// 进入块/函数体压栈，退出弹栈；函数参数声明落在其 body 块内。
		pushScope := n.Kind == NBlock
		if pushScope {
			scopeStack = append(scopeStack, n)
		}
		if n.Kind == NIdent && n.Name != "" && n.Bind != nil && isVarBindKind(n.Bind.Kind) {
			typ := a.expandType(typeInfoToType(n.Bind.Type), map[string]bool{n.Name: true})
			// 声明锚点偏移：Binding.Decl 下探同名声明叶，退化用当前叶偏移。
			declOff := n.Tok.Pos.Offset
			if n.Bind.Decl != nil {
				if d := declLeafOffset(n.Bind.Decl, n.Name); d >= 0 {
					declOff = d
				}
			}
			key := n.Name + "|" + strconv.Itoa(declOff)
			if !seen[key] {
				seen[key] = true
				// 作用域边界必须与 idxNearGx 同一套下标体系（buildOffsetIndex
				// 把连续空白合成一个 token），不能直接用 Node.From/To（parser
				// 每个 trivia 独立计数）。故用 block 的字节偏移经 idxAt 换算。
				scopeFrom, scopeTo := 0, 1<<30
				if len(scopeStack) > 0 {
					blk := scopeStack[len(scopeStack)-1]
					if f := a.idxAt(blk.Start().Offset); f >= 0 {
						scopeFrom = f
					}
					if t := a.idxAt(blk.End().Offset); t >= 0 {
						scopeTo = t + 1 // 含结束括号所在 token
					}
				}
				sym := syntaxapi.Symbol{
					Name:      n.Name,
					Type:      typ,
					DeclIdx:   a.idxAt(declOff),
					ScopeFrom: scopeFrom,
					ScopeTo:   scopeTo,
				}
				a.syms = append(a.syms, sym)
				a.symByName[n.Name] = append(a.symByName[n.Name], sym)
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
		if pushScope {
			scopeStack = scopeStack[:len(scopeStack)-1]
		}
	}
	walk(root)
}

// declLeafOffset 在声明节点子树里找第一个名为 name 的标识符叶偏移。
func declLeafOffset(decl *Node, name string) int {
	if decl == nil {
		return -1
	}
	var found int = -1
	var walk func(*Node)
	walk = func(n *Node) {
		if n == nil || found >= 0 {
			return
		}
		if n.Kind == NIdent && n.Name == name {
			found = n.Tok.Pos.Offset
			return
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(decl)
	return found
}

// ---- 函数签名 ----

// collectSigs 遍历 NFunc，从 FuncView 收集签名（参数/返回值保留联合）。
func (a *AstAnalysis) collectSigs(root *Node) {
	var walk func(*Node)
	walk = func(n *Node) {
		if n == nil {
			return
		}
		if n.Kind == NFunc {
			if v, ok := n.View.(*FuncView); ok && v.Name != nil && v.Name.Name != "" {
				sig := syntaxapi.FuncSig{Name: v.Name.Name}
				for _, p := range v.ParamsList {
					if p.Type != nil {
						sig.Params = append(sig.Params, a.expandType(typeInfoToType(TypeOf(p.Type)), map[string]bool{}))
					} else {
						sig.Params = append(sig.Params, syntaxapi.Type{Name: "unknown"})
					}
				}
				if v.Results != nil {
					sig.Results = append(sig.Results, a.expandType(typeInfoToType(TypeOf(v.Results)), map[string]bool{}))
				} else if known(v.InferredReturn) {
					sig.Results = append(sig.Results, a.expandType(typeInfoToType(v.InferredReturn), map[string]bool{}))
				}
				// 函数体区间（字节偏移）→ token 下标。
				if v.Body != nil {
					sig.BodyFrom = a.nodeStartIdx(v.Body)
					sig.BodyTo = a.nodeEndIdx(v.Body)
				}
				a.sigs = append(a.sigs, sig)
				if _, exists := a.sigByName[sig.Name]; !exists {
					a.sigByName[sig.Name] = sig
				}
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(root)
}

// nodeStartIdx / nodeEndIdx 把节点覆盖的字节范围换算成 token 下标区间。
func (a *AstAnalysis) nodeStartIdx(n *Node) int {
	if n == nil {
		return 0
	}
	return a.idxAt(n.Start().Offset)
}

func (a *AstAnalysis) nodeEndIdx(n *Node) int {
	if n == nil {
		return 0
	}
	return a.idxAt(n.End().Offset)
}

// ---- 命名类型 ----

// collectNamedTypes 遍历 NType，建立命名类型表。两遍：先占位（避免自引用/前向
// 引用死循环），再解析底层类型（含 struct 与联合），联合成员中的别名递归展开。
func (a *AstAnalysis) collectNamedTypes(root *Node) {
	type decl struct {
		name string
		n    *Node
	}
	var decls []decl
	var walk func(*Node)
	walk = func(n *Node) {
		if n == nil {
			return
		}
		if n.Kind == NType && n.Name != "" {
			decls = append(decls, decl{n.Name, n})
			a.namedTypes[n.Name] = syntaxapi.Type{Name: "unknown"} // 占位
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(root)

	for _, d := range decls {
		v, _ := d.n.View.(*TypeView)
		var raw syntaxapi.Type
		if u := findChild(d.n, NUnion); u != nil {
			raw = typeFromText(TypeOf(u).String())
		} else if v != nil && v.Underlying != nil {
			ti := TypeOf(v.Underlying)
			if known(ti) {
				raw = typeFromText(ti.String())
			} else if v.Underlying.Kind == NStructType || v.Kind == "struct" {
				raw = typeFromText(TypeText(v.Underlying))
			}
		}
		if raw.String() == "unknown" {
			if v, ok := d.n.View.(*TypeView); ok && v.Kind == "struct" {
				raw = typeFromText(structTypeText(v))
			}
		}
		if raw.String() != "unknown" {
			a.namedTypes[d.name] = a.expandType(raw, map[string]bool{d.name: true})
		}
	}
}

// structTypeText 从 TypeView.Fields 构造紧凑 struct 类型文本（struct{Xint}），
// 对齐 syntax.typeFromTokens 对 struct 声明的紧凑输出。
func structTypeText(v *TypeView) string {
	var b strings.Builder
	b.WriteString("struct{")
	for _, f := range v.Fields {
		fv, _ := f.View.(*FieldView)
		if fv == nil || fv.Name == nil {
			continue
		}
		b.WriteString(fv.Name.Name)
		if fv.Type != nil {
			b.WriteString(compactType(TypeText(fv.Type)))
		}
	}
	b.WriteString("}")
	return b.String()
}

// expandType 递归展开类型中的命名别名（联合成员逐个展开），visited 防环。
func (a *AstAnalysis) expandType(t syntaxapi.Type, visited map[string]bool) syntaxapi.Type {
	if t.IsUnion() {
		out := syntaxapi.Type{}
		for _, m := range t.Members {
			em := a.expandType(m, visited)
			// 扁平化嵌套联合别名：`Val = Num | string`（Num = int | int64）
			// 应展开成 [int, int64, string]，而非 [[int|int64], string]——
			// check 的 Type.Accepts 只认扁平 Members（对齐 syntax 口径）。
			if em.IsUnion() {
				out.Members = append(out.Members, em.Members...)
			} else {
				out.Members = append(out.Members, em)
			}
		}
		return out
	}
	if t.Name == "" {
		return t
	}
	if sub, ok := a.namedTypes[t.Name]; ok && !visited[t.Name] && sub.String() != "unknown" {
		next := map[string]bool{}
		for k, v := range visited {
			next[k] = v
		}
		next[t.Name] = true
		return a.expandType(sub, next)
	}
	return t
}

// findChild 返回 n 的第一个 Kind 匹配的子节点（含多级仅查直接子）。
func findChild(n *Node, kind NodeKind) *Node {
	if n == nil {
		return nil
	}
	for _, c := range n.Children {
		if c.Kind == kind {
			return c
		}
	}
	return nil
}
