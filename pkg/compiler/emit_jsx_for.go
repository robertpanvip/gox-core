// emit_jsx_for.go —— JSX <For> 组件 → scene.ForGetterOf* 工厂调用降级。
//
// 对齐 syntax.jsxscene.forTokens：
//
//	<For each={users} key={(u) => u.id}>{(u) => <li>{u.name}</li>}</For>
//	→ scene.ForGetterOfSignal[User](
//	      func() []User { return users() },
//	      func(u User) any { return u().id },
//	      func(u func() User) *scene.Instance { return <li>…</li> 降级 },
//	  )
//
// 元素类型推断优先级：render 参数显式注解 > each 变量声明的切片元素类型 > any。
// sig 变量读补 ()、render body 内嵌 JSX 递归降级，均复用只读的旁挂与 jsxExprText。
package compiler

import (
	"strings"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// forLambda 是 For 的 lambda 参数解析结果（对齐 syntax.forLambdaParam）。
type forLambda struct {
	name string
	typ  string
}

// parseJsxForLambda 解析 `(u User) => body` / `(u) => body`，返回参数、body、是否成功。
func parseJsxForLambda(src string) (forLambda, string, bool) {
	arrow := strings.Index(src, "=>")
	if arrow < 0 {
		return forLambda{}, src, false
	}
	params := strings.TrimSpace(src[:arrow])
	body := strings.TrimSpace(src[arrow+2:])
	params = strings.TrimSpace(strings.TrimPrefix(strings.TrimSuffix(params, ")"), "("))
	fields := strings.Fields(params)
	fp := forLambda{}
	if len(fields) >= 1 {
		fp.name = fields[0]
	}
	if len(fields) >= 2 {
		fp.typ = strings.Join(fields[1:], " ")
	}
	return fp, body, true
}

// jsxForGetter 为一个 <For> 节点生成完整的 ForGetterOf* 工厂调用（raw getter）。
func (e *Emitter) jsxForGetter(node JsxNodeI, ctxNode *Node) string {
	var eachExpr, keyLambda, renderLambda string
	for _, a := range node.ElemAttrs() {
		switch a.Name {
		case "each":
			eachExpr = a.Value
		case "key":
			keyLambda = a.Value
		}
	}
	for _, c := range node.ElemChildren() {
		if c.Kind == JsxChildExpr {
			renderLambda = c.Text
			break
		}
	}

	rParams, rBody, rOK := parseJsxForLambda(renderLambda)
	elemType, paramName := "any", "it"
	if rOK {
		if rParams.name != "" {
			paramName = rParams.name
		}
		if rParams.typ != "" {
			elemType = rParams.typ
		} else if inferred := e.inferForElemType(eachExpr, ctxNode); inferred != "" {
			elemType = inferred
		}
	}
	// 保留源码类型名（未 pub 降级），供字段链推断查 resolver.fieldTable（key 是源码名）。
	elemTypeSrc := elemType
	// pub 类型降级：compiler 在下游 token pass 统一把大写类型名改成 p_ 前缀；
	// compiler 是一次性 emit、无下游 pass，故在各写入点自己查 nameCase。
	// 基础类型（int/string…）不在表里，查不到原样返回。
	elemType = e.pubType(elemType)

	// 逃逸判断只发生在组件 props 边界，且只看两个量（对齐 syntax.nodeHasItemInCompProps）：
	//  量① 目标字段是不是 sig（直接查 AST 组件契约表，无需猜）；
	//  量② 传进来的值是不是 item 信号（表达式是否提到 item 参数）。
	// item 进 sig 字段 = 信号传信号，透传保鲜，不算逃逸；进普通字段 = 求值成死值，逃逸。
	escaped := e.itemEscapesForFront(rBody, paramName)

	// 零装箱快路径：从 key lambda body 沿 `.field` 链推断具体 K，且 elemType 与 K
	// 都 comparable 时，用 ForGetterOfSignalTyped[T,K]（key 返回具体 K 而非 any），
	// 对齐 syntax.inferForKeyType + isComparableType。任一环节推不出即回退通用版。
	factory := "ForGetterOfSignal"
	typedKeyType := ""
	keyRetType := "any"
	if escaped {
		factory = "ForGetterOf"
	} else if keyLambda != "" {
		kParams, kBody, kOK := parseJsxForLambda(keyLambda)
		kName, kTypeSrc := paramName, elemTypeSrc
		if kOK {
			if kParams.name != "" {
				kName = kParams.name
			}
			if kParams.typ != "" {
				kTypeSrc = kParams.typ
			}
		}
		if kOK {
			if kt := e.inferForKeyTypeFront(kBody, kName, kTypeSrc); kt != "" &&
				e.isComparableTypeFront(kt, 0) && e.isComparableTypeFront(elemTypeSrc, 0) {
				factory = "ForGetterOfSignalTyped"
				typedKeyType = e.pubType(kt)
				keyRetType = typedKeyType
			}
		}
	}

	var b strings.Builder
	b.WriteString("scene.")
	b.WriteString(factory)
	b.WriteString("[")
	b.WriteString(elemType)
	if typedKeyType != "" {
		b.WriteString(",")
		b.WriteString(typedKeyType)
	}
	b.WriteString("](")

	// each getter: func() []T { return <each> }；sig 读补 () 由 jsxExprText 处理。
	b.WriteString("func() []")
	b.WriteString(elemType)
	b.WriteString(" {return ")
	b.WriteString(e.jsxExprText(eachExpr, ctxNode))
	b.WriteString("},")

	// key getter: 无 key 为 nil；有则 func(name T) K { return body }。
	if keyLambda == "" {
		b.WriteString("nil")
	} else {
		kParams, kBody, kOK := parseJsxForLambda(keyLambda)
		kName, kType := paramName, elemType
		if kOK {
			if kParams.name != "" {
				kName = kParams.name
			}
			if kParams.typ != "" {
				kType = e.pubType(kParams.typ)
			}
		}
		b.WriteString("func(")
		b.WriteString(kName)
		b.WriteString(" ")
		b.WriteString(kType)
		b.WriteString(") ")
		b.WriteString(keyRetType)
		b.WriteString(" {return ")
		b.WriteString(e.jsxExprText(kBody, ctxNode))
		b.WriteString("}")
	}
	b.WriteString(",")

	// render getter: 常规 func(param func() T)（item 信号化，读补 ()）；
	// 逃逸 func(param T)（值快照，读不补 ()；整项重建取新值）。对齐 syntax.forTokens。
	b.WriteString("func(")
	b.WriteString(paramName)
	if !escaped {
		b.WriteString(" func() ")
	} else {
		b.WriteString(" ")
	}
	b.WriteString(elemType)
	b.WriteString(") *scene.Instance {return ")
	// 进入 render body：非逃逸登记 item 为信号参数（读补 ()）；逃逸时清空，
	// 让 item 读保持值快照。保存旧值支持嵌套 For。
	oldItem := e.forItemParam
	if escaped {
		e.forItemParam = ""
	} else {
		e.forItemParam = paramName
	}
	bodyParam := paramName
	if escaped {
		bodyParam = "" // 逃逸：jsxForRenderBody 裸 token 也不补 ()
	}
	b.WriteString(e.jsxForRenderBody(rBody, bodyParam, ctxNode))
	e.forItemParam = oldItem
	b.WriteString("}")
	b.WriteString(")")
	return b.String()
}

// inferForElemType 从 each 表达式推断切片元素类型：
// 查根标识符的绑定类型（TSlice → Elem[0]；sig 的 Signal[[]T] → 拆包再取 Elem）。
// 无法判定时返回空串（调用方降级 any）。
func (e *Emitter) inferForElemType(eachExpr string, ctxNode *Node) string {
	root := rootIdentOf(eachExpr)
	if root == "" || e.ctx.resolver == nil {
		return ""
	}
	bind := e.ctx.resolver.LookupFrom(ctxNode, root)
	if bind == nil {
		return ""
	}
	t := bind.Type
	// sig 变量类型被包成 Signal[[]T]：拆一层泛型取内层切片。
	if t.Kind == TGeneric && len(t.Elem) > 0 {
		t = t.Elem[0]
	}
	if t.Kind == TSlice && len(t.Elem) > 0 {
		return t.Elem[0].String()
	}
	return ""
}

// rootIdentOf 取表达式根标识符（each 可能是 xs / xs() / xs[0] / xs.field）。
func rootIdentOf(expr string) string {
	s := strings.TrimSpace(expr)
	if s == "" {
		return ""
	}
	i := 0
	for i < len(s) && (s[i] == '_' || s[i] >= 'a' && s[i] <= 'z' || s[i] >= 'A' && s[i] <= 'Z' || (i > 0 && s[i] >= '0' && s[i] <= '9')) {
		i++
	}
	return s[:i]
}

// jsxForRenderBody 降级 render lambda 的 body：body 是含 JSX 的表达式源码，
// 用 syntax.Lexer token 化，JSX token 递归走 emitJsx 降级，其余 token 原样保序
// （item 读取走 sig 化语义：paramName 作为 item getter 参数，读它需补 ()）。
func (e *Emitter) jsxForRenderBody(body, paramName string, ctxNode *Node) string {
	toks := syntaxapi.New(body).AllTokens()
	var b strings.Builder
	for ti, t := range toks {
		if t.Kind == syntaxapi.EOF {
			continue
		}
		if t.Kind == syntaxapi.JSX {
			// 嵌套 render body JSX：建树 + 递归降级（item sig 读补 ()）。
			sub := parseJsxTree(t.Text)
			if sub == nil {
				b.WriteString(t.Text)
				continue
			}
			b.WriteString(e.jsxNodeExpr(sub, ctxNode))
			continue
		}
		if t.Kind == syntaxapi.Ident && t.Text == paramName {
			// item 参数 sig 化：读 u → u()（对齐 syntax.forItemParam 改写）。
			// 源码若已显式写了 u()（item 是 func() T 的取值调用），不再补 ()，
			// 否则产出 u()()（值类型不可调用）。
			if nextTokenText(toks, ti) == "(" {
				b.WriteString(paramName)
			} else {
				b.WriteString(paramName)
				b.WriteString("()")
			}
			continue
		}
		if t.Kind == syntaxapi.Space || t.Kind == syntaxapi.Newline || t.Kind == syntaxapi.Comment {
			continue
		}
		b.WriteString(t.Text)
	}
	return strings.TrimSpace(b.String())
}

// jsxNodeExpr 把一个 JsxNodeI 降级成 scene.Render 或 ForGetter 表达式（不依赖主 AST 节点）。
// 供 render body 内嵌 JSX 复用；与 emitJsx 同构但少了 NJsx 叶子包裹。
func (e *Emitter) jsxNodeExpr(node JsxNodeI, ctxNode *Node) string {
	if node == nil {
		return "nil"
	}
	if node.ElemName() == "For" {
		return e.jsxForGetter(node, ctxNode)
	}
	// 根是复合组件（如 render body 直接写 <Item .../>）：走组件调用
	// （对齐 syntax.genSceneExpr 的 component 分支与 emitJsx 入口）。
	if node.IsComponent() {
		return e.jsxCompCall(node, ctxNode)
	}
	var ops []jsxSceneOp
	var getters []jsxSceneGetter
	slot := 0
	e.walkJsxScene(node, &ops, &getters, &slot, ctxNode)
	var b strings.Builder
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
	return b.String()
}

// isComparableGoType 报告类型文本是否为可安全用于 For key 的 comparable 类型。
// 保守白名单：基础可比较类型 + 指针/通道。复杂 struct/接口/切片/map 一律返回 false
// （回退 ForGetterOfSignal[T]，对齐 compiler 的保守策略）。
func isComparableGoType(t string) bool {
	s := strings.TrimSpace(t)
	switch s {
	case "bool", "string", "int", "int8", "int16", "int32", "int64",
		"uint", "uint8", "uint16", "uint32", "uint64", "uintptr",
		"byte", "rune", "float32", "float64", "complex64", "complex128":
		return true
	}
	if strings.HasPrefix(s, "*") || strings.HasPrefix(s, "chan ") ||
		strings.HasPrefix(s, "<-chan") || strings.HasPrefix(s, "chan<-") {
		return true
	}
	return false
}

// itemEscapesForFront 检测 render body 里 item 参数是否"逃逸"进组件 props。
// 对齐 syntax.nodeHasItemInCompProps，判断只看两个量：
//   - 量② value：属性表达式是否提到 item（exprMentionsIdentFront）——值是不是 item 信号；
//   - 量① field：该 props 字段是不是 sig（查 AST 组件契约 CompContract）——目标能不能保鲜。
//
// item 进 sig 字段（两量都为真）= 信号传信号，透传保鲜，不算逃逸；
// item 进普通字段（value 真、field 假）= 立即求值成死字符串，逃逸，回退值快照。
// 字段契约未知（无 CompContract）时保守按普通字段处理。
func (e *Emitter) itemEscapesForFront(body, param string) bool {
	if param == "" {
		return false
	}
	root := parseJsxTree(body)
	return e.jsxNodeItemEscapes(root, param)
}

func (e *Emitter) jsxNodeItemEscapes(node JsxNodeI, param string) bool {
	if node == nil {
		return false
	}
	if node.IsComponent() {
		// 组件名取末段（对齐 compiler 取 compName 末段查 ctx.comps）。
		name := node.ElemName()
		if i := strings.LastIndex(name, "."); i >= 0 {
			name = name[i+1:]
		}
		cc := compContract(e.ctx.comps, name)
		for _, a := range node.ElemAttrs() {
			// 量②：值里是否提到 item（只认 expr 属性，与 compiler 一致）。
			if a.Kind != JsxAttrExpr || !exprMentionsIdentFront(a.Value, param) {
				continue
			}
			// 量①：目标字段是不是 sig。sig 字段本身就保鲜，不算逃逸。
			if cc != nil && isSigProp(cc, a.Name) {
				continue
			}
			return true
		}
	}
	for _, c := range node.ElemChildren() {
		switch c.Kind {
		case JsxChildElement:
			if e.jsxNodeItemEscapes(c.Node, param) {
				return true
			}
		case JsxChildCond:
			if c.Cond == nil {
				continue
			}
			for _, br := range c.Cond.Branches {
				for _, ch := range br.Children {
					if ch.Kind == JsxChildElement && e.jsxNodeItemEscapes(ch.Node, param) {
						return true
					}
				}
			}
		}
	}
	return false
}

// pubType 对类型名做 pub 降级（对齐 compiler 下游 caseMap token pass）：
// 已在 nameCase 里的（大写非 pub → p_X，小写 pub → X）替换，其余（基础类型/
// 未声明名/带括号复合类型）原样。compiler 一次性 emit 无下游 pass，需在此自做。
func (e *Emitter) pubType(name string) string {
	n := strings.TrimSpace(name)
	if mapped, ok := e.ctx.nameCase[n]; ok {
		return mapped
	}
	return n
}

// inferForKeyTypeFront 从 <For key={...}> 的 body 推断具体 key 类型 K（对齐
// syntax.inferForKeyType）。只认「参数名(.字段)*」纯 selector 链：首 token 必须是
// kName，其后必须是 .Ident；每级用 Resolver.FieldBinding 沿链查字段声明类型。
// 任一环节查不到 / 非 selector / 落到 any 就返回 ""，调用方回退通用 func(T) any，
// 绝不误判导致生成的 Go 代码编译失败。
//
// 与 compiler 的差异：compiler 在局部 token 流查不到 struct 字段（声明在全局流），
// 故用全局 toks；compiler 直接读 AST resolver.fieldTable（key 为源码类型名），
// 因此传入的 kType 必须是未 pub 降级的源码名。
func (e *Emitter) inferForKeyTypeFront(kBody, kName, kTypeSrc string) string {
	var idxs []int
	bodyToks := syntaxapi.New(kBody).AllTokens()
	for i, t := range bodyToks {
		switch t.Kind {
		case syntaxapi.Space, syntaxapi.Comment, syntaxapi.Newline, syntaxapi.EOF:
			continue
		}
		idxs = append(idxs, i)
	}
	if len(idxs) == 0 || bodyToks[idxs[0]].Text != kName {
		return ""
	}
	base := strings.TrimSpace(kTypeSrc)
	for p := 1; p < len(idxs); {
		if bodyToks[idxs[p]].Text != "." {
			return ""
		}
		p++
		if p >= len(idxs) || bodyToks[idxs[p]].Kind != syntaxapi.Ident {
			return ""
		}
		field := bodyToks[idxs[p]].Text
		if e.ctx.resolver == nil {
			return ""
		}
		b := e.ctx.resolver.FieldBinding(base, field)
		if b == nil {
			return ""
		}
		ft := strings.TrimSpace(tiForBinding(b))
		if ft == "" {
			return ""
		}
		base = strings.TrimSpace(strings.TrimPrefix(ft, "*"))
		p++
	}
	if base == "" || base == "any" || base == "interface{}" {
		return ""
	}
	return base
}

// isComparableTypeFront 报告源码类型文本 t 是否满足 Go comparable 约束（对齐
// syntax.isComparableType）。比 isComparableGoType 多一步：具名类型查 resolver
// 的 struct 字段表，递归判定每个字段——这样 `type User struct{id int; name string}`
// 能被认出 comparable，从而打开 For key 的零装箱快路径。查不到声明 / map / slice /
// func / interface / any 一律 false（保守回退，绝不误切导致编译失败）。
func (e *Emitter) isComparableTypeFront(t string, depth int) bool {
	if depth > 8 {
		return false
	}
	s := strings.TrimSpace(t)
	if s == "" {
		return false
	}
	// 基础可比较类型 / 指针 / channel / 数组：现有白名单已覆盖前两类。
	if isComparableGoType(s) {
		return true
	}
	if strings.HasPrefix(s, "[") {
		close := strings.Index(s, "]")
		if close <= 0 {
			return false
		}
		return e.isComparableTypeFront(s[close+1:], depth+1)
	}
	// map / func / interface / anonymous struct / any / error：不可比较。
	if strings.HasPrefix(s, "map[") || strings.HasPrefix(s, "func(") ||
		strings.HasPrefix(s, "interface{") || strings.HasPrefix(s, "struct{") ||
		strings.HasPrefix(s, "struct {") || s == "any" || s == "error" {
		return false
	}
	// 具名类型（含限定名末段）：查 struct 字段表，递归每个字段。
	name := s
	if i := strings.LastIndex(name, "."); i >= 0 {
		name = name[i+1:]
	}
	if e.ctx.resolver == nil {
		return false
	}
	fields := e.ctx.resolver.fieldTable[name]
	if len(fields) > 0 {
		for _, b := range fields {
			ft := tiForBinding(b)
			if ft == "" || !e.isComparableTypeFront(ft, depth+1) {
				return false
			}
		}
		return true
	}
	// 具名底层类型（type ID int / type ID = int / type IDs []int）：查底层声明递归，
	// 对齐 syntax.isComparableType 找到 type 声明后取底层类型文本再递归。
	if under := e.ctx.resolver.typeUnderlying[name]; under != "" && under != s {
		return e.isComparableTypeFront(under, depth+1)
	}
	return false
}

// exprMentionsIdentFront 判断表达式源码里是否出现标识符 name（对齐 syntax.exprMentionsIdent）。
func exprMentionsIdentFront(expr, name string) bool {
	for _, t := range syntaxapi.New(expr).AllTokens() {
		if t.Kind == syntaxapi.Ident && t.Text == name {
			return true
		}
	}
	return false
}
