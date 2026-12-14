// emit_jsx.go —— JSX 原生元素 → scene opcode 模板降级（对齐 syntax.jsxscene.walkScene）。
//
//	<div class="a">{n}</div>
//	→ scene.Render(scene.Template{Ops:[]scene.Op{
//	      scene.Op{Code:scene.OpElem,Arg:"div",},
//	      scene.Op{Code:scene.OpAttr,Key:"class",Arg:"a",},
//	      scene.Op{Code:scene.OpDynChild,Slot:0,},
//	      scene.Op{Code:scene.OpClose,},
//	  },N:1,}, func() any{ return n })
//
// 严格只读：JsxInfo 是 NJsx 的旁挂结构化视图（见 jsx_tree.go），emit 只读取它、
// 另建文本，不改主树；插值 {expr} 复用模板的 tokenize + sig/pub 横切。
//
// 本轮覆盖基础场景树：原生元素（含嵌套/自闭合）、静态字符串/布尔属性、{expr}
// 属性（OpDynAttr/OpOptAttr）、事件 on*（OpEvent）、ref={expr}（OpRef）、
// 文本子节点（OpChildText）、{expr} 子节点（OpDynChild）。进阶方言（For 列表 /
// if 条件分支 / 复合组件 / style 对象强类型 / transition/animation）为后续切片。
package compiler

import (
	"strconv"
	"strings"
	"unicode"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// sceneImportLine 是 JSX 降级所需注入的 scene 包 import（别名与默认包名同名，省略别名）。
const sceneImportLine = `import "github.com/robertpanvip/gox-core/runtime/scene"`

// jsxSceneOp 是一条待输出的 opcode（对齐 syntax.sceneOp）。
type jsxSceneOp struct {
	code     string // OpElem / OpClose / ...
	argQuote string // 已 quote 的 Arg（空=无）
	key      string // Key（空=无）
	slot     int    // Slot（-1=无）
}

// jsxSceneGetter 是一个动态插槽的取值表达式源码（插值 expr 原文）。
// raw=true 时 expr 本身已是一个完整 getter（如 BranchGetter / ForGetter 工厂调用），
// 直接发射，不再包 func() any{return ...}（对齐 syntax.sceneGetter.raw）。
type jsxSceneGetter struct {
	expr      string
	raw       bool
	valueType string // 事件/handler 属性的契约类型（如 func(scene.EventContext)），供 lambda 参数回填
}

// emitJsx 为一个 NJsx 节点生成完整 scene.Render 表达式。
func (e *Emitter) emitJsx(n *Node, b *strings.Builder) {
	root := n.JsxInfo
	if root == nil {
		// 无结构化信息：原样透传（保护 round-trip / 未知形态）。
		b.WriteString(n.Tok.Text)
		return
	}
	// 箭头函数体内的 JSX 由 LambdaBodyExpr 单独 parse，其 NJsx 叶虽带源偏移，
	// 但不在主 resolver 的 nodeScope 映射里，直接 LookupFrom 查不到 sig binding。
	// emitLambda 设的 scopeAnchor 是主树 lambda 节点（作用域正确），优先用它做
	// 插值 Binding 查找，保证 sig/computed 读补 ()。非 lambda 内的 JSX 无锚点，
	// 仍用 n 自身，行为不变。
	ctxNode := n
	if e.scopeAnchor != nil {
		ctxNode = e.scopeAnchor
	}
	// 空名是内置 Fragment（<>）：正常走 scene.Render，输出 OpElem{Arg:""} + OpClose。
	// 根是 <For>：直接产出 ForGetter 工厂调用（对齐 syntax.genSceneExpr 的 For 分支）。
	if root.ElemName() == "For" {
		e.ctx.needSceneImport()
		b.WriteString(e.jsxForGetter(root, ctxNode))
		return
	}
	// 根是复合组件：直接产出组件调用（对齐 syntax.genSceneExpr 的 component 分支）。
	if root.IsComponent() {
		b.WriteString(e.jsxCompCall(root, ctxNode))
		return
	}
	// 本轮未覆盖的方言原样透传，避免产出错误 opcode。
	if jsxHasUnsupported(root) {
		b.WriteString(n.Tok.Text)
		return
	}

	var ops []jsxSceneOp
	var getters []jsxSceneGetter
	slot := 0
	e.walkJsxScene(root, &ops, &getters, &slot, ctxNode)

	e.ctx.needSceneImport()
	b.WriteString("scene.Render(scene.Template{Ops:[]scene.Op{")
	for _, op := range ops {
		b.WriteString(jsxSceneOpText(op))
		b.WriteString(",")
	}
	b.WriteString("},N:")
	b.WriteString(itoa(len(getters)))
	b.WriteString(",}")
	for _, g := range getters {
		if g.raw {
			b.WriteString(",")
			b.WriteString(g.expr)
			continue
		}
		b.WriteString(",func() any{return ")
		b.WriteString(e.jsxExprTextHint(g.expr, ctxNode, g.valueType))
		b.WriteString("}")
	}
	b.WriteString(")")
}

// jsxHasUnsupported 检测本轮 emit 未覆盖的方言，命中则整块透传。
// 现已覆盖：原生元素 / style 对象 / 事件 / ref / if 属性指令 / <For> / 复合组件 /
// Fragment。保留此钩子供后续未知方言兜底，当前恒 false（所有已建树的 JsxInfo 均可降级）。
func jsxHasUnsupported(root JsxNodeI) bool {
	return false
}

// walkJsxScene 递归生成 opcode（对齐 syntax.walkScene / walkSceneChildren）。
func (e *Emitter) walkJsxScene(node JsxNodeI, ops *[]jsxSceneOp, getters *[]jsxSceneGetter, slot *int, ctxNode *Node) {
	// 空名 Fragment（<>...</> / `< if={cond}>...</>`）是透明容器：不产出 OpElem/OpClose，
	// 仅透传 children。这样 Fragment 直接带 if 指令时，分支子树直接挂在条件 #frag 下，
	// 与原 JSX 控制块同构、零额外 DOM 节点。
	transparent := node.ElemName() == ""
	if !transparent {
		*ops = append(*ops, jsxSceneOp{code: "OpElem", argQuote: strconv.Quote(node.ElemName()), slot: -1})
	}
	for _, a := range node.ElemAttrs() {
		key := jsxCamelToKebab(a.Name)
		// style={{...}}：对象字面量 → 强类型 <契约StyleType>{...} getter。
		// 类型名只读建树期旁挂的 a.ValueType（真相来自 runtime/scene 契约声明），
		// 字段映射/值转换复用 syntax.LowerStyleObj，不在 compiler 手写。
		if a.Name == "style" && a.Kind == JsxAttrExpr && a.StyleObj != nil {
			typeName := a.ValueType // 建树期从具体节点 Props 契约识别并旁挂，如 "scene.Style"
			text, ok := syntaxapi.LowerStyleObj(a.Value, typeName)
			if ok {
				*ops = append(*ops, jsxSceneOp{code: "OpDynAttr", key: "style", slot: *slot})
				*getters = append(*getters, jsxSceneGetter{expr: text})
				*slot++
				continue
			}
		}
		// 事件属性 on*：无条件 OpEvent + getter（对齐 compiler 前端不设白名单）。
		// 契约已声明的事件从旁挂 ValueType 取 handler 首参类型（如
		// func(scene.EventContext) → scene.EventContext），替换箭头参数默认类型；
		// 未声明事件退回 compiler 默认口径。
		if jsxIsEventAttr(a.Name) {
			// 箭头函数原样交给 AST 降级（parseExpr→NLambda→emitLambda，与普通函数同路），
			// 参数类型由旁挂的契约 ValueType 在 AST 层回填，不再字符串拼 func。
			eventExpr := a.Value
			if a.Kind == JsxAttrString {
				eventExpr = jsxNormalizeStringLit(a.Value)
			} else if a.Kind != JsxAttrExpr {
				eventExpr = "true"
			}
			*ops = append(*ops, jsxSceneOp{code: "OpEvent", key: a.Name, slot: *slot})
			*getters = append(*getters, jsxSceneGetter{expr: eventExpr, valueType: jsxHandlerParamType(a.ValueType)})
			*slot++
			continue
		}
		// ref={expr}：OpRef + getter。
		if a.Name == "ref" && a.Kind == JsxAttrExpr {
			*ops = append(*ops, jsxSceneOp{code: "OpRef", slot: *slot})
			*getters = append(*getters, jsxSceneGetter{expr: a.Value})
			*slot++
			continue
		}
		switch a.Kind {
		case JsxAttrBool:
			*ops = append(*ops, jsxSceneOp{code: "OpAttr", key: key, argQuote: strconv.Quote("true"), slot: -1})
		case JsxAttrString:
			*ops = append(*ops, jsxSceneOp{code: "OpAttr", key: key, argQuote: jsxNormalizeStringLit(a.Value), slot: -1})
		case JsxAttrExpr:
			code := "OpDynAttr"
			if a.Optional {
				code = "OpOptAttr"
			}
			*ops = append(*ops, jsxSceneOp{code: code, key: key, slot: *slot})
			*getters = append(*getters, jsxSceneGetter{expr: a.Value})
			*slot++
		}
	}

	for _, c := range node.ElemChildren() {
		switch c.Kind {
		case JsxChildText:
			txt := normalizeJsxText(c.Text)
			if txt == "" {
				continue
			}
			*ops = append(*ops, jsxSceneOp{code: "OpChildText", argQuote: strconv.Quote(txt), slot: -1})
		case JsxChildExpr:
			*ops = append(*ops, jsxSceneOp{code: "OpDynChild", slot: *slot})
			*getters = append(*getters, jsxSceneGetter{expr: c.Text})
			*slot++
		case JsxChildElement:
			// <For> 专用路径：OpFor + ForGetter 工厂调用（对齐 syntax.forTokens）。
			if c.Node != nil && c.Node.ElemName() == "For" {
				*ops = append(*ops, jsxSceneOp{code: "OpFor", slot: *slot})
				*getters = append(*getters, jsxSceneGetter{expr: e.jsxForGetter(c.Node, ctxNode), raw: true})
				*slot++
				continue
			}
			// 复合组件（大写/含 '.'）：OpComp + 组件调用 getter（对齐 syntax.compCallProps）。
			// 组件调用是已成型的 Go 代码（内部 sig 字段已补 ()），若走普通 expr 通道会被
			// jsxExprText 二次 tokenize、把内部 u 再补一次 ()（u()().name）。对齐 compiler：
			// 组件调用走 call 通道不改写、但包 func() any{return ...}。compiler 用 raw=true
			// 表示「expr 已是完整 getter，原样发射」，故在此就地包好整段 getter。
			if c.Node != nil && c.Node.IsComponent() {
				*ops = append(*ops, jsxSceneOp{code: "OpComp", argQuote: strconv.Quote(c.Node.ElemName()), slot: *slot})
				*getters = append(*getters, jsxSceneGetter{
					expr: "func() any{return " + e.jsxCompCall(c.Node, ctxNode) + "}",
					raw:  true,
				})
				*slot++
				continue
			}
			e.walkJsxScene(c.Node, ops, getters, slot, ctxNode)
		case JsxChildCond:
			// if/else-if/else 属性指令：OpBranch + BranchGetter 工厂调用。
			*ops = append(*ops, jsxSceneOp{code: "OpBranch", slot: *slot})
			*getters = append(*getters, jsxSceneGetter{expr: e.jsxCondGetter(c.Cond, ctxNode), raw: true})
			*slot++
		}
	}
	if !transparent {
		*ops = append(*ops, jsxSceneOp{code: "OpClose", slot: -1})
	}
}

// jsxSceneOpText 生成一条 scene.Op{...} 文本，字段顺序 Code/Arg/Key/Slot 对齐 compiler。
func jsxSceneOpText(op jsxSceneOp) string {
	var b strings.Builder
	b.WriteString("scene.Op{Code:scene.")
	b.WriteString(op.code)
	b.WriteString(",")
	if op.argQuote != "" {
		b.WriteString("Arg:")
		b.WriteString(op.argQuote)
		b.WriteString(",")
	}
	if op.key != "" {
		b.WriteString("Key:")
		b.WriteString(strconv.Quote(op.key))
		b.WriteString(",")
	}
	if op.slot >= 0 {
		b.WriteString("Slot:")
		b.WriteString(itoa(op.slot))
		b.WriteString(",")
	}
	b.WriteString("}")
	return b.String()
}

// jsxExprText 把插值 expr tokenize 后逐 token 输出：标识符按作用域查绑定做 sig 读补 ()
// 与 pub 改名，其余原样保序。token 之间补一个空格，避免相邻标识符/关键字被拼成一个
// （如事件参数 `e scene.EventContext` 丢空格会变成 `escene`）；normGo 对拍忽略空格，
// 故补空格不影响等价判定，只保证词法边界正确。
func (e *Emitter) jsxExprText(text string, ctxNode *Node) string {
	return e.jsxExprTextHint(text, ctxNode, "")
}

// jsxExprTextHint 同 jsxExprText，额外接受 lambda 首参类型提示（来自事件/handler 契约）。
func (e *Emitter) jsxExprTextHint(text string, ctxNode *Node, paramHint string) string {
	if strings.TrimSpace(text) == "" {
		return "nil"
	}
	// 含箭头函数/函数字面量的插值（事件处理器、回调等）：箭头函数本就是函数的一种，
	// 解析成 AST 的 NLambda/NFuncLit 后走 emitNode→emitLambda，与普通函数完全同路。
	// 函数体 sig 写自然命中 emitSigAssign（name(s)），块体/多语句/嵌套都由 emitLambda 处理。
	// 纯值/表达式插值回退原 token 流路径（零回归）。
	if out, ok := e.jsxFuncViaAst(text, ctxNode, paramHint); ok {
		return out
	}
	toks := syntaxapi.New(text).AllTokens()
	var parts []string
	var rawSeq []string // 已输出有效 token 的原始文本，用于 selector 大小写还原判据
	for _, t := range toks {
		if t.Kind == syntaxapi.EOF || t.Kind == syntaxapi.Space || t.Kind == syntaxapi.Newline || t.Kind == syntaxapi.Comment {
			continue
		}
		if t.Kind == syntaxapi.Ident {
			// <For> render body 的 item 参数是 func() T getter：读它必须补 ()，
			// 让子树 getter 登记对 item sig 的依赖（对齐 syntax.forItemParam）。
			if e.forItemParam != "" && t.Text == e.forItemParam {
				parts = append(parts, t.Text+"()")
				rawSeq = append(rawSeq, t.Text)
				continue
			}
			if b := e.ctx.resolver.LookupFrom(ctxNode, t.Text); b != nil {
				mapped := t.Text
				if m, ok := e.ctx.nameCase[t.Text]; ok {
					mapped = m
				}
				if b.IsSig() {
					mapped += "()"
				}
				parts = append(parts, mapped)
				rawSeq = append(rawSeq, t.Text)
				continue
			}
			// selector 大小写还原：`pkg.fn` 中 fn 跨包引用须写 Go 导出名。
			// 仅当左邻是 '.'、且 selector 根是已 import 的包别名时还原；
			// 局部变量字段（如 props.title）与已在 nameCase 的名字一律不动。
			mapped := t.Text
			n := len(rawSeq)
			if _, hasNC := e.ctx.nameCase[t.Text]; !hasNC && isLowerStartFront(t.Text) &&
				n >= 2 && rawSeq[n-1] == "." && e.ctx.importPkgs[rawSeq[n-2]] {
				mapped = upperFirst(t.Text)
			}
			parts = append(parts, mapped)
			rawSeq = append(rawSeq, t.Text)
			continue
		}
		parts = append(parts, t.Text)
		rawSeq = append(rawSeq, t.Text)
	}
	return strings.Join(parts, " ")
}

// jsxFuncViaAst 把"含箭头函数/函数字面量"的 JSX 插值表达式走 AST 降级，返回 (文本, 是否处理)。
// 根因：JsxAttr.Value 建树时只是 { } 内源码字符串，里面写的箭头函数（func(...){} / ()=>{}）
// 从未建成函数 AST；jsxExprText 只能逐 token 猜，函数体里的 sig 写被误补 `()` → `name() = s`。
// 箭头函数本就是函数的一种——正解是把插值重新 parseExpr 成子树，让函数节点按正常函数降级：
// 用主树 EmitCtx.resolver 给标识符回填绑定（sig 变量带 IsSig），再 emitNode，
// 函数体内 NAssign 自然走 emitSigAssign 产出 `name(s)`，参数/遮蔽/external 大小写全部复用。
// 只处理含 NLambda / NFuncLit 的插值：纯值/表达式插值保持原 token 流路径（零回归）。
func (e *Emitter) jsxFuncViaAst(text string, ctxNode *Node, paramHint string) (string, bool) {
	frag := parseExprFragmentForJsx(text)
	if frag == nil {
		return "", false
	}
	// 识别：子树里须含箭头函数（NLambda）或函数字面量（NFuncLit）。
	// 只识别、不特判——这两种就是 compiler 的箭头函数节点，下面统一走 emitNode。
	hasFunc := false
	walk(frag, func(n *Node) bool {
		if n.Kind == NLambda || n.Kind == NFuncLit {
			hasFunc = true
		}
		return true
	})
	if !hasFunc {
		return "", false
	}
	annotate(frag)
	// 用主树作用域回填绑定：sig 变量的 Bind.Sig 决定 NAssign 走 emitSigAssign。
	// 遮蔽语义由 resolver.LookupFrom 保证；lambda 参数等局部名查不到主树绑定，
	// 保持无 Bind（作普通标识符透传），与既有行为一致。
	bindCtx := func(n *Node) {
		if n.Kind == NIdent && n.Name != "" && n.Bind == nil {
			if b := e.ctx.resolver.LookupFrom(ctxNode, n.Name); b != nil {
				n.Bind = b
			}
		}
	}
	// handler 首参类型只补到【最外层那个函数】（即插值本身作为事件处理器）。
	// 函数体里嵌套的回调 lambda 不应继承 handler 的 EventContext 语义。
	if paramHint != "" && (frag.Kind == NLambda || frag.Kind == NFuncLit) {
		if frag.Kind == NLambda {
			// 箭头函数：LambdaParamTypes 已被推断为 any，这里用 hint 覆盖首个
			// 无类型参数（写回结构化字段 + 字符串字段两处）。其余参数保持 any。
			for i := range frag.LambdaParams {
				lp := &frag.LambdaParams[i] // 取地址写回；值拷贝改不到节点
				if strings.TrimSpace(lp.TypeText) == "" {
					lp.TypeText = paramHint
					if i < len(frag.LambdaParamTypes) {
						frag.LambdaParamTypes[i] = paramHint
					}
					if i < len(frag.LambdaParamTypeInfos) {
						frag.LambdaParamTypeInfos[i] = TypeOfText(paramHint)
					}
					break
				}
			}
		} else {
			// 普通函数字面量 func(e){...}：参数是散叶（NParen 下裸 ident），
			// 不走 LambdaParams。给所有裸参数补类型——首参用 hint，其余 any，
			// 否则 func(e, x) 这类生成非法 Go（参数必须带类型）。
			jsxFillFuncLitParamTypes(frag, paramHint)
		}
	}
	walk(frag, func(n *Node) bool {
		if n.Kind == NLambda {
			// frag 是 emit 阶段单独 parse 的临时片段（不经 resolveTree）：其内
			// lambda body 字段（LambdaBodyBlock/Expr）与 Children 中的子树是同一
			// 节点。344 行 annotate(frag) 与下方 bindCtx 已覆盖 Children 内所有节点；
			// 这里对 body 再投影/回填是幂等防御（bindCtx 有 Bind==nil 保护），
			// 保证 sig 写无论从字段还是 Children 取用都带 View/Bind。
			for _, sub := range []*Node{n.LambdaBodyBlock, n.LambdaBodyExpr} {
				if sub != nil {
					annotate(sub)
					walk(sub, func(c *Node) bool { bindCtx(c); return true })
				}
			}
		}
		bindCtx(n)
		return true
	})
	var b strings.Builder
	e.emitNode(frag, &b)
	return b.String(), true
}

// jsxFillFuncLitParamTypes 给普通函数字面量 func(e, x){...} 的裸参数补类型。
// func(e) 在 Go 里非法（参数必须带类型）；事件/handler 场景首参语义固定，
// 用 paramHint（如 scene.EventContext）补首参，其余裸参数补 any。
// 已显式声明类型的参数保持原样（其后是类型节点而非 ')'/','）。
func jsxFillFuncLitParamTypes(fn *Node, paramHint string) {
	var paren *Node
	for _, c := range fn.Children {
		if c.Kind == NParen {
			paren = c
			break
		}
	}
	if paren == nil {
		return
	}
	// 收集要补的参数位置（从后往前插，避免下标失效）。首个裸参数用 hint，其余 any。
	type ins struct {
		after int
		text  string
	}
	var todo []ins
	first := true
	for i, c := range paren.Children {
		if c.Kind != NIdent || c.Name == "" {
			continue
		}
		// 首个非 trivia 兄弟是 ')' 或 ',' ⇒ 裸参数（无显式类型）。
		nxt := -1
		for j := i + 1; j < len(paren.Children); j++ {
			if paren.Children[j].Kind == NTrivia {
				continue
			}
			nxt = j
			break
		}
		if nxt < 0 || (paren.Children[nxt].Text() != ")" && paren.Children[nxt].Text() != ",") {
			first = false // 遇到显式类型参数，后续裸参不再是首参
			continue
		}
		t := "any"
		if first && paramHint != "" {
			t = paramHint
		}
		first = false
		todo = append(todo, ins{after: i, text: t})
	}
	for k := len(todo) - 1; k >= 0; k-- {
		it := todo[k]
		typeNode := parseExprFragmentForJsx(it.text) // scene.EventContext / any
		if typeNode == nil {
			continue
		}
		sp := Leaf(NTrivia, syntaxapi.Token{Kind: syntaxapi.Space, Text: " "}, 0)
		rest := append([]*Node{sp, typeNode}, paren.Children[it.after+1:]...)
		paren.Children = append(paren.Children[:it.after+1], rest...)
	}
}

// parseExprFragmentForJsx 把一段表达式文本解析成单棵表达式子树（跳过前导 trivia）。
// 复用 compiler.parser.parseExpr，保证与整文件解析同口径（箭头函数体含 NAssign）。
func parseExprFragmentForJsx(text string) *Node {
	toks := syntaxapi.New(text).AllTokens()
	i := 0
	for i < len(toks) && (toks[i].Kind == syntaxapi.Space || toks[i].Kind == syntaxapi.Newline || toks[i].Kind == syntaxapi.Comment) {
		i++
	}
	if i >= len(toks) {
		return nil
	}
	p := &parser{toks: toks[i:]}
	return p.parseExpr(0)
}

// jsxNormalizeStringLit 对齐 syntax.normalizeStringLit：反引号/单引号去壳、双引号 Unquote 后 Quote。
func jsxNormalizeStringLit(raw string) string {
	if raw == "" {
		return strconv.Quote("")
	}
	switch raw[0] {
	case '"':
		if v, err := strconv.Unquote(raw); err == nil {
			return strconv.Quote(v)
		}
	case '`', '\'':
		if len(raw) >= 2 {
			return strconv.Quote(raw[1 : len(raw)-1])
		}
	}
	return strconv.Quote(raw)
}

// jsxCamelToKebab 对齐 syntax.styleKeyCamelToKebab（含 '-' / ':' 幂等）。
func jsxCamelToKebab(s string) string {
	if s == "" || strings.ContainsAny(s, "-:") {
		return s
	}
	var b strings.Builder
	runes := []rune(s)
	for i, r := range runes {
		if unicode.IsUpper(r) {
			if i > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(unicode.ToLower(r))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func jsxIsEventAttr(name string) bool {
	return len(name) > 2 && name[0] == 'o' && name[1] == 'n' && name[2] >= 'A' && name[2] <= 'Z'
}

// jsxPropHandlerParamType 从组件 props 的 handler 类型文本取首参类型；
// 解析不出返回 ""（不猜默认类型，与原生事件属性的 scene.EventContext 默认不同）。
func jsxPropHandlerParamType(valueType string) string {
	s := strings.TrimSpace(valueType)
	if strings.HasPrefix(s, "func(") {
		if i := strings.IndexByte(s, ')'); i > 5 {
			return strings.TrimSpace(s[5:i])
		}
	}
	return ""
}

// jsxHandlerParamType 从契约声明的 handler 类型文本取首参类型：
// "func(scene.EventContext)" → "scene.EventContext"；空/无法解析 → 默认 scene.EventContext。
func jsxHandlerParamType(valueType string) string {
	if valueType == "" {
		return "scene.EventContext"
	}
	s := strings.TrimSpace(valueType)
	if strings.HasPrefix(s, "func(") {
		if i := strings.IndexByte(s, ')'); i > 5 {
			p := strings.TrimSpace(s[5:i])
			if p != "" {
				return p
			}
		}
	}
	return "scene.EventContext"
}
