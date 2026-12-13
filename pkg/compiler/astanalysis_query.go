// astanalysis_query.go —— AstAnalysis 的守卫/诊断收集与 Analyzer 接口方法实现。
package compiler

import (
	"strings"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// ---- 守卫 / else shadow 收集 ----

// collectGuards 遍历 NTypeGuard 节点，建立 Guard 与 else shadow 语义。
func (a *AstAnalysis) collectGuards(root *Node) {
	var walk func(*Node, *Node) // (node, 所属 if)
	walk = func(n *Node, ownerIf *Node) {
		if n == nil {
			return
		}
		curIf := ownerIf
		if n.Kind == NIf {
			curIf = n
		}
		if n.Kind == NTypeGuard && ownerIf != nil {
			g := syntaxapi.Guard{
				Pos:     syntaxapi.Pos{Offset: n.Tok.Pos.Offset, Line: n.GuardPosLine, Col: n.GuardPosCol},
				Recv:    n.Name,
				Target:  typeFromText(n.GuardType),
				Negated: n.GuardNegated,
			}
			// thenUsesRecv / condUsesRecv：扫描守卫所在 if 的 then 块与条件尾部。
			g.ThenUsesRecv = blockUsesName(ownerIf, n.Name, true)
			g.CondUsesRecv = g.ThenUsesRecv || strings.TrimSpace(n.GuardTail) != ""
			a.guards[keyOf(g.Pos)] = g

			// union-member 诊断：守卫目标不是 recv 声明联合的成员（仅当声明为
			// 已知联合时，对齐 syntax.collectGuards 的语义）。
			if !n.GuardNegated {
				if decl := a.declaredTypeOf(n.Name); decl.IsUnion() && !decl.Has(g.Target.String()) {
					syntaxapi.AppendDiag(&a.diags, g.Pos, "union-member",
						"类型 "+g.Target.String()+" 不属于 "+n.Name+" 的联合类型 "+decl.String())
				}
			}

			// else 排除法 shadow：当联合去掉目标后剩单一具体类型、且 else 块内
			// 确实引用了 recv 时，才可注入（否则会引入未使用变量错误）。
			if decl := a.declaredTypeOf(n.Name); decl.IsUnion() && blockUsesName(ownerIf, n.Name, false) {
				rest := decl.Without(strings.TrimSpace(n.GuardType))
				if !rest.IsUnion() && rest.String() != "never" && rest.String() != "unknown" {
					ep := a.elseBracePos(ownerIf)
					if ep.Line > 0 {
						a.elseShadows[keyOf(ep)] = syntaxapi.ElseShadow{
							Recv: n.Name, RecvPos: g.Pos, Narrow: rest,
						}
					}
				}
			}
		}
		for _, c := range n.Children {
			walk(c, curIf)
		}
	}
	walk(root, nil)
}

// blockUsesName 判断 then 块（isThen=true）内是否引用了 name。
func blockUsesName(ifNode *Node, name string, isThen bool) bool {
	if ifNode == nil || name == "" {
		return false
	}
	// 定位 then 块与 else 块：NIf 的子节点中第一个 NBlock 为 then。
	var blocks []*Node
	for _, c := range ifNode.Children {
		if c.Kind == NBlock {
			blocks = append(blocks, c)
		}
	}
	if len(blocks) == 0 {
		return false
	}
	idx := 0
	if !isThen && len(blocks) > 1 {
		idx = 1
	}
	var found bool
	var walk func(*Node)
	walk = func(n *Node) {
		if n == nil || found {
			return
		}
		if n.Kind == NIdent && n.Name == name {
			found = true
			return
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(blocks[idx])
	return found
}

// elseBracePos 返回 if 的 else 块 '{' 的坐标；无 else 返回 NoPos。
func (a *AstAnalysis) elseBracePos(ifNode *Node) syntaxapi.Pos {
	if ifNode == nil {
		return syntaxapi.NoPos
	}
	var blocks []*Node
	for _, c := range ifNode.Children {
		if c.Kind == NBlock {
			blocks = append(blocks, c)
		}
	}
	if len(blocks) < 2 {
		return syntaxapi.NoPos
	}
	b := blocks[1]
	for _, c := range b.Children {
		if c.Kind == NPunct && c.Text() == "{" {
			return c.Tok.Pos
		}
	}
	return b.Tok.Pos
}

// ---- 诊断收集 ----

// collectDiagnostics 把 AST 的 Diagnose 结果转成 syntaxapi.GXDiagnostic。
// 注意：infer-return-mismatch / union-member 等语义诊断由 AST Diagnose 提供，
// 与 syntax 语义层的同名码对齐（对拍时按 Code@pos 比对）。
func (a *AstAnalysis) collectDiagnostics(root *Node) {
	for _, d := range Diagnose(root) {
		a.diags = append(a.diags, syntaxapi.GXDiagnostic{
			Pos:     d.Pos,
			Code:    d.Code,
			Message: d.Message,
		})
	}
	// infer-return-mismatch：省略返回类型的函数若各 return 分支推断类型不一致，
	// 报诊断到函数名位置（对齐 syntax.transformFuncReturnInfer）。AST 建树阶段
	// 已把每个表达式的推断类型回填到 InferredType，这里只做一致性检查。
	var walkFuncs func(*Node)
	walkFuncs = func(n *Node) {
		if n == nil {
			return
		}
		if n.Kind == NFunc && n.FuncNeedsReturnInfer {
			a.checkReturnConsistency(n)
		}
		for _, c := range n.Children {
			walkFuncs(c)
		}
	}
	walkFuncs(root)
}

// checkReturnConsistency 检测省略返回类型函数的多分支 return 类型一致性。
func (a *AstAnalysis) checkReturnConsistency(fn *Node) {
	fv, _ := fn.View.(*FuncView)
	if fv == nil || fv.Body == nil {
		return
	}
	var groups [][]string
	var names []string
	walk(fv.Body, func(n *Node) bool {
		if n == fv.Body {
			return true
		}
		switch n.Kind {
		case NFunc, NFuncLit, NLambda:
			return false // 嵌套函数的 return 不属于外层
		case NReturn:
			rv, _ := n.View.(*ReturnView)
			if rv == nil || len(rv.Values) == 0 {
				groups = append(groups, nil)
				names = append(names, "")
				return true
			}
			row := []string{}
			for _, val := range rv.Values {
				if val.HasInferredType && known(val.InferredType) {
					row = append(row, val.InferredType.String())
				} else {
					row = append(row, "?")
				}
			}
			groups = append(groups, row)
			names = append(names, valText(rv.Values[0]))
		}
		return true
	})

	// 取首个可判定组为基准，找第一个不一致的已知类型。
	var base []string
	for _, g := range groups {
		if len(g) > 0 {
			base = g
			break
		}
	}
	if len(base) == 0 {
		return
	}
	for _, g := range groups {
		if len(g) != len(base) {
			continue
		}
		for i := range g {
			if g[i] == "?" || base[i] == "?" {
				continue
			}
			if g[i] != base[i] {
				pos := fn.Tok.Pos
				if fv.Name != nil && fv.Name.Tok.Pos.Line > 0 {
					pos = fv.Name.Tok.Pos
				}
				syntaxapi.AppendDiag(&a.diags, pos, "infer-return-mismatch",
					"多个 return 的类型不一致（"+strings.Join(base, ",")+" 与 "+strings.Join(g, ",")+"），请显式写出返回类型")
				return
			}
		}
	}
}

// valText 返回表达式的紧凑文本（诊断消息兜底用）。
func valText(n *Node) string {
	if n == nil {
		return ""
	}
	return compactType(TypeText(n))
}

// ---- Analyzer 接口方法 ----

// FuncSig 返回名为 name 的函数签名（首个匹配）。
func (a *AstAnalysis) FuncSig(name string) (syntaxapi.FuncSig, bool) {
	if a == nil {
		return syntaxapi.FuncSig{}, false
	}
	s, ok := a.sigByName[name]
	return s, ok
}

// FuncSigAtTok 返回包含 token 下标 idx 的函数签名（取函数体区间最小者）。
func (a *AstAnalysis) FuncSigAtTok(idx int) (syntaxapi.FuncSig, bool) {
	if a == nil {
		return syntaxapi.FuncSig{}, false
	}
	best, bestSpan := -1, 1<<30
	for i, s := range a.sigs {
		if idx > s.BodyFrom && idx < s.BodyTo {
			if span := s.BodyTo - s.BodyFrom; span < bestSpan {
				bestSpan, best = span, i
			}
		}
	}
	if best < 0 {
		return syntaxapi.FuncSig{}, false
	}
	return a.sigs[best], true
}

// FuncSigAtGx 返回包含 GX 坐标的函数签名。
func (a *AstAnalysis) FuncSigAtGx(line, col int) (syntaxapi.FuncSig, bool) {
	if a == nil {
		return syntaxapi.FuncSig{}, false
	}
	return a.FuncSigAtTok(a.idxNearGx(line, col))
}

// TypeAtGx 返回 GX 坐标处变量 name 的收窄后类型（只认有 shadow 的收窄）。
func (a *AstAnalysis) TypeAtGx(name string, line, col int) (syntaxapi.Type, bool) {
	if a == nil {
		return syntaxapi.Type{}, false
	}
	idx := a.idxNearGx(line, col)
	if idx < 0 {
		return syntaxapi.Type{}, false
	}
	t := a.TypeAtShadowed(name, idx)
	if t.String() == "unknown" && !t.IsUnion() {
		return syntaxapi.Type{}, false
	}
	return t, true
}

// TypeAt 返回 token 下标 idx 处变量 name 的有效类型（声明类型 + 收窄事实）。
func (a *AstAnalysis) TypeAt(name string, idx int) syntaxapi.Type {
	base := a.declaredTypeAt(name, idx)
	return a.narrowAt(name, idx, base, false)
}

// TypeAtShadowed 只叠加有 shadow 注入的收窄事实。
func (a *AstAnalysis) TypeAtShadowed(name string, idx int) syntaxapi.Type {
	base := a.declaredTypeAt(name, idx)
	return a.narrowAt(name, idx, base, true)
}

// declaredTypeAt 返回 idx 之前最近的 name 声明类型：只取作用域覆盖 idx 的符号，
// 并在其中选声明下标最大的（块作用域遮蔽，对齐 syntax.declaredTypeAt）。
func (a *AstAnalysis) declaredTypeAt(name string, idx int) syntaxapi.Type {
	list := a.symByName[name]
	var best *syntaxapi.Symbol
	for i := range list {
		s := &list[i]
		if idx < s.ScopeFrom || idx >= s.ScopeTo {
			continue
		}
		if best == nil || s.DeclIdx > best.DeclIdx {
			best = s
		}
	}
	if best == nil {
		return syntaxapi.Type{Name: "unknown"}
	}
	return best.Type
}

// declaredTypeOf 返回 name 的声明类型（首个符号）。
func (a *AstAnalysis) declaredTypeOf(name string) syntaxapi.Type {
	list := a.symByName[name]
	if len(list) == 0 {
		return syntaxapi.Type{Name: "unknown"}
	}
	return list[0].Type
}

// narrowAt 叠加覆盖 idx 的守卫收窄。shadowed=true 时只在 then/else shadow 成立处
// 叠加（对齐 syntax 的 TypeAtShadowed 口径）。
func (a *AstAnalysis) narrowAt(name string, idx int, base syntaxapi.Type, shadowed bool) syntaxapi.Type {
	off := a.offsetOfIdx(idx)
	if off < 0 {
		return base
	}
	cur := base
	var walk func(*Node)
	walk = func(n *Node) {
		if n == nil {
			return
		}
		if n.Kind == NIf {
			if g := findChild(n, NTypeGuard); g != nil && g.Name == name {
				// 判断 idx 是否落在 then 块内。
				var blocks []*Node
				for _, c := range n.Children {
					if c.Kind == NBlock {
						blocks = append(blocks, c)
					}
				}
				if len(blocks) > 0 && inNodeRange(blocks[0], off) && !g.GuardNegated {
					cur = typeFromText(g.GuardType)
				} else if len(blocks) > 1 && inNodeRange(blocks[1], off) {
					if es, ok := a.elseShadows[keyOf(syntaxapi.Pos{
						Line: a.lineOfOffset(a.elseBracePos(n).Offset),
						Col:  a.colOfOffset(a.elseBracePos(n).Offset),
					})]; ok && es.Recv == name {
						cur = es.Narrow
					}
				}
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(a.root)
	return cur
}

// offsetOfIdx 返回 token 下标 idx 对应的字节偏移。
func (a *AstAnalysis) offsetOfIdx(idx int) int {
	if idx < 0 || idx >= len(a.offsets) {
		return -1
	}
	return a.offsets[idx]
}

// inNodeRange 判断字节偏移 off 是否落在节点覆盖范围内（用 Start/End 的真实偏移）。
func inNodeRange(n *Node, off int) bool {
	if n == nil {
		return false
	}
	s, e := n.Start().Offset, n.End().Offset
	if s <= 0 && e <= 0 {
		return false
	}
	return off >= s && off <= e
}

// lineOfOffset / colOfOffset 把字节偏移换算成 GX 行列。
func (a *AstAnalysis) lineOfOffset(off int) int {
	if off < 0 || a.root == nil {
		return 0
	}
	// 从节点的 Tok.Pos 取最近的合法行列：遍历找覆盖 off 的叶。
	var found syntaxapi.Pos
	var walk func(*Node)
	walk = func(n *Node) {
		if n == nil || found.Line > 0 {
			return
		}
		if n.Tok.Pos.Line > 0 {
			p := n.Tok.Pos
			if p.Offset <= off && off <= p.Offset+len(n.Text()) {
				found = p
				return
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(a.root)
	return found.Line
}

func (a *AstAnalysis) colOfOffset(off int) int {
	// 行首偏移 + 列 = off；用源码直接算，精确且简单。
	if off < 0 || off > len(a.src) {
		return 0
	}
	lineStart := 0
	line := 1
	for i := 0; i < off; i++ {
		if a.src[i] == '\n' {
			line++
			lineStart = i + 1
		}
	}
	_ = line
	return off - lineStart + 1
}

// GuardAt 返回位于 Pos p 的 is 守卫。
func (a *AstAnalysis) GuardAt(p syntaxapi.Pos) (syntaxapi.Guard, bool) {
	if a == nil {
		return syntaxapi.Guard{}, false
	}
	g, ok := a.guards[keyOf(p)]
	return g, ok
}

// ElseShadowAt 返回位于 Pos p 的 else shadow。
func (a *AstAnalysis) ElseShadowAt(p syntaxapi.Pos) (syntaxapi.ElseShadow, bool) {
	if a == nil {
		return syntaxapi.ElseShadow{}, false
	}
	s, ok := a.elseShadows[keyOf(p)]
	return s, ok
}

// Diagnostics 返回语义诊断副本。
func (a *AstAnalysis) Diagnostics() []syntaxapi.GXDiagnostic {
	if a == nil {
		return nil
	}
	return append([]syntaxapi.GXDiagnostic(nil), a.diags...)
}

// MergeDiags 按 Code 去重合入外部诊断。
func (a *AstAnalysis) MergeDiags(diags []syntaxapi.GXDiagnostic) {
	if a == nil || len(diags) == 0 {
		return
	}
	seen := map[string]bool{}
	for _, d := range a.diags {
		seen[d.Code] = true
	}
	for _, d := range diags {
		if seen[d.Code] {
			continue
		}
		seen[d.Code] = true
		a.diags = append(a.diags, d)
	}
}

// Symbols 返回符号副本。
func (a *AstAnalysis) Symbols() []syntaxapi.Symbol {
	if a == nil {
		return nil
	}
	return append([]syntaxapi.Symbol(nil), a.syms...)
}

// NamedType 返回命名别名展开类型（含 p_/大小写回退）。
func (a *AstAnalysis) NamedType(name string) (syntaxapi.Type, bool) {
	if a == nil {
		return syntaxapi.Type{}, false
	}
	t, ok := a.namedTypes[name]
	if !ok {
		candidates := []string{}
		if strings.HasPrefix(name, "p_") {
			candidates = append(candidates, strings.TrimPrefix(name, "p_"))
		}
		candidates = append(candidates, upperFirst(name), lowerFirstStr(name))
		for _, c := range candidates {
			if t, ok = a.namedTypes[c]; ok {
				break
			}
		}
	}
	return t, ok && t.String() != "unknown"
}

// ---- 跨文件大小写诊断（import-case / import-field-case）----

// collectImportCaseDiags 在携带跨文件 import 来源表时，从只读 AST 复刻 syntax
// 的 transformExternal / transformCompositeFields 的大小写诊断（不改产物：
// 产物侧由 emit 的 external 还原负责；这里只报"写错大小写"给 LSP/check）。
//
// 覆盖两类：
//   - import-case：selector `util.ADD` 的右侧写错大小写（导出的是 Add）；
//   - import-field-case：外部包复合字面量 `util.box{VALUE: 9}` 的字段名写错。
func (a *AstAnalysis) collectImportCaseDiags(root *Node) {
	if len(a.imports) == 0 {
		return
	}
	// import 别名 → ImportInfo：只有 ImportGX 来源严格查导出表。
	aliasInfo := map[string]syntaxapi.ImportInfo{}
	for _, sp := range importSpecs(root) {
		if info, ok := a.imports[sp.path]; ok && info.Origin == syntaxapi.ImportGX {
			aliasInfo[sp.alias] = info
		}
	}
	if len(aliasInfo) == 0 {
		return
	}
	var walk func(*Node)
	walk = func(n *Node) {
		if n == nil {
			return
		}
		switch n.Kind {
		case NSelector:
			a.checkSelectorCase(n, aliasInfo)
		case NCompositeLit:
			a.checkCompositeCase(n, aliasInfo)
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(root)
}

// checkSelectorCase 检查 `alias.Sel` 右侧大小写（对齐 caseFoldTopLevelExport）。
func (a *AstAnalysis) checkSelectorCase(n *Node, aliasInfo map[string]syntaxapi.ImportInfo) {
	ch := n.Children
	if len(ch) < 3 || ch[0].Kind != NIdent || ch[1].Text() != "." || ch[2].Kind != NIdent {
		return
	}
	info, ok := aliasInfo[ch[0].Name]
	if !ok {
		return
	}
	sel, exports := ch[2].Name, info.Exports
	if _, exists := exports[sel]; exists {
		return
	}
	if _, isExport := exports[upperFirstSimple(sel)]; isExport {
		return
	}
	if real := caseFoldGXExportFront(exports, sel); real != "" {
		appendDiagAt(a, ch[2], "import-case",
			"符号 \""+sel+"\" 大小写错误：包 "+info.Path+" 导出的是 \""+real+"\"")
	}
}

// checkCompositeCase 检查 `alias.Type{Field: ...}` 字段名大小写
// （对齐 caseFoldGXField）。字段名条目在 exports 中以 "Type.orig" 为键。
func (a *AstAnalysis) checkCompositeCase(n *Node, aliasInfo map[string]syntaxapi.ImportInfo) {
	ch := n.Children
	// 形态：ident "." ident "{" ... "}"
	if len(ch) < 4 || ch[0].Kind != NIdent || ch[1].Text() != "." || ch[2].Kind != NIdent || ch[3].Text() != "{" {
		return
	}
	info, ok := aliasInfo[ch[0].Name]
	if !ok {
		return
	}
	typeName, exports := ch[2].Name, info.Exports
	// 字段名区：从 '{' 之后到匹配的 '}'，只处理相对深度 0 的 `ident :`。
	depth := 0
	for i := 4; i < len(ch); i++ {
		c := ch[i]
		switch c.Text() {
		case "{", "(", "[":
			depth++
			continue
		case "}", ")", "]":
			if c.Text() == "}" && depth == 0 {
				return
			}
			depth--
			continue
		}
		if depth != 0 || c.Kind != NIdent {
			continue
		}
		// 下一个显著 token 是否为 ':'
		k := i + 1
		for k < len(ch) && ch[k].Kind == NTrivia {
			k++
		}
		if k >= len(ch) || ch[k].Text() != ":" {
			continue
		}
		field := c.Name
		if _, exists := exports[typeName+"."+field]; exists {
			continue
		}
		if real := caseFoldGXFieldFront(exports, typeName, field); real != "" {
			appendDiagAt(a, c, "import-field-case",
				"字段 \""+field+"\" 大小写错误：类型 "+typeName+" 导出的是 \""+real+"\"")
		}
	}
}

// appendDiagAt 用标识符叶的源码位置追加一条诊断。
func appendDiagAt(a *AstAnalysis, n *Node, code, msg string) {
	pos := n.Tok.Pos
	a.diags = append(a.diags, syntaxapi.GXDiagnostic{Pos: pos, Code: code, Message: msg})
}

// caseFoldGXExportFront 按大小写不敏感在 GX 顶层导出表里找唯一导出名，
// 排除书写本身已是原名/导出名的情况（对齐 syntax.caseFoldTopLevelExport）。
func caseFoldGXExportFront(exports map[string]string, sel string) string {
	candidates := map[string]bool{}
	for k, v := range exports {
		if strings.Contains(k, ".") {
			continue
		}
		if strings.EqualFold(k, sel) || strings.EqualFold(v, sel) {
			candidates[v] = true
		}
	}
	if len(candidates) != 1 {
		return ""
	}
	var only string
	for v := range candidates {
		only = v
	}
	if sel == only {
		return ""
	}
	for k, exp := range exports {
		if strings.Contains(k, ".") {
			continue
		}
		if k == sel && exp == only {
			return ""
		}
	}
	return only
}

// caseFoldGXFieldFront 按大小写不敏感在 GX 字段导出表里找唯一导出字段名
// （对齐 syntax.caseFoldGXField）。键为 "Type.orig"，值为导出字段名。
func caseFoldGXFieldFront(exports map[string]string, typeName, field string) string {
	candidates := map[string]bool{}
	for k, v := range exports {
		dot := strings.Index(k, ".")
		if dot < 0 {
			continue
		}
		typ, orig := k[:dot], k[dot+1:]
		if typ != typeName && typ != upperFirstSimple(typeName) {
			continue
		}
		if strings.EqualFold(orig, field) || strings.EqualFold(v, field) {
			candidates[v] = true
		}
	}
	if len(candidates) != 1 {
		return ""
	}
	var only string
	for v := range candidates {
		only = v
	}
	if field == only {
		return ""
	}
	for k, exp := range exports {
		dot := strings.Index(k, ".")
		if dot < 0 {
			continue
		}
		typ, orig := k[:dot], k[dot+1:]
		if (typ == typeName || typ == upperFirstSimple(typeName)) && orig == field && exp == only {
			return ""
		}
	}
	return only
}
