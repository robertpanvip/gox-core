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
		b.WriteString(e.jsxExprTextEval(g.expr, ctxNode, g.valueType))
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
		key := syntaxapi.CamelToKebab(a.Name)
		// style={{...}}：对象字面量 → 强类型 <契约StyleType>{...} getter。
		// 对象识别 + 字段映射/值转换统一由 syntax.LowerStyleObj 一次完成（ok=false
		// 表示非对象字面量或含未知字段，落回下方普通属性路径）。类型名只读建树期
		// 旁挂的 a.ValueType（真相来自 runtime/scene 契约声明），不在 compiler 手写。
		if a.Name == "style" && a.Kind == JsxAttrExpr {
			typeName := a.ValueType // 建树期从具体节点 Props 契约识别并旁挂，如 "scene.Style"
			if text, ok := syntaxapi.LowerStyleObj(a.Value, typeName); ok {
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
			txt := syntaxapi.NormalizeText(c.Text)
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
	return e.jsxExprTextHintEx(text, ctxNode, paramHint, false)
}

// jsxExprTextEval 用于原生元素求值 getter（func() any{return expr}）：其中 sig
// 字段 selector 读必须补 () 取当前值。与组件 sig prop 三档（透传 getter 本身、
// Computed 内部）共用同一 token 改写逻辑，但用 evalSig 显式区分，避免靠 hasCall
// 这类文本启发式猜测——纯 props.size（两级 selector、无 '('）也必须补 ()。
func (e *Emitter) jsxExprTextEval(text string, ctxNode *Node, paramHint string) string {
	// 治本路径：把 {expr} parse 成真正的表达式子树，投影 View、用主树 resolver
	// 回填绑定（含 selector 尾段字段类型绑定），再走 emitNode —— sig selector 读
	// 由主路径 isSigSelectorRead 自动补 ()，与组件 sig prop 三档共用同一套 AST
	// + Binding 判定，彻底摆脱 token 流里 rawSeq/n>=2/hasCall 这类文本启发式。
	// 含箭头函数/函数字面量的插值由 jsxFuncViaAst 在 HintEx 内处理，这里只接管
	// 纯值/表达式插值，职责边界清晰、零交叉影响。
	if out, ok := e.jsxExprAstEval(text, ctxNode); ok {
		return out
	}
	return e.jsxExprTextHintEx(text, ctxNode, paramHint, true)
}

// jsxExprAstEval 把原生元素求值 getter 的插值文本走完整 AST 降级：
// parseExprFragmentForJsx → annotate（投影 SelectorView/CallView）→ 用主树 resolver
// 回填绑定 → emitNode。回填口径与主树 resolveRefs 一致：
//   - 裸标识符：LookupFrom(ctxNode, name)（遮蔽/跨作用域同口径）；
//   - selector 尾段字段：MemberBinding(typeNameOf(base), field)，让 isSigRef 命中 sig 字段；
//   - For item 参数：合成 sig 绑定（读补 ()），源码已显式写 o()（作为 Call callee）时不补。
//
// 只接管不含函数的纯表达式；含 lambda/func lit 时返回 false，交 jsxFuncViaAst。
// 任何一步解析失败也返回 false，回退 token 流兜底。
func (e *Emitter) jsxExprAstEval(text string, ctxNode *Node) (string, bool) {
	if strings.TrimSpace(text) == "" || e.ctx.resolver == nil {
		return "", false
	}
	frag := parseExprFragmentForJsx(text)
	if frag == nil {
		return "", false
	}
	// 含函数字面量的插值不在本路径职责内。
	hasFunc := false
	walk(frag, func(n *Node) bool {
		if n.Kind == NLambda || n.Kind == NFuncLit {
			hasFunc = true
		}
		return true
	})
	if hasFunc {
		return "", false
	}
	annotate(frag)
	r := e.ctx.resolver
	sigBind := &Binding{Name: "", Kind: BSig, Sig: true}
	sigReads := 0
	walk(frag, func(n *Node) bool {
		if n.Kind != NIdent || n.Name == "" || n.Bind != nil {
			return true
		}
		// selector 尾段字段：按 receiver 静态类型查成员表（与主树 resolveRefs 同口径）。
		if n.Parent != nil {
			if sel, ok := n.Parent.View.(*SelectorView); ok && sel.Field == n {
				// 显式调用 u.title() 的 callee 不绑定 sig，避免 emitNode 再补成 u.Title()()。
				if !jsxCalledCallee(n.Parent) {
					base := sel.Base
					if base != nil && base.Kind == NIdent && base.Bind == nil {
						if b := r.LookupFrom(ctxNode, base.Name); b != nil {
							base.Bind = b
						}
					}
					if base != nil {
						if b := r.MemberBinding(r.typeNameOf(base), n.Name); b != nil {
							n.Bind = b
							if b.Sig {
								sigReads++
							}
						}
					}
				}
				return true
			}
		}
		// For item getter：读它补 ()；源码已写 o()（本节点是 Call callee）时不补。
		if e.forItemParam != "" && n.Name == e.forItemParam {
			if !jsxCalledCallee(n) {
				n.Bind = sigBind
				sigReads++
			}
			return true
		}
		// 先解析绑定（含跨文件 packageSigs 兜底），再统一处理显式调用。
		var b *Binding
		if rb := r.LookupFrom(ctxNode, n.Name); rb != nil {
			b = rb
		} else if e.ctx.packageSigs[n.Name] {
			// 跨文件包级 sig：兄弟文件声明，本文件 resolver 查不到绑定。
			b = sigBind
		}
		if b != nil && b.IsSig() {
			sigReads++
			if jsxCalledCallee(n) {
				// 源码已写 count()：callee 钉成非 sig 占位，emitNode 不再补 ()，
				// 由 NCall 自身的括号完成调用。仍计 sigReads 以保留 AST 路径
				// （否则回退 token 路径会再次补 ()，问题依旧）。
				n.Bind = jsxPlainBind(n.Name)
			} else {
				n.Bind = b
			}
			return true
		}
		if b != nil {
			n.Bind = b
		}
		return true
	})
	// 无 sig 读的纯表达式走原 token 流：既有格式断言（如 "e . Label"、
	// "scene . Style { }"）依赖 token 间空格，AST 发射会改成紧凑格式。
	// 只有确实需要 sig 取值 () 的插值才用 AST 路径，把回归面压到最小。
	if sigReads == 0 {
		return "", false
	}
	var b strings.Builder
	e.emitNode(frag, &b)
	out := b.String()
	if strings.TrimSpace(out) == "" {
		return "", false
	}
	return out, true
}

// jsxPlainBind 返回非 sig 的占位绑定。用于把标识符钉成"普通引用"，阻止
// EmitCtx.isSigRef 在 Bind==nil 时回退 packageSigs 跨文件兜底误补 ()。
// 两类场景需要它：① 源码已显式写 count()（callee 不能再补一次）；
// ② JSX fragment 内的 lambda 参数/局部声明遮蔽了外层同名包级 sig。
func jsxPlainBind(name string) *Binding {
	return &Binding{Name: name, Kind: BVar}
}

// jsxCalledCallee 报告 n 是否作为某 NCall 的 callee（即源码显式写了 n(...)）。
// 用于避免给显式调用的 callee 再补 ()（sig 读调用化只补一次）。
func jsxCalledCallee(n *Node) bool {
	if n == nil || n.Parent == nil {
		return false
	}
	if cv, ok := n.Parent.View.(*CallView); ok && cv.Callee == n {
		return true
	}
	return false
}

// jsxExprTextHintEx 是 jsxExprTextHint / jsxExprTextEval 的共享实现。
// evalSig=true 时，按静态类型精确命中的 sig selector 读无条件补 ()。
func (e *Emitter) jsxExprTextHintEx(text string, ctxNode *Node, paramHint string, evalSig bool) string {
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
	for ti, t := range toks {
		if t.Kind == syntaxapi.EOF || t.Kind == syntaxapi.Space || t.Kind == syntaxapi.Newline || t.Kind == syntaxapi.Comment {
			continue
		}
		if t.Kind == syntaxapi.Ident {
			// <For> render body 的 item 参数是 func() T getter：读它必须补 ()，
			// 让子树 getter 登记对 item sig 的依赖（对齐 syntax.forItemParam）。
			if e.forItemParam != "" && t.Text == e.forItemParam {
				// 源码可能已显式写了 o()（For getter 约定里 item 是 func() T，
				// 取值需调用）。此时不能再补一次 ()，否则产出 o()()。
				if nextTokenText(toks, ti) == "(" {
					parts = append(parts, t.Text)
				} else {
					parts = append(parts, t.Text+"()")
				}
				rawSeq = append(rawSeq, t.Text)
				continue
			}
			if b := e.ctx.resolver.LookupFrom(ctxNode, t.Text); b != nil {
				mapped := t.Text
				// nameCase 是全局「书写名→产物名」映射，有两类映射必须区分对待：
				//  1) 大写提升（size → Size）：pub 小写字段的提升结果。同一书写名可能
				//     既是 pub 字段又是函数内局部变量（Avatar 里的 size），只有绑定到
				//     pub 声明时才应用，否则局部变量 size/label 会被错误大写。
				//  2) 小写降级（C_TEXT → p_C_TEXT）：大写无 pub 的私有声明（常量/变量/
				//     函数）。这类绑定恰恰【需要】应用 nameCase 才能降级为 p_ 名；
				//     若用 boundPub 门控一起挡掉，会产出未定义的裸 C_TEXT（见 vidpeek）。
				// 口径与主路径 identName/boundPrivateName 一致：大写提升需 pub，小写降级无条件。
				if m, ok := e.ctx.nameCase[t.Text]; ok {
					if isUpperStartName(m) {
						// 大写提升：仅 pub 绑定应用，防局部变量误大写。
						if b.Decl != nil && b.Decl.IsPub {
							mapped = m
						}
					} else {
						// 小写降级（p_ 前缀等）：私有声明本就该产出该名字。
						mapped = m
					}
				}
				// 源码已显式写 count() 时不再补 ()（与 AST 路径、forItem 参数同口径）。
				if b.IsSig() && nextTokenText(toks, ti) != "(" {
					mapped += "()"
				}
				parts = append(parts, mapped)
				rawSeq = append(rawSeq, t.Text)
				continue
			}
			// 跨文件兜底：本文件 resolver 查不到（由兄弟文件声明的顶层 const/var/func/sig）。
			// Go 同包共享符号表，这些名字合法可见；需按快照补 nameCase 降级与 sig 读 ()。
			// 只处理裸标识符（非 selector 右侧字段），遮蔽已达的局部名上面 LookupFrom 已命中。
			crossSelector := len(rawSeq) >= 2 && rawSeq[len(rawSeq)-1] == "."
			if !crossSelector {
				mapped := t.Text
				if m, ok := e.ctx.nameCase[t.Text]; ok {
					mapped = m
				}
				// 跨文件 sig 显式调用 count() 同样不补 ()。
				if e.ctx.packageSigs[t.Text] && nextTokenText(toks, ti) != "(" {
					mapped += "()"
				}
				parts = append(parts, mapped)
				rawSeq = append(rawSeq, t.Text)
				continue
			}
			// selector 大小写还原：selector 右侧小写字段须写 Go 导出名。
			// 口径对齐主路径 externalFieldName：左邻是 '.'、小写开头、不在 nameCase、
			// 且不是本文件私有字段（privateFields）→ upperFirst。
			// 旧判据只认「selector 根是 import 包别名」（pkg.fn），局部变量根漏转——
			// 如外部结构体字段 e.label（sniffer.Entry.Label）在 JSX 子节点/属性里
			// 被原样输出成 e.label，生成无法编译的 Go（见 jsx_external_field_test.go）。
			// 本文件私有字段（privateFields）保持书写：它们本就是小写可见，不可大写。
			mapped := t.Text
			n := len(rawSeq)
			_, isPrivate := e.ctx.privateFields[t.Text]
			// selector 右侧小写字段一律还原为 Go 导出名，除非它是本文件私有字段。
			// 不能再用 !hasNC 排除 nameCase 里的名字：本文件 pub 字段（如 card.gx 的
			// `pub padding`）书写名小写、nameCase[padding]=Padding，正是需要大写的对象；
			// 旧判据 `!hasNC` 会把它们错误排除，产出 props.padding 无法编译。
			// upperFirst 对已大写幂等，安全。
			isSelectorField := n >= 2 && rawSeq[n-1] == "."
			if !isPrivate && isLowerStartFront(t.Text) && isSelectorField {
				mapped = upperFirst(t.Text)
			}
			// 原生元素求值 getter（evalSig=true）里的 sig 字段 selector 读须补 ()
			// 取值——这是「读 sig 字段即解包」规则在 JSX attr/子节点上的落地，与是否
			// 含函数调用无关。纯 props.size（两级 selector）也必须补成 props.Size()。
			// 组件 sig prop 透传档走 jsxExprText（evalSig=false），内部刻意不补 ()，
			// 透传的是 getter 本身，故两条路径用 evalSig 显式分流，不再靠 hasCall 猜。
			// 按 base 静态类型精确查 Binding，避免同名普通字段（o.Value/f.Label）误伤。
			if evalSig && isSelectorField && n >= 2 &&
				e.jsxSelectorFieldIsSig(ctxNode, rawSeq[n-2], t.Text) {
				mapped += "()"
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
	// 用真正的 resolver 在 fragment 上建词法作用域：lambda 参数 / 函数字面量参数 /
	// 局部 var/sig 声明各归其作用域，内层遮蔽外层、兄弟作用域互不污染。
	// 过去用 jsxFragmentLocals 的扁平 map 收集整棵 fragment 的局部名，导致：
	//  ① 收集失误（parenthesized func lit 的 var 是散叶，收集不到）；
	//  ② 跨作用域污染（函数体内局部 count 把外层同名包级 sig 的引用也绑成局部变量，
	//     漏掉 sig 读 ()）。改为复用主树同一套 resolveTree，Scope/Lookup/遮蔽/声明名
	//     登记（declLeaves）全部走既有语义，不在此处叠加特殊规则。
	resolveTree(frag)
	// resolveTree 会对 fragment 内的 NLambda 跑 inferLambdaSemantics，但其新建的
	// inferEngine.funcsByName 只含 fragment 自身函数，看不到宿主/兄弟文件的无返回值
	// 函数声明；于是 `() => setThreads(4)` 这类调用会被 lambdaResultLiteralFallback
	// 把参数字面量 4 误推成返回类型 int，生成非法的 `func() int {return setThreads(4)}`。
	// 用同包无返回值函数清单把这类 lambda 的返回判定校正回 void（对齐旧版行为）。
	e.fixFragmentLambdaVoid(frag)
	// resolveRefs 对 fragment 内查不到的名字保持 Bind==nil——这些必然是外层作用域
	// （宿主函数局部 / 包级符号）的引用。这里只对它们回填外层 resolver 与 packageSigs；
	// 已被 fragment 词法作用域绑定的名字（含局部 var 的声明名与局部引用）保持不动。
	bindCtx := func(n *Node) {
		if n.Kind == NIdent && n.Name != "" && n.Bind == nil {
			if b := e.ctx.resolver.LookupFrom(ctxNode, n.Name); b != nil {
				n.Bind = b
			} else if e.ctx.packageSigs[n.Name] {
				// 跨文件包级 sig：兄弟文件声明，本文件 resolver 查不到绑定。
				n.Bind = &Binding{Name: n.Name, Kind: BSig, Sig: true}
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
			// lambda body 字段（LambdaBodyBlock/Expr）与 Children 中的子树是同一
			// 节点，上面的 resolveTree 已覆盖其中所有标识符。这里对 body 再投影/
			// 回填是幂等防御（bindCtx 有 Bind==nil 保护），保证 sig 写无论从字段
			// 还是 Children 取用都带 View/Bind。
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

// fixFragmentLambdaVoid 校正 fragment 内箭头函数的 void 返回判定。
// fragment 是 emit 期单独 parse 的临时树，resolveTree→InferTypes 为其新建的
// inferEngine.funcsByName 只含 fragment 自身函数，看不到宿主/兄弟文件的函数声明。
// 因此 body 顶层调用无返回值函数（如跨文件的 setThreads/pick/selectEp）时，
// lambdaBodyVoid 判不出 void，后续 lambdaResultLiteralFallback 会扫调用参数里的
// 字面量（setThreads(4) 的 4）误推成 int，生成 `func() int {return setThreads(4)}`
// 这类非法 Go。这里用同包无返回值函数清单把这些 lambda 校正回 void。
func (e *Emitter) fixFragmentLambdaVoid(frag *Node) {
	if len(e.ctx.packageVoidFuncs) == 0 {
		return
	}
	walk(frag, func(n *Node) bool {
		if n.Kind != NLambda || n.LambdaBlock || n.LambdaBodyExpr == nil {
			return true
		}
		be := n.LambdaBodyExpr
		if be.Kind != NCall {
			return true
		}
		cv, _ := be.View.(*CallView)
		if cv == nil || cv.Callee == nil || cv.Callee.Kind != NIdent {
			return true
		}
		if e.ctx.packageVoidFuncs[cv.Callee.Name] {
			n.LambdaResult = "void"
			n.LambdaResultType = namedType("void")
		}
		return true
	})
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

func jsxIsEventAttr(name string) bool {
	return len(name) > 2 && name[0] == 'o' && name[1] == 'n' && name[2] >= 'A' && name[2] <= 'Z'
}

// jsxHandlerFirstParamType 从 handler 类型文本取 func(...) 的首参类型；
// 解析不出返回 ""。这是两个 handler 参数查询共用的唯一解析核心。
func jsxHandlerFirstParamType(valueType string) string {
	s := strings.TrimSpace(valueType)
	if strings.HasPrefix(s, "func(") {
		if i := strings.IndexByte(s, ')'); i > 5 {
			return strings.TrimSpace(s[5:i])
		}
	}
	return ""
}

// jsxPropHandlerParamType 从组件 props 的 handler 类型文本取首参类型；
// 解析不出返回 ""（不猜默认类型，与原生事件属性的 scene.EventContext 默认不同）。
func jsxPropHandlerParamType(valueType string) string {
	return jsxHandlerFirstParamType(valueType)
}

// jsxHandlerParamType 从契约声明的 handler 类型文本取首参类型：
// "func(scene.EventContext)" → "scene.EventContext"；空/无法解析 → 默认 scene.EventContext。
func jsxHandlerParamType(valueType string) string {
	if p := jsxHandlerFirstParamType(valueType); p != "" {
		return p
	}
	return "scene.EventContext"
}

// nextTokenText 返回 toks 中 idx 之后第一个非空白/注释 token 的文本，越界返回空串。
// 用于判断 For item 参数后是否已显式写了 "("（即源码已有 o()）。
func nextTokenText(toks []syntaxapi.Token, idx int) string {
	for i := idx + 1; i < len(toks); i++ {
		t := toks[i]
		switch t.Kind {
		case syntaxapi.Space, syntaxapi.Newline, syntaxapi.Comment:
			continue
		}
		return t.Text
	}
	return ""
}

// jsxSelectorFieldIsSig 精确判断 base.field 里的 field 是否为 sig 字段。
// 走 resolver：先按 base 名字查其绑定静态类型，再按类型查 field 的 Binding.Sig。
// 避免用全局字段名字集合误伤同名的普通字段（o.Value / f.Label 等）。
func (e *Emitter) jsxSelectorFieldIsSig(ctxNode *Node, baseName, fieldName string) bool {
	if e.ctx.resolver == nil || baseName == "" || fieldName == "" {
		return false
	}
	b := e.ctx.resolver.LookupFrom(ctxNode, baseName)
	if b == nil {
		return false
	}
	typeName := derefTypeName(b.Type)
	if typeName == "" {
		return false
	}
	fb := e.ctx.resolver.FieldBinding(typeName, fieldName)
	return fb != nil && fb.Sig
}
