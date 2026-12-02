package compiler

import "strconv"

// typeguard 转换：把 GX 的 `is` 类型守卫转译为 Go 的标准 comma-ok 类型断言。
//
//	// GX 输入                          // 生成的 Go
//	if (x is float64) {           →      if __gx_v_3_5, __gx_ok_3_5 := x.(float64); __gx_ok_3_5 {
//	    fmt.println(x + 1)                  x := __gx_v_3_5
//	}                                        fmt.println(x + 1)
//	                                     }
//
// 职责边界（M2 起）：
//   - 「什么是一个 is 守卫」「守卫目标类型是什么」由 GX 语义层 Analyze 判定，
//     结果存在 Analysis 里；本文件只按 Analysis.GuardAt(pos) 的语义生成代码。
//   - parseTypeGuard 退化为分析层内部的「语法形态识别」，不再被 desugar 直接调用。
//   - 临时变量按 if 位置命名，保证同文件唯一、可复现、无全局状态（并发安全）。
//   - 块首插入 `x := __gx_v` 做 shadow，使 then 分支内 x 具有收窄后的类型。
//   - else 分支：若分析层记录了排除法 shadow（ElseShadowAt），在 else 块首插入
//     `x := x.(<剩余类型>)`，使 x 拥有「联合减去已守卫成员」后的真实类型。
//   - 本阶段应在 runUnion 之后：union 擦除与守卫插入不改变 if / '{' 的原始 Pos，
//     故 GuardAt(pos) / ElseShadowAt(pos) 仍能精确命中（用 Pos 定位，不受下标漂移影响）。
//
// 收窄覆盖面（遗留缺陷修复）：
//   - 复合条件：守卫位于条件首位且后续只有 `&&` 链时支持——
//     `if v is int && len(v) > 0 {` → `if __gx_v, ok := v.(int); ok && len(__gx_v) > 0 {`
//     尾部条件与 then 块内的 recv 读都替换为收窄临时变量。`||` 会破坏收窄语义
//     （守卫为假时另一分支仍可能为真），不支持、保持报错引导拆分。
//   - selector 守卫：`if b.val is int {` —— 断言目标是链表达式；then 块内的
//     `b.val` 读替换为收窄临时变量（写目标 `b.val = ...` 保持原样：字段赋值
//     本身合法，语义是写回字段而非临时变量）。
type typeGuard struct {
	start    int     // if 的下标
	end      int     // 块 '{' 的下标（含）
	recv     string  // 被守卫者文本（selector 链为 "b.val"）
	recvToks []Token // 被守卫者原始 token（单标识符或 selector 链）
	recvPos  Pos
	typeToks []Token // 目标类型 T 的原始 token（保留位置）
	leadToks []Token // 守卫之前的 && 前置条件（nil 表示守卫在条件首位）
	tailToks []Token // 复合条件 `&&` 尾部原始 token（nil 表示简单守卫）
	negated  bool    // `if !(x is T)`：取反守卫，then 块不收窄
}

// parseSelectorChain 从 toks[p] 起解析 ident(.ident)+ selector 链，返回链尾下标。
// 只接受纯链（不含索引/调用）；`is` 或其他 token 终止链。
func parseSelectorChain(toks []Token, p int, limit int) int {
	last := p
	for {
		d := nextSig(toks, last+1)
		if d < 0 || d >= limit || toks[d].Text != "." {
			return last
		}
		f := nextSig(toks, d+1)
		if f < 0 || f >= limit || toks[f].Kind != Ident || isGoKeyword(toks[f].Text) {
			return last
		}
		last = f
	}
}

// parseTypeGuard 判断 toks[i] 是否为一个语法上可转换的 is 守卫。
// 仅做 token 形态识别，不做类型判定；语义由 analysis.go 的 parseGuardAt 补全。
//
// 支持形态：
//   - if x is T { } / if (x is T) { }
//   - if <lead> && x is T { }（守卫前有前置条件；lead 不参与收窄替换）
//   - if !(x is T) { }（取反；then 块不收窄）
//   - if x is T && <tail> { }（尾部条件，tail 内 recv 读替换为收窄临时变量）
//
// 保持不转换（既有约定）：带括号的复合条件 `(x is T && ...)`、`||` 条件、
// 一条 && 链上出现多个 is（引导拆分）。
func parseTypeGuard(toks []Token, i int) (typeGuard, bool) {
	if !toks[i].is("if") {
		return typeGuard{}, false
	}
	p := nextSig(toks, i+1)
	if p < 0 {
		return typeGuard{}, false
	}
	// 带括号形态沿用既有规则：括号内只接受简单守卫，复合条件保持原样。
	if toks[p].Text == "(" {
		return parseParenTypeGuard(toks, i, p)
	}
	// 取反形态 `if !(x is T)`。
	if toks[p].Text == "!" {
		return parseNegatedTypeGuard(toks, i, p)
	}
	return parseBareTypeGuard(toks, i, p)
}

// parseParenTypeGuard 解析 `if (x is T) { }`：括号内只接受简单守卫，
// `x is T && ...` 这类复合条件保持原样不转换（既有行为，见单测）。
func parseParenTypeGuard(toks []Token, ifIdx, open int) (typeGuard, bool) {
	p := nextSig(toks, open+1)
	if p < 0 || toks[p].Kind != Ident || isGoKeyword(toks[p].Text) || toks[p].Text == "_" {
		return typeGuard{}, false
	}
	recvEnd := parseSelectorChain(toks, p, len(toks))
	q := nextSig(toks, recvEnd+1)
	if q < 0 || !toks[q].is("is") {
		return typeGuard{}, false
	}
	ts := nextSig(toks, q+1)
	if ts < 0 {
		return typeGuard{}, false
	}
	te := typeEnd(toks, ts)
	if te <= ts {
		return typeGuard{}, false
	}
	after := nextSig(toks, te)
	if after < 0 || toks[after].Text != ")" {
		return typeGuard{}, false
	}
	brace := nextSig(toks, after+1)
	if brace < 0 || toks[brace].Text != "{" {
		return typeGuard{}, false
	}
	return buildTypeGuard(toks, ifIdx, brace, p, recvEnd, ts, te, nil, nil, false)
}

// parseNegatedTypeGuard 解析 `if !(x is T) { }`。取反后 then 分支内 recv 不是
// T，无法收窄到具体类型，故不做块内 shadow 替换（negated=true）。
func parseNegatedTypeGuard(toks []Token, ifIdx, bang int) (typeGuard, bool) {
	open := nextSig(toks, bang+1)
	if open < 0 || toks[open].Text != "(" {
		return typeGuard{}, false
	}
	p := nextSig(toks, open+1)
	if p < 0 || toks[p].Kind != Ident || isGoKeyword(toks[p].Text) || toks[p].Text == "_" {
		return typeGuard{}, false
	}
	recvEnd := parseSelectorChain(toks, p, len(toks))
	q := nextSig(toks, recvEnd+1)
	if q < 0 || !toks[q].is("is") {
		return typeGuard{}, false
	}
	ts := nextSig(toks, q+1)
	if ts < 0 {
		return typeGuard{}, false
	}
	te := typeEnd(toks, ts)
	if te <= ts {
		return typeGuard{}, false
	}
	closeIdx := nextSig(toks, te)
	if closeIdx < 0 || toks[closeIdx].Text != ")" {
		return typeGuard{}, false
	}
	brace := nextSig(toks, closeIdx+1)
	if brace < 0 || toks[brace].Text != "{" {
		return typeGuard{}, false
	}
	return buildTypeGuard(toks, ifIdx, brace, p, recvEnd, ts, te, nil, nil, true)
}

// parseBareTypeGuard 解析不带括号的守卫，支持前置 && 条件与尾部 && 条件。
func parseBareTypeGuard(toks []Token, ifIdx, p int) (typeGuard, bool) {
	// 扫描顶层定位 is 与最后一个顶层 &&；顶层 || 破坏收窄语义，放弃。
	isIdx, lastAnd := -1, -1
	depth := 0
loop:
	for k := p; k < len(toks); k++ {
		t := toks[k]
		if t.Kind == EOF {
			break loop
		}
		switch t.Text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			if depth == 0 {
				break loop
			}
			depth--
		case "&&":
			if depth == 0 {
				lastAnd = k
			}
		case "||":
			if depth == 0 {
				return typeGuard{}, false
			}
		}
		// is 也可能是普通变量名（Kind 同为 Ident），只有其后紧跟类型起始
		// token 才是守卫关键字：`if is && x is int` 的第一个 is 后是 &&，跳过。
		if t.is("is") && depth == 0 {
			n := nextSig(toks, k+1)
			if n >= 0 && isTypeStartTok(toks[n]) {
				isIdx = k
				break loop
			}
		}
	}
	if isIdx < 0 {
		return typeGuard{}, false
	}
	recvStart := p
	var lead []Token
	if lastAnd >= 0 {
		if lastAnd >= isIdx {
			return typeGuard{}, false
		}
		lead = append([]Token(nil), toks[p:lastAnd]...)
		recvStart = nextSig(toks, lastAnd+1)
		if recvStart < 0 || recvStart >= isIdx {
			return typeGuard{}, false
		}
	}
	if toks[recvStart].Kind != Ident || isGoKeyword(toks[recvStart].Text) || toks[recvStart].Text == "_" {
		return typeGuard{}, false
	}
	recvEnd := parseSelectorChain(toks, recvStart, isIdx)
	if nextSig(toks, recvEnd+1) != isIdx {
		return typeGuard{}, false
	}
	ts := nextSig(toks, isIdx+1)
	if ts < 0 {
		return typeGuard{}, false
	}
	te := typeEnd(toks, ts)
	if te <= ts {
		return typeGuard{}, false
	}
	after := nextSig(toks, te)
	if after < 0 {
		return typeGuard{}, false
	}
	var tail []Token
	var brace int
	if toks[after].Text == "{" {
		brace = after
	} else if toks[after].Text == "&&" {
		tailStart := after
		depth := 0
		brace = -1
		for k := after; k < len(toks); k++ {
			switch toks[k].Text {
			case "(", "[":
				depth++
			case ")", "]":
				depth--
			case "||", "is":
				if depth == 0 {
					return typeGuard{}, false
				}
			case "{":
				if depth == 0 {
					brace = k
				}
			}
			if brace >= 0 {
				break
			}
		}
		if brace < 0 {
			return typeGuard{}, false
		}
		tail = append([]Token(nil), toks[tailStart:brace]...)
	} else {
		return typeGuard{}, false
	}
	return buildTypeGuard(toks, ifIdx, brace, recvStart, recvEnd, ts, te, lead, tail, false)
}

// buildTypeGuard 汇总解析结果，构造 typeGuard。
func buildTypeGuard(toks []Token, ifIdx, brace, recvStart, recvEnd, ts, te int, lead, tail []Token, negated bool) (typeGuard, bool) {
	recvToks := append([]Token(nil), toks[recvStart:recvEnd+1]...)
	recvText := ""
	for k, rt := range recvToks {
		if rt.Kind != Ident {
			continue
		}
		if k > 0 {
			recvText += "."
		}
		recvText += rt.Text
	}
	if recvText == "" {
		return typeGuard{}, false
	}
	return typeGuard{
		start: ifIdx, end: brace,
		recv: recvText, recvToks: recvToks, recvPos: toks[recvStart].Pos,
		typeToks: append([]Token(nil), toks[ts:te]...),
		leadToks: lead, tailToks: tail, negated: negated,
	}, true
}

// transformTypeGuard 消费 Analysis，把每个已识别的 is 守卫改写为 comma-ok 断言。
// 守卫的识别与语义（recv / 目标类型）完全来自 an；本函数只负责生成 token。
func transformTypeGuard(in []Token, an *Analysis) []Token {
	out := make([]Token, 0, len(in))
	// selector 守卫的 then 块内收窄改写规则：区间内的 recv 链读替换为收窄临时
	// 变量（写目标保持原样）。区间到块 '}' 为止，嵌套守卫各自登记、互不干扰。
	type selRewrite struct {
		from, to int
		recv     []Token
		vName    string
	}
	var pending []selRewrite
	expire := func(i int) {
		keep := pending[:0]
		for _, r := range pending {
			if i <= r.to {
				keep = append(keep, r)
			}
		}
		pending = keep
	}
	// matchChainAt 判断 in[i:] 是否恰好以 recv 链开头（忽略空白），返回链尾下标。
	matchChainAt := func(i int, recv []Token) int {
		k := i
		for _, rt := range recv {
			for k < len(in) && in[k].Kind == Space {
				k++
			}
			if k >= len(in) || in[k].Text != rt.Text {
				return -1
			}
			k++
		}
		return k - 1
	}
	for i := 0; i < len(in); i++ {
		expire(i)
		// selector 收窄改写：命中 recv 链且其后不是赋值/自增目标时，替换为临时变量。
		// 只从有效 token 起匹配——从空白 token 起匹配会吞掉链前的排版空格。
		replaced := false
		if in[i].Kind != Space && in[i].Kind != Newline && in[i].Kind != Comment {
			for _, r := range pending {
				if i < r.from {
					continue
				}
				last := matchChainAt(i, r.recv)
				if last < 0 {
					continue
				}
				n := nextSig(in, last+1)
				if n >= 0 && (isAssignOp(in[n].Text) || compoundAssignOps[in[n].Text] ||
					in[n].Text == "++" || in[n].Text == "--") {
					continue // 写目标：字段赋值本身合法，保持原样
				}
				out = append(out, tokIdent(r.vName, in[i].Pos))
				i = last
				replaced = true
				break
			}
		}
		if replaced {
			continue
		}
		// else 块首的排除法 shadow：if x is T {...} else {...} 中，
		// else 内 x 必为「联合减去已守卫成员」的剩余类型，注入
		// `x := x.(<Narrow>);` 让 x 拥有真实类型（而非擦除后的 any）。
		if in[i].Text == "{" {
			if es, ok := an.ElseShadowAt(in[i].Pos); ok {
				p := in[i].Pos
				out = append(out, in[i]) // 先保留原始的 '{'
				out = append(out,
					tokSpace(" ", p),
					tokIdent(es.Recv, es.RecvPos), tokSpace(" ", p), tokOp(":=", p), tokSpace(" ", p),
					tokIdent(es.Recv, es.RecvPos), tokOp(".", p), tokOp("(", p),
				)
				out = append(out, tokTypeText(es.Narrow.String(), p)...)
				out = append(out, tokOp(")", p), tokOp(";", p))
				continue
			}
		}
		if !in[i].is("if") {
			out = append(out, in[i])
			continue
		}
		g, ok := an.GuardAt(in[i].Pos)
		if !ok {
			out = append(out, in[i])
			continue
		}

		p := g.Pos
		suffix := strconv.Itoa(p.Line) + "_" + strconv.Itoa(p.Col)
		vName := "__gx_v_" + suffix
		okName := "__gx_ok_" + suffix

		// comma-ok 的第一个返回值：条件整体（then 块或 && 尾部）用到 recv 才绑定
		// 具名变量，否则用 '_' 丢弃，避免 Go 报「declared and not used」。
		bindName := vName
		if !g.CondUsesRecv || g.Negated {
			bindName = "_"
		}

		// if <bind>, <ok> := <recv链>.(<T>); [lead && ]<cond> [&& tail] {
		out = append(out,
			tokIdent("if", p), tokSpace(" ", p),
			tokIdent(bindName, p), tokOp(",", p), tokSpace(" ", p),
			tokIdent(okName, p), tokSpace(" ", p), tokOp(":=", p), tokSpace(" ", p),
		)
		for _, rt := range g.RecvToks {
			out = append(out, rt)
		}
		out = append(out, tokOp(".", p), tokOp("(", p))
		out = append(out, g.TypeToks...)
		out = append(out, tokOp(")", p), tokOp(";", p), tokSpace(" ", p))
		// 前置 && 条件原样保留：断言尚未建立，lead 里的 recv 仍是擦除后的 any，
		// 不能替换为收窄临时变量（如 `x != nil && x is int` 的 x != nil）。
		if len(g.LeadToks) > 0 {
			lead := g.LeadToks
			// 原条件末尾通常带排版空格，去掉后再拼 ` && `，避免生成双空格。
			for len(lead) > 0 {
				k := lead[len(lead)-1].Kind
				if k == Space || k == Newline {
					lead = lead[:len(lead)-1]
					continue
				}
				break
			}
			out = append(out, lead...)
			out = append(out, tokSpace(" ", p), tokOp("&&", p), tokSpace(" ", p))
		}
		if g.Negated {
			// 取反守卫：断言成功时不进入分支，生成 `; !ok {`，且不做收窄。
			out = append(out, tokOp("!", p), tokIdent(okName, p), tokSpace(" ", p), tokOp("{", p))
		} else if len(g.TailToks) > 0 {
			// 复合条件：`ok && <tail>`，tail 内的 recv 读替换为收窄临时变量。
			out = append(out, tokIdent(okName, p), tokSpace(" ", p))
			out = append(out, rewriteTailRecv(g.TailToks, g.RecvToks, vName)...)
			out = append(out, tokOp("{", p))
		} else {
			out = append(out, tokIdent(okName, p), tokSpace(" ", p), tokOp("{", p))
		}
		if !g.Negated && g.ThenUsesRecv && len(g.RecvToks) == 1 {
			// 单标识符守卫：块首注入 `recv := __gx_v;` shadow。
			out = append(out,
				tokSpace(" ", p),
				tokIdent(g.Recv, g.RecvPos), tokSpace(" ", p), tokOp(":=", p), tokSpace(" ", p),
				tokIdent(vName, p), tokOp(";", p),
			)
		}
		if !g.Negated && g.ThenUsesRecv && len(g.RecvToks) > 1 {
			// selector 守卫：then 块内的 recv 链读改走 pending 规则替换。
			brace := jFromEndPos(in, i, g.EndPos)
			if brace > i {
				if close := matchDelim(in, brace, "{", "}"); close > brace {
					pending = append(pending, selRewrite{from: brace + 1, to: close, recv: g.RecvToks, vName: vName})
				}
			}
		}

		// 跳过原 `if ... {` 区间：用 EndPos 定位块 '{'（不受 runUnion 的下标漂移影响）。
		j := jFromEndPos(in, i, g.EndPos)
		if j > i {
			i = j // 循环末尾 i++ 后从块内第一条继续
		}
	}
	return out
}

// jFromEndPos 在 in 中从 i 向后定位块 '{'（按 EndPos 的行/列匹配）。
func jFromEndPos(in []Token, i int, end Pos) int {
	for j := i + 1; j < len(in); j++ {
		if in[j].Text == "{" && in[j].Pos.Line == end.Line && in[j].Pos.Col == end.Col {
			return j
		}
	}
	return i
}

// rewriteTailRecv 把复合条件尾部 token 里的 recv 链读替换为收窄临时变量。
// 写目标（recv 后跟赋值/自增）不替换——守卫分支内的条件尾不会是写目标，但保守处理。
func rewriteTailRecv(tail []Token, recv []Token, vName string) []Token {
	out := make([]Token, 0, len(tail)+8)
	for i := 0; i < len(tail); i++ {
		// 链匹配（只从有效 token 起，忽略空白；从空白起匹配会吞链前空格）
		if tail[i].Kind == Space || tail[i].Kind == Newline || tail[i].Kind == Comment {
			out = append(out, tail[i])
			continue
		}
		k := i
		matched := true
		for _, rt := range recv {
			for k < len(tail) && tail[k].Kind == Space {
				k++
			}
			if k >= len(tail) || tail[k].Text != rt.Text {
				matched = false
				break
			}
			k++
		}
		if matched && len(recv) > 0 {
			n := k
			for n < len(tail) && tail[n].Kind == Space {
				n++
			}
			if n >= len(tail) || !(isAssignOp(tail[n].Text) || compoundAssignOps[tail[n].Text] ||
				tail[n].Text == "++" || tail[n].Text == "--") {
				out = append(out, tokIdent(vName, tail[i].Pos))
				i = k - 1
				continue
			}
		}
		out = append(out, tail[i])
	}
	return out
}
