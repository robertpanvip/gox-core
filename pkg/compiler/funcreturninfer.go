package compiler

// =============================================================================
// 函数返回类型推断（第一档）
//
// GX 允许函数省略返回类型：
//
//	func add(x int, y int) { return x + y }
//
// 编译器在 Analyze 之后、transformQuestion 之前扫描这类函数，从 return 语句
// 推断返回类型并插入 token 流（Go 本身不允许省略函数返回类型，必须补全）。
//
// 设计约束（与用户确认）：
//   - 递归 / 自引用函数（函数体内调用自身）必须显式写返回类型，否则给诊断，
//     类似 TS 对递归函数的处理。原因：推断自身返回类型需不动点，且极易失真。
//   - 多个 return 类型不一致 → 诊断，不静默选一个。
//   - 推断不出类型 → 诊断要求显式写类型，绝不降级 any（避免静默错误）。
//   - 裸 return（无值）视为 void，与「有值 return」混用时报诊断。
//   - 多返回值 return a, b → (T1, T2)。
//
// 推断复用 lambda 的 inferExprType（字面量/运算/调用/字段链/方法调用等），
// 函数的形参转成 lambdaParam 传入，以求调用/字段推断尽可能精确。
// =============================================================================

import (
	"fmt"
	"sort"
	"strings"
)

// returnInferPlan 记录一个待补全返回类型的函数。
type returnInferPlan struct {
	funcIdx  int    // 'func' token 下标
	nameIdx  int    // 函数名下标
	name     string // 函数名
	close    int    // 参数 ')' 下标
	brace    int    // 函数体 '{' 下标
	bodyEnd  int    // 函数体 '}' 下标
	typeText string // 推断出的返回类型文本
	pos      Pos    // 诊断位置（函数名）
}

// returnInferCandidate 是一个省略返回类型的函数候选（推断前的完整信息）。
type returnInferCandidate struct {
	plan   returnInferPlan
	params []lambdaParam
	rets   []returnExprInfo
	calls  []string // 函数体内调用的具名函数名（跳过嵌套 func）
}

// returnExprInfo 是一条 return 语句的表达式信息。
type returnExprInfo struct {
	pos  Pos
	segs [][2]int // 顶层逗号切分的表达式区间（多返回值）
	bare bool     // 裸 return（无返回值）
}

// transformFuncReturnInfer 扫描并补全省略返回类型的函数。
// 签名表回填：Analysis.sigs 与 Bindings.funcSigs 都会更新，保证下游
// transformQuestion / JSX void 判断 / 调用点类型推断看到补全后的签名。
func transformFuncReturnInfer(toks []Token, an *Analysis, b *Bindings, sigTypes map[string]string) []Token {
	if an == nil {
		return toks
	}
	// 第一遍：收集所有省略返回类型的函数候选，同时记录函数体调用了哪些
	// 具名函数（用于递归检测与依赖顺序推断）。
	var cands []*returnInferCandidate
	byName := map[string]*returnInferCandidate{}
	for i := 0; i < len(toks); i++ {
		if !toks[i].is("func") {
			continue
		}
		nameIdx := funcNameAt(toks, i)
		if nameIdx < 0 { // 匿名函数 / lambda，跳过
			continue
		}
		open, close, ok := funcParamParens(toks, i)
		if !ok {
			continue
		}
		brace := findFuncBodyBrace(toks, close)
		if brace < 0 {
			continue
		}
		bodyEnd := matchDelim(toks, brace, "{", "}")
		if bodyEnd <= brace {
			continue
		}
		// 已有显式返回类型 → 跳过。
		if hasExplicitResult(toks, close+1, brace) {
			continue
		}
		name := toks[nameIdx].Text
		c := &returnInferCandidate{
			plan: returnInferPlan{
				funcIdx: i, nameIdx: nameIdx, name: name, close: close,
				brace: brace, bodyEnd: bodyEnd, pos: toks[nameIdx].Pos,
			},
			params: funcParamsAsLambdaParams(toks, open, close),
			rets:   collectReturnExprs(toks, brace, bodyEnd),
			calls:  calledNamesInBody(toks, brace, bodyEnd),
		}
		cands = append(cands, c)
		// 同名取首个（与 FuncSig 一致）。
		if _, exists := byName[name]; !exists {
			byName[name] = c
		}
	}
	if len(cands) == 0 {
		return toks
	}
	// 环检测 + 拓扑序：只关心对「同样省略返回类型的函数」的调用。
	// 递归（自调用）与互递归都在调用图中成环 → 要求显式类型。
	// topo 是 DFS 后序（被依赖者在前），按它单轮推断即可保证调用者推断时
	// 被调函数签名已回填——避免多轮重试的 O(N^2) 开销。
	cyclic, topo := detectInferCyclesAndTopo(cands, byName)
	for _, c := range cands {
		if cyclic[c.plan.name] {
			an.diags = append(an.diags, GXDiagnostic{
				Pos: c.plan.pos, Code: "infer-recursive",
				Message: fmt.Sprintf("函数 %s 递归/互递归且省略了返回类型，无法推断；请显式写出返回类型（如 func %s(...) T）", c.plan.name, c.plan.name),
			})
		}
	}
	// 拓扑序单轮推断：topo 已保证被依赖者排在调用者之前，每个函数推断时
	// 其依赖的省略函数签名都已回填。O(N+E)，无多轮重试。
	var plans []returnInferPlan
	for _, name := range topo {
		c := byName[name]
		if c == nil || cyclic[name] {
			continue
		}
		typeText, diag := inferReturnType(toks, c.rets, c.params, an, b, sigTypes)
		if diag != nil {
			d := *diag
			d.Pos = c.plan.pos
			if d.Code == "" {
				d.Code = "infer-return-failed"
				d.Message = fmt.Sprintf("函数 %s 的返回类型无法推断，请显式写出返回类型", c.plan.name)
			}
			an.diags = append(an.diags, d)
			continue
		}
		if typeText == "" { // 全裸 return → void，保持原样，不补全
			continue
		}
		c.plan.typeText = typeText
		plans = append(plans, c.plan)
		// 回填签名表，供拓扑序中其后的调用者立即使用。
		backfillResultType(an, b, c.plan.name, typeText)
	}
	if len(plans) == 0 {
		return toks
	}
	// 按 brace 下标降序插入，避免下标漂移。
	sort.Slice(plans, func(i, j int) bool { return plans[i].brace > plans[j].brace })
	out := append([]Token(nil), toks...)
	for _, p := range plans {
		insertPos := nextSig(out, p.close+1) // '{' 的位置（无返回类型时紧邻 ')'）
		if insertPos < 0 || insertPos >= len(out) || out[insertPos].Text != "{" {
			insertPos = findBraceBySourcePos(out, out[p.brace].Pos, p.brace)
		}
		if insertPos < 0 || insertPos >= len(out) {
			continue
		}
		typeToks := tokenizeTypeText(p.typeText, out[insertPos].Pos)
		typeToks = append(typeToks, tokSpace(" ", out[insertPos].Pos)) // 类型与 '{' 之间留空格
		out = append(out[:insertPos], append(typeToks, out[insertPos:]...)...)
	}
	return out
}

// hasExplicitResult 判断 ')' 与 '{' 之间是否存在有效的返回类型 token。
func hasExplicitResult(toks []Token, from, to int) bool {
	j := nextSigIn(toks, from, to)
	return j >= 0 && j < to && toks[j].Text != "{"
}

// nestedFuncRanges 预扫描函数体 [brace, bodyEnd) 内所有嵌套 func 字面量的
// 函数体区间 [bodyBrace, bodyEnd]。收集 return / 检测自调用时跳过这些区间，
// 因为其中的 return 与调用属于内层函数，不属于当前函数。
func nestedFuncRanges(toks []Token, brace, bodyEnd int) [][2]int {
	var ranges [][2]int
	for i := brace + 1; i < bodyEnd && i < len(toks); i++ {
		if !toks[i].is("func") {
			continue
		}
		// 函数体内的 func 都是字面量：形如 func(...) {...} 或 func(...) T {...}。
		_, close, ok := funcParamParens(toks, i)
		if !ok {
			continue
		}
		fb := findFuncBodyBrace(toks, close)
		if fb < 0 || fb >= bodyEnd {
			continue
		}
		fe := matchDelim(toks, fb, "{", "}")
		if fe > fb && fe <= bodyEnd {
			ranges = append(ranges, [2]int{fb, fe})
			i = fe // 跳到内层函数体末尾，避免重复扫描其中的 func
		}
	}
	return ranges
}

// inRanges 判断 idx 是否落在任一 [from,to] 区间内。
func inRanges(idx int, ranges [][2]int) bool {
	for _, r := range ranges {
		if idx > r[0] && idx < r[1] {
			return true
		}
	}
	return false
}

// calledNamesInBody 收集函数体 [brace, bodyEnd) 内调用的具名函数名（后跟 '('）。
// 跳过嵌套 func 字面量内部的调用（那些属于内层函数）。
func calledNamesInBody(toks []Token, brace, bodyEnd int) []string {
	ranges := nestedFuncRanges(toks, brace, bodyEnd)
	var out []string
	seen := map[string]bool{}
	for i := brace; i < bodyEnd && i < len(toks); i++ {
		if inRanges(i, ranges) {
			continue
		}
		t := toks[i]
		if t.Kind == Ident && isExportedGoIdent(t.Text) {
			// 跳过方法/字段调用：形如 `editorState.SetCharWidth(w)` 中，
			// `SetCharWidth` 前面是 `.`，它是接收者的方法而非顶层函数调用。
			// 若不跳过，包装函数 `func SetCharWidth(w float64){editorState.SetCharWidth(w)}`
			// 会因与自身同名而被误判成递归，触发 infer-recursive 诊断。
			if i > brace && toks[i-1].Text == "." {
				continue
			}
			if n := nextSig(toks, i+1); n >= 0 && n < bodyEnd && toks[n].Text == "(" {
				if !seen[t.Text] {
					seen[t.Text] = true
					out = append(out, t.Text)
				}
			}
		}
	}
	return out
}

// isExportedGoIdent 粗筛可能的函数名（排除关键字），避免把 if/for/return 当调用。
// Go 标识符后续字符允许数字（如 f1、foo2），不能因含数字漏掉调用边。
func isExportedGoIdent(s string) bool {
	if s == "" || isGoKeyword(s) {
		return false
	}
	for i, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_' ||
			(i > 0 && r >= '0' && r <= '9') {
			continue
		}
		return false
	}
	return true
}

// detectInferCyclesAndTopo 在省略返回类型的函数调用图上找环，并返回：
//   - cyclic：处于环中的函数名集合（递归/互递归 → 须显式类型）。
//   - topo：DFS 后序的拓扑序，被依赖者排在调用者之前，用于单轮推断。
//
// DFS 三色标记；每个处于回边路径上的节点标为环。后序 append 天然满足
// 「callee 先于 caller」，因此按 topo 顺序推断时无需多轮重试。
func detectInferCyclesAndTopo(cands []*returnInferCandidate, byName map[string]*returnInferCandidate) (map[string]bool, []string) {
	inferring := map[string]bool{}
	for name := range byName {
		inferring[name] = true
	}
	const (
		white = 0 // 未访问
		gray  = 1 // 在栈上
		black = 2 // 已完成
	)
	color := map[string]int{}
	cyclic := map[string]bool{}
	stack := []string{}
	var topo []string
	var visit func(string)
	visit = func(name string) {
		color[name] = gray
		stack = append(stack, name)
		c := byName[name]
		if c != nil {
			for _, callee := range c.calls {
				if !inferring[callee] {
					continue
				}
				switch color[callee] {
				case gray:
					// 回边：callee 在栈上 → 从 callee 到当前栈顶的路径成环。
					for i := len(stack) - 1; i >= 0; i-- {
						cyclic[stack[i]] = true
						if stack[i] == callee {
							break
						}
					}
				case white:
					visit(callee)
				}
			}
		}
		stack = stack[:len(stack)-1]
		color[name] = black
		topo = append(topo, name) // 后序：被依赖者先入 topo
	}
	for _, c := range cands {
		if color[c.plan.name] == white {
			visit(c.plan.name)
		}
	}
	return cyclic, topo
}

// collectReturnExprs 收集函数体 [brace, bodyEnd) 内属于本函数的 return 语句。
// 嵌套 func 字面量（func(...) {...}）内的 return 归内层函数，跳过。
func collectReturnExprs(toks []Token, brace, bodyEnd int) []returnExprInfo {
	ranges := nestedFuncRanges(toks, brace, bodyEnd)
	var out []returnExprInfo
	for i := brace; i < bodyEnd && i < len(toks); i++ {
		if inRanges(i, ranges) {
			continue
		}
		t := toks[i]
		if t.Kind == Ident && t.Text == "return" {
			exprFrom := nextSig(toks, i+1)
			if exprFrom < 0 || exprFrom >= bodyEnd || isStmtOrBlockStart(toks, exprFrom) {
				out = append(out, returnExprInfo{pos: t.Pos, bare: true})
				continue
			}
			exprTo := returnExprEnd(toks, exprFrom, bodyEnd)
			out = append(out, returnExprInfo{
				pos:  t.Pos,
				segs: splitTopLevelSegs(toks, exprFrom, exprTo),
			})
		}
	}
	return out
}

// isStmtOrBlockStart 判断 token 是否是语句/块起点（即裸 return）。
func isStmtOrBlockStart(toks []Token, i int) bool {
	if i < 0 || i >= len(toks) {
		return true
	}
	t := toks[i].Text
	return t == "}" || t == ";" || toks[i].Kind == Newline
}

// returnExprEnd 返回 return 表达式 [from,end) 的结束下标：到换行、分号或函数体 '}'。
func returnExprEnd(toks []Token, from, limit int) int {
	depth := 0
	for i := from; i < limit && i < len(toks); i++ {
		t := toks[i]
		switch t.Text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			if depth > 0 {
				depth--
			} else if t.Text == "}" {
				return i // 函数体结束
			}
		case ";":
			if depth == 0 {
				return i
			}
		}
		if t.Kind == Newline && depth == 0 {
			return i
		}
	}
	return limit
}

// inferLambdaExprType 推断 [from,to) 是否是一个 lambda 表达式（箭头 `=>` 或
// func 字面量），若是则返回其【函数类型】文本如 `func() int` / `func(x int) int`。
// 关键点：lambda 作为值被 return 时，其类型是函数类型，而非 body 的结果类型。
// 无法解析或推断不完整时返回 ""，交回调用方走 inferExprType。
func inferLambdaExprType(toks []Token, from, to int, outerParams []lambdaParam, an *Analysis, b *Bindings, sigTypes map[string]string) string {
	if from >= to {
		return ""
	}
	// 形态 1：箭头 lambda —— 段内找 '=>'（Operator kind，避免误命中 >= 等）。
	arrow := -1
	for i := from; i < to; i++ {
		if toks[i].Text == "=>" && toks[i].Kind == Operator {
			arrow = i
			break
		}
	}
	if arrow >= 0 {
		l := parseLambdaAt(toks, arrow)
		if l == nil || l.bodyTo > to {
			return ""
		}
		// 用现有 lambda 推断链得到参数类型与 body 结果类型。
		inferLambdaTypes(toks, l, an, b, sigTypes)
		var ps []string
		for _, p := range l.params {
			t := p.typeText
			if t == "" || t == "any" {
				t = "any"
			}
			// Go 函数类型的参数形如 `func(x int) int`：名字在前、类型在后。
			ps = append(ps, p.name+" "+t)
		}
		res := l.bodyResult
		if res == "" || res == "any" {
			return ""
		}
		if res == "void" {
			return "func(" + strings.Join(ps, ", ") + ")"
		}
		return "func(" + strings.Join(ps, ", ") + ") " + res
	}
	// 形态 2：func 字面量 `func(...) T {...}` / `func(...) {...}`。
	if !toks[from].is("func") {
		return ""
	}
	open, close, ok := funcParamParens(toks, from)
	if !ok || close > to {
		return ""
	}
	var ps []string
	for _, seg := range splitTopLevelSegs(toks, open+1, close) {
		pinfo := parseParamSeg(toks, seg[0], seg[1])
		if pinfo.nameIdx < 0 || pinfo.typeStart < 0 {
			continue
		}
		te := typeRangeEnd(toks, pinfo.typeStart)
		if te > seg[1] {
			te = seg[1]
		}
		if te > pinfo.typeStart {
			// 名字在前、类型在后（Go: func(x int) int）。
			ps = append(ps, toks[pinfo.nameIdx].Text+" "+exprText(toks, pinfo.typeStart, te))
		}
	}
	res := funcLitResultType(toks, from, to)
	if res == "" {
		// 无显式返回类型的 func 字面量：尝试从函数体 return 推断（递归复用）。
		fb := findFuncBodyBrace(toks, close)
		if fb < 0 || fb >= to {
			return ""
		}
		fe := matchDelim(toks, fb, "{", "}")
		if fe <= fb || fe > to {
			return ""
		}
		inner := collectReturnExprs(toks, fb, fe)
		psAsLambda := funcParamsAsLambdaParams(toks, open, close)
		inferred, diag := inferReturnType(toks, inner, psAsLambda, an, b, sigTypes)
		if diag != nil || inferred == "" {
			return ""
		}
		res = inferred
	}
	return "func(" + strings.Join(ps, ", ") + ") " + res
}

// inferReturnType 从所有 return 语句推断统一返回类型。
// 返回值 "" 表示全是裸 return（void）；diag 非 nil 表示有诊断（不一致或推断失败）。
func inferReturnType(toks []Token, rets []returnExprInfo, params []lambdaParam, an *Analysis, b *Bindings, sigTypes map[string]string) (string, *GXDiagnostic) {
	if len(rets) == 0 {
		return "", nil // 无 return → void
	}
	var inferred []string
	hasBare := false
	for _, r := range rets {
		if r.bare {
			hasBare = true
			continue
		}
		if len(r.segs) == 0 {
			continue
		}
		var parts []string
		ok := true
		for _, seg := range r.segs {
			// 表达式本身就是 lambda（箭头或 func 字面量）时，其类型是「函数类型」
			// func(params) result，而不是 body 的结果类型——不能拿 body 的 int
			// 当整个 lambda 的类型，否则会生成 `func f() int { return func() int{...} }`
			// 这种非法 Go。用现有 lambda 推断能力拼出完整函数签名。
			var te string
			if lt := inferLambdaExprType(toks, seg[0], seg[1], params, an, b, sigTypes); lt != "" {
				te = lt
			} else {
				te = inferExprType(toks, seg[0], seg[1], params, sigTypes, b)
			}
			te = strings.TrimSpace(te)
			if te == "" || te == "any" || te == "unknown" {
				ok = false
				break
			}
			parts = append(parts, te)
		}
		if !ok {
			dg := GXDiagnostic{
				Code:    "infer-return-failed",
				Message: fmt.Sprintf("无法推断 return 表达式类型，请显式写出函数返回类型（含本函数内调用其他返回类型未知的函数）"),
			}
			dg.Pos = r.pos
			return "", &dg
		}
		inferred = append(inferred, joinResultParts(parts))
	}
	if hasBare && len(inferred) > 0 {
		dg := GXDiagnostic{
			Code:    "infer-return-mixed",
			Message: "函数同时存在裸 return 和带值 return，无法确定返回类型，请显式写出返回类型",
		}
		return "", &dg
	}
	if len(inferred) == 0 {
		return "", nil // 全裸 return → void
	}
	// 一致性检查：所有 return 推断出的类型文本必须相同。
	first := inferred[0]
	for _, t := range inferred[1:] {
		if t != first {
			dg := GXDiagnostic{
				Code:    "infer-return-mismatch",
				Message: fmt.Sprintf("多个 return 的类型不一致（%s 与 %s），请显式写出返回类型", first, t),
			}
			return "", &dg
		}
	}
	return first, nil
}

// joinResultParts 把多返回值片段合成类型文本：单值直接返回，多值包成 (T1, T2)。
func joinResultParts(parts []string) string {
	if len(parts) == 1 {
		return parts[0]
	}
	return "(" + strings.Join(parts, ", ") + ")"
}

// funcParamsAsLambdaParams 把函数形参转成 lambdaParam，供 inferExprType 使用。
func funcParamsAsLambdaParams(toks []Token, open, close int) []lambdaParam {
	var out []lambdaParam
	for _, seg := range splitTopLevelSegs(toks, open+1, close) {
		ps := parseParamSeg(toks, seg[0], seg[1])
		if ps.nameIdx < 0 || ps.typeStart < 0 {
			continue
		}
		te := typeRangeEnd(toks, ps.typeStart)
		if te > seg[1] {
			te = seg[1]
		}
		if te > ps.typeStart {
			out = append(out, lambdaParam{
				name:     toks[ps.nameIdx].Text,
				typeText: exprText(toks, ps.typeStart, te),
				pos:      toks[ps.nameIdx].Pos,
			})
		}
	}
	return out
}

// backfillResultType 回填两张签名表的返回类型。
func backfillResultType(an *Analysis, b *Bindings, name, typeText string) {
	if an != nil {
		for i := range an.sigs {
			if an.sigs[i].Name == name && len(an.sigs[i].Results) == 0 {
				an.sigs[i].Results = []Type{{Name: typeText}}
			}
		}
	}
	if b != nil && b.funcSigs != nil {
		if sig := b.funcSigs[name]; sig != nil {
			sig.ResultType = typeText
			sig.IsVoid = false
		}
	}
}
