package syntaxapi

// styledeps.go — styleobj.go 所需的轻量 token 工具（删 syntax 阶段 E-4）。
// 这些是 LowerStyleObj(空 ctx) 路径实际用到的最小实现：
//   - lexExprScene 在空 ctx 下所有 sig 改写分支不执行，退化为纯 token 化；
//   - exprText 拼接 token 文本（去 trivia）；
//   - splitTopLevelSegs / nextSigIn / isObjectLitText 为纯 token 工具。
// 由对拍测试锁定与 syntax 版在 LowerStyleObj 场景下的输出一致。

import "strings"

// lexExprScene 精简版：LowerStyleObj 传空 ctx，sig 改写分支恒不执行，
// 等价于 New(expr).AllTokens() 去掉 EOF（内部空白 token 保留，对齐 syntax 版表达式值）。
func lexExprScene(expr string, base Pos, ctx *styleCtx) []Token {
	toks := New(expr).AllTokens()
	if len(toks) > 0 && toks[len(toks)-1].Kind == EOF {
		toks = toks[:len(toks)-1]
	}
	return toks
}

func isObjectLitText(s string) bool {
	t := strings.TrimSpace(s)
	return len(t) >= 2 && t[0] == '{' && t[len(t)-1] == '}'
}

// exprText 把 [start,end) token 拼成文本并 TrimSpace（对齐 syntax.exprText）。
func exprText(toks []Token, start, end int) string {
	var b []byte
	for i := start; i < end && i < len(toks); i++ {
		b = append(b, toks[i].Text...)
	}
	return strings.TrimSpace(string(b))
}

// nextSigIn 返回 [start,limit) 内第一个非空白/注释 token 下标，无则 -1。
func nextSigIn(toks []Token, start, limit int) int {
	for i := start; i < limit && i < len(toks); i++ {
		k := toks[i].Kind
		if k == Space || k == Newline || k == Comment {
			continue
		}
		return i
	}
	return -1
}

// splitTopLevelSegs 按顶层逗号/换行把 [start,limit) 切成若干 [lo,hi) 段。
func splitTopLevelSegs(toks []Token, start, limit int) [][2]int {
	var segs [][2]int
	depth := 0
	segStart := start
	for i := start; i < limit && i < len(toks); i++ {
		t := toks[i]
		switch t.Text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			if depth > 0 {
				depth--
			}
		}
		if depth == 0 && (t.Text == "," || t.Kind == Newline) {
			segs = append(segs, [2]int{segStart, i})
			segStart = i + 1
		}
	}
	if segStart < limit {
		segs = append(segs, [2]int{segStart, limit})
	}
	return segs
}
