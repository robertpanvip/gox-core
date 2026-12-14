// diagnose_more.go —— 补齐 compiler 的 sig 安全诊断 / 词法诊断 / is 守卫诊断 / 闸门。
//
// 全部只读：Diagnose 不改树、不碰生成产物。诊断码与消息与 compiler 逐字对齐：
//   - unterminated-comment / unterminated-string（scanUnterminated）
//   - no-raw-signal-api（checkNoRawSignalAPI，compiler 原为硬错误，此处诊断化）
//   - no-explicit-sig-call（checkNoExplicitSigCall，同上）
//   - signal-cross-thread（checkCrossThreadSigWrite）
//   - field-method-call-ambiguity（checkFieldMethodNameCollision）
//   - stranded-is（checkStrandedIs，compiler 原为硬错误）
package compiler

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// collectMoreDiags 追加 compiler 侧其余诊断（在 Diagnose 主 walk 后调用）。
func collectMoreDiags(root *Node, r *Resolver, out *[]Diag) {
	if root == nil {
		return
	}
	collectUnterminated(root, out)
	collectRawSignalAPI(root, r, out)
	collectExplicitSigCall(root, r, out)
	collectCrossThreadSigWrite(root, r, out)
	collectFieldMethodCollision(root, r, out)
	collectStrandedIs(root, out)
	collectSignalDeepWrite(root, r, out)
}

// ---------------------------------------------------------------------------
// #2 scanUnterminated：未闭合注释 / 字符串（对齐 syntax.lexer.go）
// ---------------------------------------------------------------------------

func collectUnterminated(root *Node, out *[]Diag) {
	walk(root, func(n *Node) bool {
		if len(n.Children) > 0 {
			return true
		}
		t := n.Tok
		switch t.Kind {
		case syntaxapi.Comment:
			if strings.HasPrefix(t.Text, "/*") && !strings.HasSuffix(strings.TrimSpace(t.Text), "*/") {
				*out = append(*out, Diag{
					Code:    "unterminated-comment",
					Message: "块注释 /* 未闭合，已到文件结尾",
					Pos:     t.Pos,
				})
			}
		case syntaxapi.String:
			s := t.Text
			if strings.HasPrefix(s, "`") {
				if !strings.HasSuffix(s, "`") {
					*out = append(*out, Diag{
						Code:    "unterminated-string",
						Message: "原始字符串字面量未闭合，已到文件结尾",
						Pos:     t.Pos,
					})
				}
			} else if strings.HasPrefix(s, "\"") && !strings.HasSuffix(strings.TrimRight(s, "\n\r"), "\"") {
				*out = append(*out, Diag{
					Code:    "unterminated-string",
					Message: "字符串字面量未闭合（到行尾或文件结尾）",
					Pos:     t.Pos,
				})
			}
		}
		return true
	})
}

// ---------------------------------------------------------------------------
// #15 checkNoRawSignalAPI：禁手写 Signal.New / Computed 等底层 API
// ---------------------------------------------------------------------------

// signalTypeWhitelist 是 signal 包里可作为类型引用（非调用）的导出名白名单。
var signalTypeWhitelist = map[string]bool{
	"Signal": true, "Owner": true, "Vec": true, "Computation": true,
	"Runtime": true, "TaskPoster": true, "GlobalLease": true,
}

func collectRawSignalAPI(root *Node, r *Resolver, out *[]Diag) {
	pkgAlias := signalPkgAlias(root)
	walk(root, func(n *Node) bool {
		if n.Kind != NSelector {
			return true
		}
		// selector 的 base 必须是 signal 包别名（标识符），右侧是被调用的成员。
		if len(n.Children) < 3 {
			return true
		}
		base := n.Children[0]
		if base.Kind != NIdent {
			return true
		}
		if base.Name != pkgAlias && base.Name != "Signal" {
			return true
		}
		// 右侧成员名（最后一个 Ident 子节点）。
		member := ""
		for _, c := range n.Children {
			if c.Kind == NIdent && c.From != base.From {
				member = c.Name
			}
		}
		if member == "" {
			return true
		}
		// 对齐 syntax.checkNoRawSignalAPI：只拦首字母大写的底层构造器/函数
		// （Signal.New/Computed/Effect/...）。小写成员（computed/effect/createRoot
		// 等）是 GX 官方语法糖，必须放行——否则合法的 `Signal.computed(() => ...)`
		// 会被误报（报错信息自相矛盾：一边拦一边建议用同一个 API）。
		r1, _ := utf8.DecodeRuneInString(member)
		if !unicode.IsUpper(r1) {
			return true
		}
		// 类型名位置放行：Signal.Signal[T]/Signal.Owner 是类型而非构造器。
		// 调用形态（selector 作为 NCall 的 callee）才需拦截；非调用一律放行。
		if signalTypeWhitelist[member] && !(n.Parent != nil && n.Parent.Kind == NCall) {
			return true
		}
		// 是否是调用形态：selector 作为 NCall 的 callee。
		if n.Parent == nil || n.Parent.Kind != NCall {
			return true
		}
		prefix := base.Name
		*out = append(*out, Diag{
			Code: "no-raw-signal-api",
			Message: "不允许直接调用底层 API " + prefix + "." + member +
				"；源信号请用 `sig n = v`，派生用 `" + prefix + ".computed(() => expr)`，副作用用 `" + prefix + ".effect(() => {...})`",
			Pos: n.Tok.Pos,
		})
		return true
	})
}

// signalPkgAlias 返回源码里 runtime/signal 包的别名（无则 "Signal"）。
func signalPkgAlias(root *Node) string {
	if a := collectSignalAlias(root); a != "" {
		return a
	}
	return "Signal"
}

// ---------------------------------------------------------------------------
// #16 checkNoExplicitSigCall：禁显式 sig 调用 count()
// ---------------------------------------------------------------------------

func collectExplicitSigCall(root *Node, r *Resolver, out *[]Diag) {
	if r == nil {
		return
	}
	walk(root, func(n *Node) bool {
		if n.Kind != NCall {
			return true
		}
		v, _ := n.View.(*CallView)
		if v == nil || v.Callee == nil {
			return true
		}
		// 裸标识符调用且该标识符 Bind 指向 sig。
		if v.Callee.Kind == NIdent {
			bd := v.Callee.Bind
			if bd != nil && bd.IsSig() && !r.IsDeclName(v.Callee) {
				name := v.Callee.Name
				*out = append(*out, Diag{
					Code: "no-explicit-sig-call",
					Message: "sig 变量 " + name + " 应像普通变量一样读写（写 " + name +
						" 而非 " + name + "()）；GX 会编译期自动补全信号读写",
					Pos: v.Callee.Tok.Pos,
				})
			}
		}
		return true
	})
}

// ---------------------------------------------------------------------------
// #17 checkCrossThreadSigWrite：go func(){...} 里直接写 sig
// ---------------------------------------------------------------------------

func collectCrossThreadSigWrite(root *Node, r *Resolver, out *[]Diag) {
	if r == nil {
		return
	}
	walk(root, func(n *Node) bool {
		if n.Kind != NGo {
			return true
		}
		// go 后必须是 func 字面量（go print(n) 不算）。
		// AST 形态：go → [keyword, trivia, NCall(NFuncLit callee, args)]。
		var fn *Node
		for _, c := range n.Children {
			if c.Kind == NFuncLit {
				fn = c
				break
			}
			if c.Kind == NCall {
				v, _ := c.View.(*CallView)
				if v != nil && v.Callee != nil && v.Callee.Kind == NFuncLit {
					fn = v.Callee
					break
				}
			}
		}
		if fn == nil {
			return true
		}
		// 在函数体内找 sig 写（= / += / ++ 等的左值）。
		walkBodySigWrites(fn, r, out)
		return true
	})
}

func walkBodySigWrites(fn *Node, r *Resolver, out *[]Diag) {
	walk(fn, func(n *Node) bool {
		if n.Kind != NAssign {
			return true
		}
		// 【AST 第三轮】lambda body 现在纳入真实 Children，walk 能遍历到原本
		// 旁挂树里看不见的写。被响应式包装调用（Signal.safe/batch/computed/
		// effect、app.dispatch 等）的 lambda 参数包裹的写是合法的线程投递，
		// 必须显式排除——改前靠"旁挂树遍历不到"的隐式性质，合并后需显式判定。
		if insideProtectedLambda(n, fn) {
			return true
		}
		v, _ := n.View.(*AssignView)
		if v == nil || v.Op == nil || !isWriteOpText(v.Op.Text()) {
			return true
		}
		for _, lhs := range v.LHS {
			if lhs.Kind != NIdent || lhs.Bind == nil || !lhs.Bind.IsSig() {
				continue
			}
			name := lhs.Name
			*out = append(*out, Diag{
				Code: "signal-cross-thread",
				Message: "后台 goroutine 直接写 sig " + name +
					" 会与 UI 线程并发重建依赖图（可致 concurrent map writes）；请用 Signal.safe(() => { " +
					name + " = ... }) 投递到 UI Runtime",
				Pos: lhs.Tok.Pos,
			})
		}
		return true
	})
}

// insideProtectedLambda 判断写节点 n 是否位于一个"响应式保护调用"的 lambda 参数内。
// 沿 Parent 链向上，遇到 NLambda 时检查其是否为某个 NCall 的参数，且该调用是
// Signal.safe/batch/computed/effect 或 *.dispatch 等线程投递/响应式包装器。
// stop 是遍历边界（go func 的 fn），超出即停。
func insideProtectedLambda(n, stop *Node) bool {
	for p := n.Parent; p != nil && p != stop; p = p.Parent {
		if p.Kind != NLambda {
			continue
		}
		// lambda 的父链上找最近的 NCall（参数调用）。
		for a := p.Parent; a != nil && a != stop; a = a.Parent {
			if a.Kind != NCall {
				continue
			}
			v, _ := a.View.(*CallView)
			if v == nil || v.Callee == nil {
				continue
			}
			name := ""
			if v.Callee.Kind == NSelector {
				if sv, ok := v.Callee.View.(*SelectorView); ok && sv.Field != nil {
					name = sv.Field.Text()
				}
			} else if v.Callee.Kind == NIdent {
				name = v.Callee.Name
			}
			switch name {
			case "safe", "Safe", "batch", "Batch", "computed", "Computed",
				"effect", "Effect", "dispatch", "Dispatch", "createRoot", "CreateRoot":
				return true
			}
			break // 最近的一层 NCall 已判定，不再往上找
		}
	}
	return false
}

func isWriteOpText(op string) bool {
	switch strings.TrimSpace(op) {
	case "=", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "<<=", ">>=", "&^=", "++", "--":
		return true
	}
	return false
}

// ---------------------------------------------------------------------------
// #18 checkFieldMethodNameCollision：函数类型字段与方法同名
// ---------------------------------------------------------------------------

func collectFieldMethodCollision(root *Node, r *Resolver, out *[]Diag) {
	if r == nil {
		return
	}
	// 建 receiver 类型名 → 方法名集合。
	typeNameOf := func(recv *Node) string {
		if recv == nil {
			return ""
		}
		// receiver 括号形态 `(p P)` / `(p *P)`：变量名在前、类型名在后。
		// 收集所有 Ident，取最后一个（类型名）；类型前可能有 trivia/'*'。
		last := ""
		for _, c := range recv.Children {
			if c.Kind == NIdent && c.Name != "" {
				last = c.Name
			}
		}
		return strings.TrimPrefix(last, "*")
	}
	walk(root, func(n *Node) bool {
		if n.Kind != NFunc {
			return true
		}
		fv, _ := n.View.(*FuncView)
		if fv == nil || fv.Recv == nil || fv.Name == nil {
			return true
		}
		recvType := typeNameOf(fv.Recv)
		methodName := fv.Name.Name
		if recvType == "" || methodName == "" {
			return true
		}
		fields := r.fieldTable[recvType]
		fb := fields[methodName]
		if fb == nil {
			return true
		}
		// 只报函数类型字段（func(...)）。
		ft := fb.Type.String()
		if !isFuncTypeText(ft) {
			return true
		}
		*out = append(*out, Diag{
			Code: "field-method-call-ambiguity",
			Message: `结构体 ` + recvType + ` 的函数字段 "` + methodName + `" 与方法 "` + methodName +
				`" 同名，调用点 s.` + methodName + `(...) 无法区分是调用字段还是方法；请将字段或方法改名用大小写区分（如字段 ` +
				methodName + ` / 方法 ` + upperFirstSimple(methodName) + `）`,
			Pos: fv.Name.Tok.Pos,
		})
		return true
	})
}

func isFuncTypeText(t string) bool {
	s := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(t), "*"))
	return strings.HasPrefix(s, "func(") || strings.HasPrefix(s, "func (")
}

func upperFirstSimple(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	if r[0] >= 'a' && r[0] <= 'z' {
		r[0] -= 32
	}
	return string(r)
}

// ---------------------------------------------------------------------------
// #34 checkStrandedIs：is 守卫复合条件 / 联合目标残留
// ---------------------------------------------------------------------------

func collectStrandedIs(root *Node, out *[]Diag) {
	// 类型信息/语法 token 全部来自 AST 叶子自带的 Tok——不再重新 lex 源码。
	// 每个 AST 叶子都保留原始 Tok（Kind/Text/Pos），walk 按源码顺序遍历叶子即可
	// 复现 compiler checkStrandedIs 在 transformTypeGuard 之后查残留 is 的做法。
	// 注意：复合 is（int|string / A || B）在 AST 里以 NTypeGuard 或破碎的
	// NExprStmt 叶子序列承载，'is'/'|'/'||' 均作为叶子 token 保留，可被 walk 收集。
	type st struct {
		text string
		pos  syntaxapi.Pos
	}
	var sig []st
	walk(root, func(n *Node) bool {
		// 只收集无子节点的叶子 token，跳过 trivia（空白/换行/注释）。
		if len(n.Children) == 0 {
			switch n.Tok.Kind {
			case syntaxapi.Space, syntaxapi.Newline, syntaxapi.Comment, syntaxapi.EOF:
				// skip
			default:
				if n.Tok.Text != "" {
					sig = append(sig, st{n.Tok.Text, n.Tok.Pos})
				}
			}
		}
		return true
	})
	for i, cur := range sig {
		if cur.text != "is" {
			continue
		}
		// 前置必须是标识符（x is T 形态），后置为类型起始：标识符或 '('
		// （括号形式 `x is (int|string)` 同样是联合目标，须诊断而非静默产出非法 Go）。
		if i == 0 || i+1 >= len(sig) {
			continue
		}
		after := sig[i+1].text
		if sig[i-1].text == "" || !isIdentLike(sig[i-1].text) || (!isIdentLike(after) && after != "(") {
			continue
		}
		// 在同一条件（到换行 / '{' / ';' 前）扫联合 '|' / 逻辑 '||'。
		hasUnion, hasOr := false, false
		for j := i + 1; j < len(sig); j++ {
			t := sig[j].text
			if t == "{" || t == ";" || t == "\n" {
				break
			}
			if t == "||" {
				hasOr = true
			} else if t == "|" {
				hasUnion = true
			}
		}
		if hasUnion {
			*out = append(*out, Diag{
				Code:    "stranded-is",
				Message: "is 守卫暂不支持联合目标类型（如 x is int|string），请分别守卫各成员",
				Pos:     cur.pos,
			})
		} else if hasOr {
			*out = append(*out, Diag{
				Code:    "stranded-is",
				Message: "is 守卫仅支持 `if x is T` 简单形态，复合条件请拆分为独立守卫",
				Pos:     cur.pos,
			})
		}
	}
}

func isIdentLike(s string) bool {
	if s == "" {
		return false
	}
	r := rune(s[0])
	return r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
}

// ---------------------------------------------------------------------------
// signal-deep-write：sig 持有的复合值不支持字段/索引深写（对齐 compiler
// checkSignalValueDeepWrite / rewriteSignalFieldRefs 的 B4/C2 诊断）。
//
// 编译器在 desugar 后看到的是 `s().field = v` / `s()[0].field = v`，据此判定；
// 这里在原始 AST 上看到的是 `s.field = v` / `s[0].field = v`——沿赋值左值的
// selector/index 链往左剥到根标识符，若根绑定是 sig，则写目标落在 sig 持有的
// 复合值内部（字段/元素），不会触发 sig 写、UI 静默不刷新，报 signal-deep-write。
// ---------------------------------------------------------------------------
func collectSignalDeepWrite(root *Node, r *Resolver, out *[]Diag) {
	if root == nil || r == nil {
		return
	}
	walk(root, func(n *Node) bool {
		if n.Kind != NAssign || len(n.Children) == 0 {
			return true
		}
		// 左值 = NAssign 的第一个子节点（表达式）；赋值运算符叶是 Kind==NAssign 的叶。
		lhs := effectiveLHS(n)
		if lhs == nil {
			return true
		}
		reportSignalDeepWriteLHS(lhs, r, out)
		return true
	})
}

// effectiveLHS 返回 NAssign 左边第一个表达式子节点（跳过 NTrivia）。
func effectiveLHS(n *Node) *Node {
	for _, c := range n.Children {
		if c.Kind == NTrivia {
			continue
		}
		return c
	}
	return nil
}

// reportSignalDeepWriteLHS 对单条赋值左值判定并报告。lhs 形如
// selector(index(ident s, ...), .field) / selector(ident s, .field) 等。
func reportSignalDeepWriteLHS(lhs *Node, r *Resolver, out *[]Diag) {
	// 逐层往左剥 selector / index，统计：
	//   indexed      —— 是否经过索引段（切片元素字段写）
	//   deepSegments —— 根之后的中间 .field 段数（嵌套字段写）
	//   chain        —— 从根开始的 original 文本链（用于坐标与兜底）
	cur := lhs
	indexed := false
	segments := 0 // selector + index 总层数（写目标到根的距离）
	for {
		switch cur.Kind {
		case NSelector:
			// selector 子节点：[receiver, punct('.'), ident(field)]
			if len(cur.Children) == 0 {
				return
			}
			cur = cur.Children[0]
			segments++
			continue
		case NIndex:
			// index 子节点：[receiver, punct('['), expr, punct(']')]
			if len(cur.Children) == 0 {
				return
			}
			cur = cur.Children[0]
			indexed = true
			segments++
			continue
		case NTrivia:
			if len(cur.Children) == 0 {
				return
			}
			cur = cur.Children[0]
			continue
		}
		break
	}
	// 至少经过一层 selector/index；裸写 `s = v` 不是深写。
	if segments == 0 || cur.Kind != NIdent || cur.Name == "" {
		return
	}
	// 根绑定必须是 sig。
	b := r.LookupFrom(cur, cur.Name)
	if b == nil || !b.IsSig() {
		return
	}
	// 复用写链文本构造（与 compiler exprText(desugar 后) 同形态：根加 () ）。
	chain := desugaredChainText(lhs)
	pos := lhs.Tok.Pos
	rootName := cur.Name
	msg := ""
	switch {
	case indexed && segments <= 2:
		// rows()[0].name = ...（索引 + 一层字段写）
		msg = "sig 持有的切片元素字段直接赋值不会触发刷新（" + chain +
			"）；请整体替换后重新赋值 sig，如 " + rootName + "(新切片)"
	case segments >= 2:
		// o().h.n = ...（嵌套选择器深写）
		msg = "sig 持有的复合值不支持嵌套字段直接赋值（" + chain +
			"）；请整体替换后重新赋值 sig，如 " + rootName + "(新值)"
	default:
		// p.n = ...（单层字段写）
		msg = "sig 持有的复合值不支持字段直接赋值（" + rootName + "." + leafFieldName(lhs) +
			" = ...）；请整体替换 sig，如 " + rootName + "(新值)"
	}
	*out = append(*out, Diag{Code: "signal-deep-write", Message: msg, Pos: pos})
}

// leafFieldName 返回 selector 的字段名（'.' 之后的标识符，非 receiver）。
// selector 子节点形态：[receiver, punct('.'), ident(field)]。
func leafFieldName(n *Node) string {
	if n.Kind == NSelector {
		seenDot := false
		for _, c := range n.Children {
			if c.Kind == NPunct && c.Tok.Text == "." {
				seenDot = true
				continue
			}
			if seenDot && c.Kind == NIdent && c.Name != "" {
				return c.Name
			}
		}
		// 兜底：某些形态 punct 未单独建叶，取最后一个 ident。
		var last string
		for _, c := range n.Children {
			if c.Kind == NIdent && c.Name != "" {
				last = c.Name
			}
		}
		return last
	}
	return ""
}

// desugaredChainText 把原始左值链渲染成 compiler desugar 后的文本形态：
// 根标识符后加 "()"（sig 读调用化），其余 .field / [expr] 原样拼接。
// 例如 selector(selector(ident o,.h),.n) → "o().h.n"；
// selector(index(ident rows,[0]),.name) → "rows()[0].name"。
func desugaredChainText(n *Node) string {
	switch n.Kind {
	case NSelector:
		if len(n.Children) == 0 {
			return ""
		}
		recv := desugaredChainText(n.Children[0])
		field := leafFieldName(n)
		return recv + "." + field
	case NIndex:
		if len(n.Children) < 3 {
			return ""
		}
		recv := desugaredChainText(n.Children[0])
		idx := Print(n.Children[2])
		return recv + "[" + strings.TrimSpace(idx) + "]"
	case NIdent:
		return n.Name + "()"
	}
	return Print(n)
}
