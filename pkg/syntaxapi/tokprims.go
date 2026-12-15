package syntaxapi

// tokprims.go —— token 底层原语权威。
//
// Compiler 与 SyntaxAPI 各自维护 token 扫描/转换能力时，曾独立实现过若干完全等价的
// 纯判定/配对原语。这里把它们收敛为单一权威，避免"多套底层基础设施"长期导致规则分叉。
// 依赖方向：Compiler → SyntaxAPI（既有方向），故 Compiler 侧委托本文件，不引入新方向。
//
// 刻意【不】统一"深度步进"规则：
//   - compiler.topLevelDepthStep 无条件 ±1（允许深度变负）；
//   - syntaxapi.splitTopLevelSegs 的闭括号带 `if depth > 0` 守卫（不允许负深度）。
// 二者调用方语义不同（顶层 token 定位 vs 分段切分），属真实语义分叉；强行合并会改变
// 行为，故各自保留。

// IsTrivia 判定 token 是否为可忽略的 trivia（空白 / 换行 / 注释）。
// 这是 trivia 规则的唯一权威：Compiler.isTrivia 与 SyntaxAPI 内部的 nextSig 扫描共用。
// 注意：不含 EOF——需要把 EOF 一并跳过的调用方（如 styleobj 的值扫描）自行叠加 EOF 判定，
// 不要修改本函数，否则会改变 Compiler 侧 80 处调用的既有语义。
func IsTrivia(t Token) bool {
	return t.Kind == Space || t.Kind == Newline || t.Kind == Comment
}

// MatchDelim 在 toks 上从 open 处找左括号 l 的配对右括号 r 下标（考虑嵌套），
// 无配对返回 -1。这是"找匹配括号"的单一权威纯函数实现：
// Compiler.matchDelim（叠加缓存层）与 SyntaxAPI expMatchDelim 共用。
//
// 输入契约（导出 API 必须明确）：
//   - open 指向的第一个 token 应当就是左括号 l；若不是，计数从 0 起仍可工作，但语义由调用方保证。
//   - l 与 r 必须是【同类型】且【不同文本】的一对分隔符（"("/")"、"["/"]"、"{"、"}"）。
//     若 l==r，正负抵消逻辑会提前归零，结果不符合预期——调用方不得传入相同文本。
//   - 本函数只对【单一类型】括号做深度计数（d++ / d--），不做完整括号栈校验：
//     它不检查与其他类型括号的交叉嵌套（如 "([)]"），也不报告语法错误。
//     需要完整括号语法校验时请用 go/parser 或专门的括号栈实现。
//   - 右括号在 d==0 处出现（open 之前无对应左括号）时不会误命中：d 变负后只有再次
//     累加到 0 才返回，故对合法输入安全；畸形输入的行为不属于本函数契约。
func MatchDelim(toks []Token, open int, l, r string) int {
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
	return -1
}
