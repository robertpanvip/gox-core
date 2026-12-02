package compiler

// question.go — 错误传播运算符 `f()?`
//
// GX 写法（只作用于返回 (T, error) 的函数调用）：
//
//	data := fetch(url)?   // fetch 返回 (T, error)
//
// desugar 成 Go：
//
//	data, __gx_err_0 := fetch(url)
//	if __gx_err_0 != nil {
//		return "", __gx_err_0   // 零值按【当前函数】返回签名生成
//	}
//
// 约束（设计定稿）：
//   - `?` 只能跟在函数调用 f(args)? 后；对变量 x? 报错——Go 没有一等元组类型，
//     (T,error) 只在函数返回位置成对存在。
//   - 只消费二元元组 (T, error)：成功取 T，失败 return 当前函数零值 + err。
//   - 当前函数最后一个返回值必须是 error，否则无法传播。
//   - `?` 独占给错误传播；GX 不做三元 ?:，入口处的三元检查改由本层统一诊断。
//   - 外部函数/方法/闭包签名查不到时宽松 desugar，由 buildcheck 兜底合法性。
//   - 纯编译期 desugar，零运行时依赖。

import (
	"fmt"
	"strings"
)

// questionSite 是一处 f()? 的位置信息，下标均基于 desugar 前的 token 流。
type questionSite struct {
	qmark    int    // ? 的下标
	exprFrom int    // 调用表达式起点（含接收者链 a.b()）
	callOpen int    // 调用 '(' 的下标
	callEnd  int    // 调用表达式终点（开区间），即 ? 之前
	stmtFrom int    // 语句替换起点
	stmtTo   int    // 语句替换终点（开区间）
	lhsFrom  int    // 赋值左值起点；-1 表示语句形式（丢弃值）
	lhsTo    int    // 赋值左值终点（开区间）
	assignOp string // ":=" / "=" / ""（语句形式用 _, err := call）
	pos      Pos
}

func qErr(t Token, msg string) error {
	return fmt.Errorf("%d:%d: %s", t.Pos.Line, t.Pos.Col, msg)
}

// questionCalleeShape 是被调函数的返回形态。
type questionCalleeShape int

const (
	qUnknown     questionCalleeShape = iota // 签名查不到（外部函数/方法/闭包）：宽松放行
	qTuple                                  // 二元元组 (T, error)
	qSingleError                            // 单 error 返回
	qVoid                                   // 无返回值
)

// questionCallee 从调用区间 [from,to) 提取被调函数名（最后一段标识符，跳过参数）。
// 对 a.b() 取 b；对 f() 取 f；复杂表达式返回 ""（→ qUnknown）。
func questionCallee(toks []Token, from, to int) string {
	name := ""
	for i := from; i < to; i++ {
		t := toks[i]
		if t.Kind == Ident && !isGoKeyword(t.Text) {
			name = t.Text // 取调用括号内之前的最后一个标识符
		}
		if t.Text == "(" {
			break // 进入参数列表，停止
		}
	}
	return name
}

// shapeOfCallee 用 Bindings 查被调函数签名，判定返回形态。
func shapeOfCallee(b *Bindings, callee string) questionCalleeShape {
	if b == nil || callee == "" {
		return qUnknown
	}
	if isVoid, ok := b.FuncIsVoid(callee); ok && isVoid {
		return qVoid
	}
	res := b.FuncResult(callee)
	if res == "" {
		return qUnknown // 查不到
	}
	if strings.HasPrefix(strings.TrimSpace(res), "(") {
		return qTuple // "(T, error)"
	}
	if res == "error" {
		return qSingleError
	}
	// 有返回但不是 error 元组（如 (, ) 之外的单值 T）：? 无 error 可取。
	// 归为 qUnknown 让 buildcheck 兜底（会生成取错失败的类型错误）。
	return qUnknown
}

// detectQuestionSites 扫描 token 流里的后缀 `?`。
// 只识别「前面是调用闭括号 )」的 `?`；其余形态（三元 a ? b : c、变量 x?、
// 裸 `?`）一律报错，因为 GX 不支持三元且 ? 语义单一。
func detectQuestionSites(toks []Token) ([]questionSite, error) {
	var out []questionSite
	for i := 0; i < len(toks); i++ {
		if toks[i].Kind != Operator || toks[i].Text != "?" {
			continue
		}
		q := i

		// 语句起点：从 ? 往前找语句边界，取其后首个有效 token。
		stmtFrom := q
		for stmtFrom > 0 {
			t := toks[stmtFrom-1]
			if t.Kind == Newline || t.Text == ";" || t.Text == "{" || t.Text == "}" {
				break
			}
			stmtFrom--
		}
		s := nextSig(toks, stmtFrom)
		if s < 0 || s > q {
			return nil, qErr(toks[q], "孤立的 ?")
		}
		stmtFrom = s

		// return f()? / if f()? 等控制流里用 ? 暂不支持（return 语义会变）。
		if toks[stmtFrom].Kind == Ident && isGoKeyword(toks[stmtFrom].Text) {
			return nil, qErr(toks[q], "? 暂不支持直接用在 "+toks[stmtFrom].Text+" 语句中；请先拆成 x := f()?")
		}

		// 找赋值符号（语句内顶层 := / =）。
		lhsFrom, lhsTo, assignOp, assignIdx := -1, -1, "", -1
		depth := 0
		for j := stmtFrom; j < q; j++ {
			switch toks[j].Text {
			case "(", "[", "{":
				depth++
			case ")", "]", "}":
				depth--
			case ":=", "=":
				if depth == 0 && toks[j].Kind == Operator {
					assignIdx, assignOp = j, toks[j].Text
				}
			}
		}
		if assignIdx >= 0 {
			lhsFrom, lhsTo = stmtFrom, assignIdx
		}

		// 调用表达式起点。
		exprFrom := stmtFrom
		if assignIdx >= 0 {
			exprFrom = nextSig(toks, assignIdx+1)
		}
		if exprFrom < 0 || exprFrom > q {
			return nil, qErr(toks[q], "? 前缺少函数调用")
		}

		// ? 前一个有效 token 必须是调用闭括号 ')'。
		p := prevSig(toks, q-1)
		if p < exprFrom || toks[p].Text != ")" {
			return nil, qErr(toks[q], "? 只能跟在函数调用 f(args) 后；GX 不支持三元 ?:，也不支持对变量用 ?")
		}
		callOpen := matchDelimBack(toks, p, ")")
		if callOpen < exprFrom {
			return nil, qErr(toks[q], "? 前的调用括号不匹配")
		}
		exprFrom = questionExprStart(toks, callOpen, exprFrom)

		// 语句终点：从 ? 往后找语句边界（不含边界 token）。
		stmtTo := q + 1
		for stmtTo < len(toks) {
			t := toks[stmtTo]
			if t.Kind == Newline || t.Text == ";" || t.Text == "}" {
				break
			}
			stmtTo++
		}

		// 形态校验：`?` 必须是语句里最后一个有效 token，且一条语句只能有一个 `?`。
		// desugar 是语句级的（整段 [stmtFrom,stmtTo) 替换为"取错+if return"），
		// 若 `?` 后还有有效 token（use(a()?)、a()? + b()?），错切会生成非法 Go。
		// 这类表达式形态不做半吊子 desugar，直接报清晰诊断引导拆成临时变量。
		if tail := nextSig(toks, q+1); tail >= 0 && tail < stmtTo {
			return nil, qErr(toks[q], "? 必须是语句的最后一个有效 token；表达式中的 ?（如 use(f()?) 或 f()? + g()?）请先拆成临时变量，如 v := f()?")
		}
		// 语句内（? 之前）若已存在另一个 `?`，同样拒绝。
		for j := stmtFrom; j < q; j++ {
			if toks[j].Kind == Operator && toks[j].Text == "?" {
				return nil, qErr(toks[q], "一条语句只能有一个 ?；请先拆成多个临时变量")
			}
		}

		out = append(out, questionSite{
			qmark: q, exprFrom: exprFrom, callOpen: callOpen, callEnd: q,
			stmtFrom: stmtFrom, stmtTo: stmtTo,
			lhsFrom: lhsFrom, lhsTo: lhsTo, assignOp: assignOp, pos: toks[q].Pos,
		})
	}
	return out, nil
}

// questionExprStart 从调用开括号往前扩展出完整调用链起点（a.b().c → a）。
// floor 限制下限，避免吃掉赋值左值或控制关键字。
func questionExprStart(toks []Token, open, floor int) int {
	start := open
	for j := open - 1; j >= floor; j-- {
		t := toks[j]
		if t.Kind == Space || t.Kind == Newline || t.Kind == Comment {
			continue
		}
		if (t.Kind == Ident && !isGoKeyword(t.Text)) || t.Text == ")" || t.Text == "]" || t.Text == "." || t.Text == "(" {
			start = j
			continue
		}
		break
	}
	return start
}

// transformQuestion 把所有 f()? desugar 成 comma-ok 取错 + 提前 return。
// 依赖 Analysis 定位当前函数返回签名、Bindings 判定被调函数是二元元组还是单 error；
// 必须在 Analyze 之后、token 流下标未漂移时调用。
func transformQuestion(in []Token, an *Analysis, b *Bindings) ([]Token, error) {
	sites, err := detectQuestionSites(in)
	if err != nil {
		return nil, err
	}
	if len(sites) == 0 {
		return in, nil
	}

	out := append([]Token(nil), in...)
	// 从后往前替换，避免下标漂移。
	for k := len(sites) - 1; k >= 0; k-- {
		s := sites[k]

		// 当前函数签名：最后一个返回值必须是 error。
		sig, ok := an.FuncSigAtTok(s.qmark)
		if !ok || len(sig.Results) == 0 {
			return nil, qErr(in[s.qmark], "当前函数无返回值，无法用 ? 传播 error")
		}
		last := sig.Results[len(sig.Results)-1].String()
		if last != "error" {
			return nil, qErr(in[s.qmark], fmt.Sprintf("当前函数最后一个返回值必须是 error，实际是 %s", last))
		}

		// 被调函数形态：二元元组 (T, error) / 单 error / void / 未知（外部）。
		callee := questionCallee(in, s.exprFrom, s.callEnd)
		shape := shapeOfCallee(b, callee)

		// 赋值形式必须有 T 可取：单 error / void 报错。
		if s.assignOp != "" && shape != qTuple && shape != qUnknown {
			if shape == qVoid {
				return nil, qErr(in[s.qmark], fmt.Sprintf("%s 无返回值，不能用 x := %s()? 取数据", callee, callee))
			}
			return nil, qErr(in[s.qmark], fmt.Sprintf("%s 只返回 error，没有数据可取；请用语句形式 %s()?", callee, callee))
		}
		// void 无论哪种形式都报错。
		if shape == qVoid {
			return nil, qErr(in[s.qmark], fmt.Sprintf("%s 无返回值，不能用 ?", callee))
		}
		// 语句形式 + 签名未知（外部函数/方法）：无法判定是单 error 还是二元元组，
		// 生成 `_, e :=` 或 `e :=` 二选一都可能 assignment mismatch。报错并给出明确指引。
		if s.assignOp == "" && shape == qUnknown {
			return nil, qErr(in[s.qmark], fmt.Sprintf(
				"无法判定 %s 的返回形态（外部函数/方法），不能确定该用哪种取错方式；请改用显式 if err := %s(...); err != nil",
				callee, callee))
		}

		errVar := fmt.Sprintf("__gx_err_%d", s.qmark)
		p := s.pos
		var gen []Token

		// ① 调用 + 取错。
		// 二元元组/未知 → data, e := call（赋值）或 _, e := call（语句）。
		// 单 error → e := call（仅语句形式，赋值形式上面已拦）。
		if s.assignOp != "" {
			gen = append(gen, in[s.lhsFrom:s.lhsTo]...)
			gen = append(gen, tokOp(",", p), tokSpace(" ", p), tokIdent(errVar, p),
				tokSpace(" ", p), tokOp(s.assignOp, p), tokSpace(" ", p))
		} else if shape == qSingleError {
			gen = append(gen, tokIdent(errVar, p), tokSpace(" ", p), tokOp(":=", p), tokSpace(" ", p))
		} else {
			gen = append(gen, tokIdent("_", p), tokOp(",", p), tokSpace(" ", p), tokIdent(errVar, p),
				tokSpace(" ", p), tokOp(":=", p), tokSpace(" ", p))
		}
		gen = append(gen, in[s.exprFrom:s.callEnd]...)
		gen = append(gen, tokNewline(p))

		// ② if 块头。
		gen = append(gen, tokIdent("if", p), tokSpace(" ", p), tokIdent(errVar, p),
			tokSpace(" ", p), tokOp("!=", p), tokSpace(" ", p), tokIdent("nil", p),
			tokSpace(" ", p), tokOp("{", p), tokNewline(p))

		// ③ return 参数：各非 error 返回位的零值 + errVar。
		var decls []Token
		var retArgs []Token
		for r := 0; r < len(sig.Results)-1; r++ {
			z, d := questionZero(sig.Results[r].String(), p, s.qmark)
			decls = append(decls, d...)
			if len(retArgs) > 0 {
				retArgs = append(retArgs, tokOp(",", p), tokSpace(" ", p))
			}
			retArgs = append(retArgs, z...)
		}
		if len(retArgs) > 0 {
			retArgs = append(retArgs, tokOp(",", p), tokSpace(" ", p))
		}
		retArgs = append(retArgs, tokIdent(errVar, p))

		gen = append(gen, decls...)
		gen = append(gen, tokSpace("    ", p), tokIdent("return", p), tokSpace(" ", p))
		gen = append(gen, retArgs...)
		gen = append(gen, tokNewline(p), tokOp("}", p), tokNewline(p))

		out = append(out[:s.stmtFrom], append(gen, out[s.stmtTo:]...)...)
	}
	return out, nil
}

// questionZero 生成一个类型在 return 里用的零值 token。
// 基础类型用字面量；复杂类型（struct/命名类型）降级为 var 声明 + 变量名。
func questionZero(typ string, p Pos, seq int) (value, decl []Token) {
	switch typ {
	case "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64",
		"uintptr", "byte", "rune", "float32", "float64", "complex64", "complex128":
		return []Token{{Kind: Number, Text: "0", Pos: p, IsGen: true}}, nil
	case "string":
		return []Token{tokString(`""`, p)}, nil
	case "bool":
		return []Token{tokIdent("false", p)}, nil
	case "error":
		return []Token{tokIdent("nil", p)}, nil
	}
	t := strings.TrimSpace(typ)
	if strings.HasPrefix(t, "*") || strings.HasPrefix(t, "[]") || strings.HasPrefix(t, "map[") ||
		strings.HasPrefix(t, "chan ") || strings.HasPrefix(t, "func(") || t == "any" || t == "interface{}" {
		return []Token{tokIdent("nil", p)}, nil
	}
	// 复杂/未知类型：var z T 拿到零值，安全兜底。
	z := fmt.Sprintf("__gx_z_%d", seq)
	decl = []Token{
		tokSpace("    ", p), tokIdent("var", p), tokSpace(" ", p), tokIdent(z, p),
		tokSpace(" ", p), tokIdent(t, p), tokNewline(p),
	}
	return []Token{tokIdent(z, p)}, decl
}
