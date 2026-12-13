// diagnose_tree.go —— 建树期就地捕获的形态诊断（只读旁挂）与收集器。
//
// 用户口径：诊断码就是规格，在 AST 层基于码的语义独立、简洁地实现；不照搬
// compiler 的 token 流判定骨架（大表 / 编辑距离 / 括号匹配辅助等），消息文本
// 用 AST 层自己的简短描述，只保证「诊断码 + 触发场景」与 compiler 对齐。
//
// 判定在建树期完成、旁挂到 JsxNode.Issues（只读，不进 Children/打印）；Diagnose
// 只做收集 + 补 NJsx token 坐标（JSX 块内无独立 Pos）。
package frontast

import "strings"

// attrIssues 对一个 JSX 属性就地判定（对齐 compiler 的属性形态诊断码）。
func attrIssues(name, value string, kind JsxAttrKind) []DiagSeed {
	var out []DiagSeed
	// attr-unknown：冒号前缀（框架语法残留）或 onXxx 的轻微拼写错误。
	if msg := suspiciousAttrName(name); msg != "" {
		out = append(out, DiagSeed{Code: "attr-unknown", Message: msg})
	}
	// attr-unsupported：class 传对象字面量、双引号串含 ${...}。
	// style 对象的字段合法性归 style-* 诊断处理，这里不报以免合法 style 误伤。
	if kind == JsxAttrExpr && name == "class" && strings.HasPrefix(strings.TrimSpace(value), "{") {
		out = append(out, DiagSeed{Code: "attr-unsupported", Message: "class 不支持对象字面量"})
	}
	if kind == JsxAttrString && strings.Contains(value, "${") {
		out = append(out, DiagSeed{Code: "attr-unsupported", Message: "双引号属性不支持 ${...} 插值"})
	}
	// event-handler-signature：内联 handler 首参类型明显不是 EventContext。
	if strings.HasPrefix(name, "on") && len(name) > 2 {
		if bad := badHandlerParam(value); bad != "" {
			out = append(out, DiagSeed{Code: "event-handler-signature", Message: "事件 " + name + " 的参数类型 " + bad + " 不受支持"})
		}
	}
	return out
}

// jsxBlockCommentIssue 是 JSX 块注释诊断（compiler 同码，消息简化）。
func jsxBlockCommentIssue() DiagSeed {
	return DiagSeed{Code: "jsx-block-comment", Message: "JSX 不支持 {/* ... */} 块注释，请用 // 行注释"}
}

// jsxControlStmtIssue 判定文本子节点是否为 Go 控制语句（for/switch 后跟空白）。
func jsxControlStmtIssue(text string) DiagSeed {
	t := strings.TrimSpace(text)
	for _, kw := range []string{"for", "switch"} {
		if strings.HasPrefix(t, kw) && len(t) > len(kw) {
			c := t[len(kw)]
			if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
				return DiagSeed{Code: "jsx-control-statement", Message: "JSX 内不支持 Go 控制语句，请用 <For> 或 if 指令"}
			}
		}
	}
	return DiagSeed{}
}

// --- AST 原生判定小函数（不照搬 compiler 骨架） ---

// suspiciousAttrName：冒号前缀直接判为可疑；onXxx 只对几个最常见的拼写变体
// 给出提示（不做编辑距离全表），保证典型拼错场景命中即可。
func suspiciousAttrName(name string) string {
	if strings.Contains(name, ":") {
		return "不支持 " + name + " 这类冒号前缀属性"
	}
	if !strings.HasPrefix(name, "on") || len(name) <= 2 {
		return ""
	}
	eve := strings.ToLower(name[2:])
	common := []string{"click", "change", "input", "submit", "focus", "blur", "keyup", "keydown", "mouseenter", "mouseleave", "scroll"}
	for _, std := range common {
		if eve == std {
			return "" // 合法事件名，不报
		}
		if tinyEditDistance(eve, std) == 1 {
			return "事件名 " + name + " 疑似拼写错误（应为 on" + std + "）"
		}
	}
	return ""
}

// tinyEditDistance 是受限编辑距离（超过 1 返回 2），仅用于拼写提示。
func tinyEditDistance(a, b string) int {
	if a == b {
		return 0
	}
	if len(a) > len(b)+1 || len(b) > len(a)+1 {
		return 2
	}
	i, j, diff := 0, 0, 0
	for i < len(a) && j < len(b) {
		if a[i] == b[j] {
			i++
			j++
			continue
		}
		diff++
		if diff > 1 {
			return 2
		}
		if len(a) > len(b) {
			i++
		} else if len(a) < len(b) {
			j++
		} else {
			i++
			j++
		}
	}
	if i < len(a) || j < len(b) {
		diff++
	}
	return diff
}

// badHandlerParam：内联 func/箭头 handler 的首参类型若明确不是 EventContext，
// 返回该类型文本；静态无法判断（具名函数 / 无参）返回空。
func badHandlerParam(expr string) string {
	s := strings.TrimSpace(expr)
	if s == "" || strings.HasPrefix(s, "scene.Handler(") {
		return ""
	}
	// 只认内联形态：func(...) 或 (...) => / x =>；具名函数跳过。
	isFunc := strings.HasPrefix(s, "func")
	hasArrow := strings.Contains(s, "=>")
	if !isFunc && !hasArrow {
		return ""
	}
	open := strings.IndexByte(s, '(')
	if open < 0 {
		return "" // 形如 x => 只有名字，静态无法判断
	}
	close := strings.IndexByte(s[open+1:], ')')
	if close < 0 {
		return ""
	}
	params := strings.TrimSpace(s[open+1 : open+1+close])
	if params == "" {
		return ""
	}
	first := params
	if c := strings.IndexByte(params, ','); c >= 0 {
		first = params[:c]
	}
	fields := strings.Fields(first)
	if len(fields) < 2 {
		return "" // 只有参数名
	}
	typ := fields[len(fields)-1]
	if typ == "scene.EventContext" || typ == "EventContext" {
		return ""
	}
	return typ
}

// collectTreeIssues 递归遍历 JsxInfo 旁挂树，把建树期捕获的 Issues 收集为 Diag，
// 坐标统一补 owner（NJsx token）位置——JSX 块内无独立 Pos，与既有口径一致。
func collectTreeIssues(owner *Node, info JsxNodeI, out *[]Diag) {
	if info == nil {
		return
	}
	base := info.ElemBase()
	if base != nil {
		for _, seed := range base.Issues {
			*out = append(*out, Diag{Code: seed.Code, Message: seed.Message, Pos: owner.Tok.Pos})
		}
	}
	for _, c := range info.ElemChildren() {
		switch c.Kind {
		case JsxChildElement:
			if c.Node != nil {
				collectTreeIssues(owner, c.Node, out)
			}
		case JsxChildCond:
			if c.Cond != nil {
				for _, br := range c.Cond.Branches {
					for _, cc := range br.Children {
						if cc.Kind == JsxChildElement && cc.Node != nil {
							collectTreeIssues(owner, cc.Node, out)
						}
					}
				}
			}
		}
	}
}

// returnIssues 在建树期对一个 return 语句判定 B9 形态诊断：
//   - 两个及以上相邻 JSX 根 → jsx-multi-root
//   - return 后直接跟 if 块 → jsx-return-if
func returnIssues(n *Node) []DiagSeed {
	var out []DiagSeed
	jsxCount := 0
	firstSig := "" // return 关键字之后的第一个显著 token 文本
	for i, c := range n.Children {
		if isTriviaNode(c) || (i == 0 && c.Kind == NKeyword && c.Text() == "return") {
			continue
		}
		if firstSig == "" {
			firstSig = c.Text()
		}
		if c.Kind == NJsx {
			jsxCount++
		}
	}
	if jsxCount >= 2 {
		out = append(out, DiagSeed{Code: "jsx-multi-root", Message: "组件 return 只能有一个根 JSX，请用 <div> 包裹"})
	}
	// return 后直接跟 if（token 形态，compiler B9 同口径）。
	if firstSig == "if" {
		out = append(out, DiagSeed{Code: "jsx-return-if", Message: "return 后不能直接跟 if 块，请用条件表达式或包一层组件"})
	}
	return out
}

// isTriviaNode 报告节点是否为 trivia（空白/换行/注释），用于跳过来找显著 token。
func isTriviaNode(n *Node) bool {
	return n.Kind == NTrivia
}
