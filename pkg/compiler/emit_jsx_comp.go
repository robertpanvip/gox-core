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

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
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
//   - 档1 透传：表达式本身是 sig 源（item getter / sig 变量读 / sig 字段链）→ getter 本身；
//   - 档2 派生：表达式含 sig 读→ Signal.Computed(func() T { return <改写 expr> })；
//   - 档3 独立值：字面量/普通变量/其它→ Signal.New(<改写 expr>)。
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
	// 改写后的表达式（sig 读补 ()、item 补 ()、pub 改名）。
	rewritten := e.jsxExprText(expr, ctxNode)

	// 档1 透传：裸 item getter（forItemParam 单标识符）。
	if isGoIdentText(trim) && e.forItemParam != "" && trim == e.forItemParam {
		return trim
	}
	// 档1 透传：裸 sig 变量 `title`（GX 源码里 sig 读不写 ()）——传 getter 本身。
	if isGoIdentText(trim) {
		if b := e.ctx.resolver.LookupFrom(ctxNode, trim); b != nil && b.IsSig() {
			return trim
		}
	}
	// 档1 透传：单个 sig 变量读 `sigvar()` → 剥 ()，传 getter 本身。
	if m := sigCallIdent(trim); m != "" {
		if b := e.ctx.resolver.LookupFrom(ctxNode, m); b != nil && b.IsSig() {
			return m
		}
	}
	// 档1 透传：sig 字段链 `a.b()` / `u().name()`（改写后以 () 结尾且含 sig 段）
	// ——保守交给 Computed 也能保鲜，但若它恰好是单个 sig 链读则直通。
	if e.transparentSigChain(trim) {
		return rewritten
	}

	// 判断是否含 sig 读（决定档2 vs 档3）。
	if e.exprHasSigRead(expr, ctxNode) {
		e.ctx.needSignalImport()
		return e.ctx.signalPrefix() + ".Computed(func() " + T + " {return " + rewritten + "})"
	}
	// 档3：纯字面量/普通表达式。
	e.ctx.needSignalImport()
	return e.ctx.signalPrefix() + ".New(" + rewritten + ")"
}

// sigCallIdent 识别 `name()` 形态，返回 name；否则返回空。
func sigCallIdent(s string) string {
	if !strings.HasSuffix(s, "()") {
		return ""
	}
	inner := strings.TrimSpace(strings.TrimSuffix(s, "()"))
	if isGoIdentText(inner) {
		return inner
	}
	return ""
}

// transparentSigChain 判断表达式是否为单个 sig 字段链读（档1 透传）。
// 形态：ident.ident(...) 或 ident().ident()，且中间/末尾含 sig 段。保守起见
// 只认"整段是一条 selector 链、末尾带 ()"，含运算符/逗号的一律不算。
func (e *Emitter) transparentSigChain(s string) bool {
	if strings.ContainsAny(s, "+-*/%,!<>=&|?: ") {
		return false
	}
	toks := syntaxapi.New(s).AllTokens()
	var ids []string
	sawCall, sawDot := false, false
	for _, t := range toks {
		if t.Kind == syntaxapi.EOF || t.Kind == syntaxapi.Space || t.Kind == syntaxapi.Newline || t.Kind == syntaxapi.Comment {
			continue
		}
		if t.Kind == syntaxapi.Ident {
			ids = append(ids, t.Text)
			continue
		}
		if t.Text == "." {
			sawDot = true
		} else if t.Text == "(" || t.Text == ")" {
			sawCall = true
		} else {
			return false // 含运算符/其它符号，不是纯链读
		}
	}
	return sawDot && sawCall && len(ids) >= 2
}

// exprHasSigRead 判断表达式源码里是否含 sig 读（sig 变量读、item 读、或 sig 字段链）。
func (e *Emitter) exprHasSigRead(expr string, ctxNode *Node) bool {
	toks := syntaxapi.New(expr).AllTokens()
	for i, t := range toks {
		if t.Kind != syntaxapi.Ident {
			continue
		}
		if e.forItemParam != "" && t.Text == e.forItemParam {
			return true
		}
		if b := e.ctx.resolver.LookupFrom(ctxNode, t.Text); b != nil && b.IsSig() {
			// sig 变量：读它的值（后面通常跟 ()）；即便裸名也视为 sig 源。
			_ = i
			return true
		}
	}
	return false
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
