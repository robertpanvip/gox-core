// emit_jsx_comp.go —— JSX 复合组件 → OpComp + 组件调用 getter 降级。
//
// 两条路径（对齐 syntax.compCallTokens）：
//   - 强类型契约（component→props struct）：<Card n={42}/> → Card(CardProps{n:42})
//     其中 sig 字段按档位生成：透传(E 本身是 sig) / Computed(派生) / New(独立值)；
//   - 老式 scene.Props：Card(scene.Props{"n":func() any{return 42}})
//
// 大写 / 含 '.' 标签一律按组件库组件识别；组件名走 pub 改名（对齐 buildCaseMap）。
// 契约表由 emit_contract.go 从 AST 收集，跨文件由 ContractSnapshot 注入。
package compiler

import (
	"strconv"
	"strings"
)

// jsxCompCall 为一个复合组件节点生成完整组件调用表达式。
func (e *Emitter) jsxCompCall(node JsxNodeI, ctxNode *Node) string {
	name := node.ElemName()
	short := name
	if i := strings.LastIndex(short, "."); i >= 0 {
		short = short[i+1:]
	}

	// 组件调用名保留完整限定名（含命名空间前缀），对齐 syntax.componentNameTokens：
	// `widgets.ThemeProvider` 调用时写全名，只按最后一段 short 查契约表。
	// 每段走 pub 改名（未声明的段保持原样）；命名空间前缀通常是 import 别名，原样保留。
	parts := strings.Split(name, ".")
	for i, part := range parts {
		if mapped, ok := e.ctx.nameCase[part]; ok {
			parts[i] = mapped
		}
	}
	// 限定名末段的大小写还原：GX 源码里跨包组件名大小写混用（`<widgets.card>` /
	// `<widgets.Card>` 都可书写），但 Go 侧跨包引用必须写导出名（`widgets.Card`）。
	// 仅当末段是小写开头、且前缀是已 import 的包别名时还原；本地组件（无 '.'）
	// 与私有小写名一律不动，避免误伤（对齐 emit_external.externalFieldName 口径）。
	qualShort := short
	if len(parts) >= 2 && isLowerStartFront(parts[len(parts)-1]) && e.ctx.importPkgs[parts[0]] {
		parts[len(parts)-1] = upperFirst(parts[len(parts)-1])
		qualShort = parts[len(parts)-1]
	}
	callName := strings.Join(parts, ".")

	// 强类型契约查询候选名（按优先级）：
	//   1) 完整限定名 callName（widgetsA.Card）——QualifyImportedSnapshot 注入的
	//      跨包契约 key；两个包导出同名 Card 时靠它精确区分，不串契约；
	//   2) 还原后的导出短名 qualShort（Card）——兼容兄弟文件契约/旧快照的裸导出名 key；
	//   3) 书写短名 short（card / Card）——本地同包组件。
	cc := (*CompContract)(nil)
	lookupName := short
	if strings.Contains(name, ".") {
		if cc = compContract(e.ctx.comps, callName); cc != nil {
			lookupName = callName
		}
	}
	if cc == nil && qualShort != short {
		cc = compContract(e.ctx.comps, qualShort)
		lookupName = qualShort
	}
	if cc == nil {
		cc = compContract(e.ctx.comps, short)
		lookupName = short
	}
	// 强类型契约路径。若本文件已声明同名组件且首参类型与契约 propsType 不一致，
	// 说明该契约来自兄弟文件的同名组件（如本文件 Card(scene.Props) 而兄弟
	// Card(CardProps)），应回退 scene.Props（对齐 compiler:collectCompContracts
	// 只认本文件可解析的 struct 契约）。
	if cc != nil {
		if localParam := e.ctx.localCompParams[lookupName]; localParam != "" {
			base := cc.PropsType
			if i := strings.LastIndex(base, "."); i >= 0 {
				base = base[i+1:]
			}
			lp := localParam
			if i := strings.LastIndex(lp, "."); i >= 0 {
				lp = lp[i+1:]
			}
			if lp != base {
				return e.jsxCompCallProps(callName, node, ctxNode)
			}
		}
		return e.jsxCompCallTyped(callName, cc, node, ctxNode)
	}
	// 老式 scene.Props 路径。
	return e.jsxCompCallProps(callName, node, ctxNode)
}

// jsxCompCallProps 生成老式 scene.Props getter-map 组件调用。
func (e *Emitter) jsxCompCallProps(callName string, node JsxNodeI, ctxNode *Node) string {
	var b strings.Builder
	b.WriteString(callName)
	b.WriteString("(scene.Props{")
	for _, a := range node.ElemAttrs() {
		b.WriteString(strconv.Quote(a.Name))
		b.WriteString(":")
		switch a.Kind {
		case JsxAttrBool:
			b.WriteString("true")
		case JsxAttrString:
			b.WriteString(jsxNormalizeStringLit(a.Value))
		case JsxAttrExpr:
			b.WriteString("func() any{return ")
			b.WriteString(e.jsxExprText(a.Value, ctxNode))
			b.WriteString("}")
		}
		b.WriteString(",")
	}
	if len(node.ElemChildren()) > 0 {
		b.WriteString(`"children":func() any{return `)
		b.WriteString(e.jsxCondBranchScene(node.ElemChildren(), ctxNode))
		b.WriteString("},")
	}
	b.WriteString("})")
	return b.String()
}

// jsxCompCallTyped 生成强类型组件调用：Card(CardProps{字段:值,...})。
// 组件名/类型名都做 pub 降级；字段名按 JSX→struct 字段映射（kebab/snake→书写名）。
func (e *Emitter) jsxCompCallTyped(callName string, cc *CompContract, node JsxNodeI, ctxNode *Node) string {
	typeName := cc.PropsType
	if mapped, ok := e.ctx.nameCase[typeName]; ok {
		typeName = mapped
	}
	// 收集显式字段（kebab/snake → 书写名），供缺失字段补全与 genD mask 用。
	seen := map[string]bool{}
	for _, a := range node.ElemAttrs() {
		seen[matchCompField(cc, a.Name)] = true
	}

	// 计算 genD 位分配：有默认值的普通字段（非 sig）按声明序分配 bit（对齐
	// syntax.applyLayout）。≥6 个才走 genD 包装，定义由 struct 所在文件产出。
	type applySlot struct{ name, def string }
	var slots []applySlot
	for _, f := range cc.Order {
		def, has := cc.Defaults[f]
		if !has || cc.Fields[f].Sig {
			continue
		}
		slots = append(slots, applySlot{name: f, def: def})
	}
	useGenD := len(slots) >= 6

	var b strings.Builder
	b.WriteString(callName)
	b.WriteString("(")
	if useGenD {
		b.WriteString(e.ctx.emittedTypeName("genD" + typeName))
		b.WriteString("(")
	}
	b.WriteString(typeName)
	b.WriteString("{")
	for _, a := range node.ElemAttrs() {
		field := matchCompField(cc, a.Name)
		b.WriteString(e.ctx.emittedTypeName(field))
		b.WriteString(":")
		b.WriteString(e.jsxPropValue(cc, a, ctxNode))
		b.WriteString(",")
	}
	if len(node.ElemChildren()) > 0 {
		// children 字段名按契约实际书写名输出：同包私有字段是 children（小写），
		// 跨包组件库字段是 Children（pub 导出）。用 matchCompField 兼容两者。
		childField := matchCompField(cc, "children")
		b.WriteString(e.ctx.emittedTypeName(childField))
		b.WriteString(":")
		// 强类型路径 children 直接是 scene.Render 表达式（对齐 syntax.compCallTyped
		// 的 wrap #frag + genSceneExpr），不包 func() any getter。
		b.WriteString(e.jsxCondBranchScene(node.ElemChildren(), ctxNode))
		b.WriteString(",")
	}
	// 补全缺失字段（按声明顺序，对齐 syntax.transformObjectLitsWithContracts）：
	//   - sig 字段有默认值 → Signal.New(expr)（透传 getter 已由显式属性处理）；
	//   - 普通字段有默认值 → genD 模式交给 mask（不内联），否则内联 expr。
	for _, f := range cc.Order {
		if seen[f] {
			continue
		}
		def, has := cc.Defaults[f]
		if !has {
			continue
		}
		// 普通默认字段在 genD 模式下完全不进字面量（值由 genD 按 mask 填），
		// 对齐 compiler「普通默认字段不内联到字面量」。
		if !cc.Fields[f].Sig && useGenD {
			continue
		}
		b.WriteString(e.ctx.emittedTypeName(f))
		b.WriteString(":")
		if cc.Fields[f].Sig {
			e.ctx.needSignalImport()
			b.WriteString(e.ctx.signalPrefix())
			b.WriteString(".New(")
			b.WriteString(def)
			b.WriteString(")")
		} else {
			b.WriteString(def)
		}
		b.WriteString(",")
	}
	b.WriteString("}")
	if useGenD {
		mask := uint64(0)
		for i, s := range slots {
			if seen[s.name] {
				mask |= uint64(1) << uint(i)
			}
		}
		b.WriteString(",")
		b.WriteString(strconv.FormatUint(mask, 10))
		b.WriteString(")")
	}
	b.WriteString(")")
	return b.String()
}

// jsxPropValue 生成组件属性值文本：sig 字段走三档分档，普通字段按字面/expr 生成。
func (e *Emitter) jsxPropValue(cc *CompContract, a JsxAttr, ctxNode *Node) string {
	if !isSigProp(cc, a.Name) {
		switch a.Kind {
		case JsxAttrBool:
			return "true"
		case JsxAttrString:
			return jsxNormalizeStringLit(a.Value)
		case JsxAttrExpr:
			// 箭头函数识别成 NLambda 走 emitLambda（与普通函数同路）；首参类型取
			// 建树期旁挂的 handler 契约 ValueType。非函数表达式仍走 token 流。
			return e.jsxExprTextHint(a.Value, ctxNode, jsxPropHandlerParamType(a.ValueType))
		}
		return "nil"
	}
	// sig 字段：按来源分档。
	sigField := matchCompField(cc, a.Name)
	cf := cc.Fields[sigField]
	T := cf.Type
	if T == "" {
		T = "any"
	}
	return e.jsxSigFieldValue(T, a, ctxNode)
}

// jsxSigFieldValue 按 compiler 档位表生成 sig 字段的 Signal[T] 值：
//   - 档1 透传：表达式本身就是单个 sig getter（裸 sig 变量 / for item / sig 字段链读）→ getter 本身；
//   - 档2 派生：表达式内部含任意 sig 读，但整体不是单个 getter → Signal.Computed(func() T { return <改写 expr> })；
//   - 档3 独立值：表达式内完全没有 sig 读 → Signal.New(<改写 expr>)。
//
// 判定唯一依据是 AST Binding（评审 P1-A）：把插值文本 parseExpr 成子树、投影 View、
// 用主树 Resolver 回填标识符绑定，再遍历节点读 Bind.IsSig()。不再用 Token 文本扫描
// 或字符串规则猜测 sig 来源——后者会把 u.getTitle() 这类普通方法误判成透传，也会
// 因 selector 字段不在词法作用域而漏判 u.title + "!" 的响应式依赖。
func (e *Emitter) jsxSigFieldValue(T string, a JsxAttr, ctxNode *Node) string {
	// 静态字面量属性（string/bool）恒为独立值档。
	if a.Kind == JsxAttrString {
		e.ctx.needSignalImport()
		return e.ctx.signalPrefix() + ".New(" + jsxNormalizeStringLit(a.Value) + ")"
	}
	if a.Kind == JsxAttrBool {
		// 布尔 sig 属性（`dot` 无值写法）的 Value 为空串，真值是 true；
		// 不能用 a.Value（否则产出 signal.New() 空参非法调用）。
		e.ctx.needSignalImport()
		return e.ctx.signalPrefix() + ".New(true)"
	}
	expr := a.Value
	trim := strings.TrimSpace(expr)
	// 改写后的表达式（sig 读补 ()、item 补 ()、pub 改名）——仅用于档2/档3 的生成。
	rewritten := e.jsxExprText(expr, ctxNode)

	info := e.jsxSigExprInfo(trim, ctxNode)

	// 档1 透传：表达式整体就是单个 sig getter。透传值须与 sig 字段的 Signal[T] 类型
	// 一致；改写后文本即 getter 调用（裸 sig 变量已补 ()、for item 已补 ()）。
	if info.pureGetter != "" {
		return info.pureGetter
	}

	// 档2 派生：表达式内部存在 sig 读取（含混合表达式、多 sig 字段、嵌套 selector）。
	if info.hasSigRead {
		e.ctx.needSignalImport()
		return e.ctx.signalPrefix() + ".Computed(func() " + T + " {return " + rewritten + "})"
	}
	// 档3：纯字面量/普通表达式（含普通方法调用 u.getTitle()，它不是 sig getter）。
	e.ctx.needSignalImport()
	return e.ctx.signalPrefix() + ".New(" + rewritten + ")"
}

// jsxSigExprInfo 是 sig 属性表达式的 AST 判定结果：
//   - hasSigRead：表达式子树里是否存在任意 sig 读取（决定档2 vs 档3）。
//   - pureGetter：表达式整体恰为单个 sig getter 时的 getter 文本（档1 透传）；空串表示不是纯 getter。
//
// 判定全程走 AST + Binding：
//  1. parseExprFragmentForJsx 把插值文本解析成表达式子树（与整文件同口径）；
//  2. annotate 投影 SelectorView / CallView 等强类型视图；
//  3. 用主树 Resolver.LookupFrom(ctxNode, name) 为每个标识符回填绑定（遮蔽/跨包同口径）；
//  4. 遍历节点：selector 尾段查 FieldBinding(typeNameOf(base), field).IsSig()，
//     裸标识符读 node.Bind.IsSig()，for item 参数按 e.forItemParam 识别。
type jsxSigInfo struct {
	hasSigRead bool
	pureGetter string
}

func (e *Emitter) jsxSigExprInfo(expr string, ctxNode *Node) jsxSigInfo {
	var out jsxSigInfo
	if strings.TrimSpace(expr) == "" {
		return out
	}
	frag := parseExprFragmentForJsx(expr)
	if frag == nil {
		return out
	}
	annotate(frag)
	// 回填绑定：与 jsxFuncViaAst 的 bindCtx 同口径——用主树作用域解析标识符。
	// selector 尾段字段名不应按词法名回填（字段不在作用域里），留给下面的
	// FieldBinding 按类型精确判定；这里只回填"作为基/裸读"的标识符。
	r := e.ctx.resolver
	walk(frag, func(n *Node) bool {
		if n.Kind != NIdent || n.Name == "" || n.Bind != nil {
			return true
		}
		if n.Parent != nil {
			if sel, ok := n.Parent.View.(*SelectorView); ok && sel.Field == n {
				return true // 字段尾段：跳过词法回填，走类型绑定
			}
		}
		if b := r.LookupFrom(ctxNode, n.Name); b != nil {
			n.Bind = b
		}
		return true
	})

	// 收集 sig 读取事实。
	root := stripParenJsx(frag)
	// 统计有效读取节点数量：整个表达式若只有一个 sig 读且根节点就是它，才是纯 getter。
	// pureGetter 保存的是 getter 本身（Signal 对象），不带取值 ()——透传给 sig prop 的
	// 是 getter，交由组件内部订阅；这与档2 Computed 内部"读值要补 ()"是两回事。
	sigReads := 0
	var sigRootText string
	walk(frag, func(n *Node) bool {
		if n.Kind == NIdent && n.Name != "" {
			if e.forItemParam != "" && n.Name == e.forItemParam {
				sigReads++
				if n == root {
					sigRootText = n.Name // for item getter 本身
				}
				return true
			}
			if n.Bind != nil && n.Bind.IsSig() {
				sigReads++
				if n == root {
					sigRootText = n.Name // 裸 sig 变量 getter 本身（不补 ()）
				}
			}
			return true
		}
		if n.Kind == NSelector {
			if v, ok := n.View.(*SelectorView); ok && v.Field != nil {
				tn := r.typeNameOf(v.Base)
				if fb := r.FieldBinding(tn, v.Field.Name); fb != nil && fb.IsSig() {
					sigReads++
					if n == root {
						// 尾段字段名不在词法作用域，jsxExprText 不会给它补 ()；
						// 得到的是 getter 文本 u.title（pub/大小写改写仍生效）。
						sigRootText = e.jsxExprText(nodeFlatText(n), ctxNode)
					}
				}
			}
		}
		return true
	})
	out.hasSigRead = sigReads > 0
	// 纯 getter：根节点本身是 sig 读，且整棵树只有这一个 sig 读、无运算包裹。
	// root 为 NCall 且唯一 sig 读是其 callee（sigvar() / u.title() 形态）时也视作纯 getter，
	// 此时透传的是剥掉 () 的 getter 本身。
	if sigRootText == "" && root.Kind == NCall {
		if v, ok := root.View.(*CallView); ok && v.Callee != nil {
			if v.Callee.Kind == NIdent && v.Callee.Bind != nil && v.Callee.Bind.IsSig() {
				sigReads = 1
				sigRootText = v.Callee.Name
			} else if v.Callee.Kind == NSelector {
				if sv, ok := v.Callee.View.(*SelectorView); ok && sv.Field != nil {
					tn := r.typeNameOf(sv.Base)
					if fb := r.FieldBinding(tn, sv.Field.Name); fb != nil && fb.IsSig() {
						sigReads = 1
						sigRootText = e.jsxExprText(nodeFlatText(sv.Base)+"."+sv.Field.Name, ctxNode)
					}
				}
			}
		}
	}
	if sigRootText != "" && sigReads == 1 {
		out.pureGetter = sigRootText
	}
	return out
}

// stripParenJsx 剥掉表达式最外层的括号节点（NParen），返回实际根节点。
// NParen 的 Children 形如 '(' + 内容 + ')'（含 trivia），取第一个表达式子节点即内容根。
func stripParenJsx(n *Node) *Node {
	for n != nil && n.Kind == NParen {
		var inner *Node
		for _, c := range n.Children {
			if c.Kind == NTrivia || c.Kind == NPunct {
				continue
			}
			inner = c
			break
		}
		if inner == nil {
			return n
		}
		n = inner
	}
	return n
}

// matchCompField 把 JSX 属性名映射到 props struct 的书写字段名（kebab/snake 容错）。
func matchCompField(cc *CompContract, name string) string {
	if _, ok := cc.Fields[name]; ok {
		return name
	}
	norm := func(s string) string {
		var b strings.Builder
		for _, r := range s {
			if r == '-' || r == '_' {
				continue
			}
			if r >= 'A' && r <= 'Z' {
				r += 'a' - 'A'
			}
			b.WriteRune(r)
		}
		return b.String()
	}
	target := norm(name)
	best := name
	for f := range cc.Fields {
		if norm(f) == target && (best == name || f < best) {
			best = f
		}
	}
	return best
}
