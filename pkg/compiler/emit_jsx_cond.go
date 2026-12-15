// emit_jsx_cond.go —— JSX if/else-if/else 属性指令 → scene.BranchGetter 降级。
//
// 对齐 compiler.jsxscene.branchGetterTokens：
//
//	scene.BranchGetter(
//	    func() int{ if <test0> {return 0}; if <test1> {return 1}; return <fallback> },
//	    func() *scene.Instance { return <branch0 子树> },
//	    ...
//	)
//
// if 指令在建树期由 foldJsxConds 聚合成 JsxCond（见 jsx_tree.go），指令属性已从
// 分支元素剔除（绝不作为普通属性/Props）。emit 只读该旁挂，selector 条件走
// jsxExprText（sig 读补 ()/pub 改名），分支子树递归 walkJsxScene 降级。
package compiler

import (
	"strconv"
	"strings"
)

// jsxCondGetter 为一个 JsxCond 生成完整的 scene.BranchGetter(...) 表达式（raw getter）。
func (e *Emitter) jsxCondGetter(cond *JsxCond, ctxNode *Node) string {
	if cond == nil || len(cond.Branches) == 0 {
		return "nil"
	}
	var b strings.Builder
	b.WriteString("scene.BranchGetter(func() int{")

	// selector：为每个有 test 的分支生成 if 链，返回其索引；else（test 空）不进链。
	for i, br := range cond.Branches {
		if br.Test == "" {
			continue
		}
		b.WriteString(" if ")
		b.WriteString(e.jsxExprText(br.Test, ctxNode))
		b.WriteString(" {return ")
		b.WriteString(strconv.Itoa(i))
		// Go 要求 if 的 '}' 与后续语句之间有分隔符；`{return 0}return -1`
		// 会被 go/parser 报 "expected ';', found 'return'"（语法闸门失败）。
		// 对齐 compiler.branchGetterTokens 用换行分隔（normGo 会丢弃换行，
		// 保持 token 对拍等价；不能加分号否则多一个 ';' token）。
		b.WriteString("}\n")
	}
	// 兜底：有 else 分支则返回其索引，否则 -1（渲染空）。
	fallback := "-1"
	for i, br := range cond.Branches {
		if br.Test == "" {
			fallback = strconv.Itoa(i)
			break
		}
	}
	b.WriteString("return ")
	b.WriteString(fallback)
	b.WriteString("}")

	// builders：每个分支一个 func() *scene.Instance { return <子树> }。
	for _, br := range cond.Branches {
		b.WriteString(",func() *scene.Instance {return ")
		b.WriteString(e.jsxCondBranchScene(br.Children, ctxNode))
		b.WriteString("}")
	}
	b.WriteString(")")
	return b.String()
}

// jsxCondBranchScene 把一个分支的 children 渲染成 scene.Render 表达式。
// 构造虚拟 #frag 元素承载分支子树，复用 walkJsxScene 生成 opcode——与
// compiler.branchGetterTokens 里 wrap := &jsxNode{name:"#frag",...} 同构。
func (e *Emitter) jsxCondBranchScene(children []JsxChild, ctxNode *Node) string {
	frag := &JsxNode{Name: "#frag", Children: children}
	var ops []jsxSceneOp
	var getters []jsxSceneGetter
	slot := 0
	e.walkJsxScene(frag, &ops, &getters, &slot, ctxNode)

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
