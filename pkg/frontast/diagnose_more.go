// diagnose_more.go —— 补齐 compiler 的 sig 安全诊断 / 词法诊断 / is 守卫诊断 / 闸门。
//
// 全部只读：Diagnose 不改树、不碰生成产物。诊断码与消息与 compiler 逐字对齐：
//   - unterminated-comment / unterminated-string（scanUnterminated）
//   - no-raw-signal-api（checkNoRawSignalAPI，compiler 原为硬错误，此处诊断化）
//   - no-explicit-sig-call（checkNoExplicitSigCall，同上）
//   - signal-cross-thread（checkCrossThreadSigWrite）
//   - field-method-call-ambiguity（checkFieldMethodNameCollision）
//   - stranded-is（checkStrandedIs，compiler 原为硬错误）
package frontast

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/robertpanvip/gox-core/pkg/compiler"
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
}

// ---------------------------------------------------------------------------
// #2 scanUnterminated：未闭合注释 / 字符串（对齐 compiler.lexer.go）
// ---------------------------------------------------------------------------

func collectUnterminated(root *Node, out *[]Diag) {
	walk(root, func(n *Node) bool {
		if len(n.Children) > 0 {
			return true
		}
		t := n.Tok
		switch t.Kind {
		case compiler.Comment:
			if strings.HasPrefix(t.Text, "/*") && !strings.HasSuffix(strings.TrimSpace(t.Text), "*/") {
				*out = append(*out, Diag{
					Code:    "unterminated-comment",
					Message: "块注释 /* 未闭合，已到文件结尾",
					Pos:     t.Pos,
				})
			}
		case compiler.String:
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
		// 对齐 compiler.checkNoRawSignalAPI：只拦首字母大写的底层构造器/函数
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
	// is 复合条件在 frontast 里可能没被 parse 进 NIf（tryParseGuardCond 对 ||
	// 返回 nil，parseExpr 又提前停），故从原始源码 token 扫描，对齐 compiler 的
	// checkStrandedIs 在 transformTypeGuard 之后查残留的做法。
	src := ""
	if fv, ok := root.View.(*FileView); ok {
		src = fv.Source
	}
	if src == "" {
		return
	}
	toks := compiler.New(src).AllTokens()
	// 收集显著 token（跳过 trivia）。
	type st struct {
		text string
		pos  compiler.Pos
	}
	var sig []st
	for _, tk := range toks {
		switch tk.Kind {
		case compiler.Space, compiler.Newline, compiler.Comment, compiler.EOF:
			continue
		}
		sig = append(sig, st{tk.Text, tk.Pos})
	}
	for i, cur := range sig {
		if cur.text != "is" {
			continue
		}
		// 前置必须是标识符（x is T 形态），后置必须是类型起始（标识符）。
		if i == 0 || i+1 >= len(sig) {
			continue
		}
		if sig[i-1].text == "" || !isIdentLike(sig[i-1].text) || !isIdentLike(sig[i+1].text) {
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

var _ = strconv.Itoa // 保留引用（诊断文本格式化若需）
