// emitter_jsx_comp.go —— JSX 复合组件 → OpComp + 组件调用 getter 降级。
//
// 对齐 compiler.jsxscene.compCallProps（老式 scene.Props 路径）：
//
//	<Card title="hi" n={42}/> → Card(scene.Props{"title":"hi","n":func() any{return 42}})
//
// 大写 / 含 '.' 标签一律按组件库组件识别（对齐用户口径）；组件名走 pub 改名
// （无 pub 的大写声明私有化为 p_A，对齐 compiler.buildCaseMap）。强类型组件契约
// （func Card(props CardProps)）的 compCallTyped 路径属后续切片，本文件先做通用
// scene.Props 形态，覆盖 if 分支 / For render body / 普通层级里的组件调用。
package frontast

import (
	"strconv"
	"strings"
)

// jsxCompCall 为一个复合组件节点生成完整组件调用表达式（raw getter）。
func (e *Emitter) jsxCompCall(node JsxNodeI, ctxNode *Node) string {
	name := node.ElemName()
	// 带 '.' 的限定名取末段作为组件名（对齐 compiler.compCallTokens）。
	short := name
	if i := strings.LastIndex(short, "."); i >= 0 {
		short = short[i+1:]
	}
	// pub 改名：书写名 → 产物名（只有声明了的无 pub 大写名才在 nameCase 中，
	// 未声明的组件名保持原样，对齐 compiler.buildCaseMap）。
	if mapped, ok := e.ctx.nameCase[short]; ok {
		short = mapped
	}

	var b strings.Builder
	b.WriteString(short)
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
	// children：组件子节点编成独立 Render 实例经 "children" 传入。
	if len(node.ElemChildren()) > 0 {
		b.WriteString(`"children":func() any{return `)
		b.WriteString(e.jsxCondBranchScene(node.ElemChildren(), ctxNode))
		b.WriteString("},")
	}
	b.WriteString("})")
	return b.String()
}
