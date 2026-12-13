// emit_infer.go —— 省略返回类型的递归推断 + 联合类型参数收集。
// 从 emit_core.go 按特性机械拆分，函数体逐字不变。
package compiler

import "strings"

// emitFuncInferredReturn 处理省略返回类型的函数声明：把 FuncView.InferredReturn
// 推断出的类型文本插到参数表之后、函数体之前（对齐 syntax.transformFuncReturnInfer
// 在 ')' 后插入返回类型的效果）。没有推断结果或本就有显式结果时返回 false 交给默认递归。
func (e *Emitter) emitFuncInferredReturn(n *Node, b *strings.Builder) bool {
	if n.Kind != NFunc || !n.FuncNeedsReturnInfer {
		return false
	}
	v, ok := n.View.(*FuncView)
	if !ok || v == nil || v.Results != nil || !known(v.InferredReturn) {
		return false
	}
	ret := v.InferredReturn.String()
	// 多返回值：内部 Text 是 "int,string"（Elem 承载各项），emit 成 Go 需加括号
	// 并以 ", " 分隔（对齐 syntax.joinResultParts），否则 `func pair() int,string` 非法。
	if v.InferredReturn.Kind == TUnknown && len(v.InferredReturn.Elem) > 1 && !strings.HasPrefix(ret, "(") {
		parts := make([]string, 0, len(v.InferredReturn.Elem))
		for _, t := range v.InferredReturn.Elem {
			parts = append(parts, t.String())
		}
		ret = "(" + strings.Join(parts, ", ") + ")"
	}
	ret = e.coerceTypeName(ret)
	if ret == "" {
		return false
	}
	// 定位参数表括号节点；在其后插入推断类型。
	parenIdx := -1
	for i, c := range n.Children {
		if c.Kind == NParen {
			parenIdx = i
			break
		}
	}
	if parenIdx < 0 {
		return false
	}
	for i, c := range n.Children {
		if i == parenIdx+1 {
			b.WriteString(" ")
			b.WriteString(ret)
		}
		e.emitNode(c, b)
	}
	return true
}

// unionParam 是一个需要守卫的联合参数：名字叶 + 成员类型文本（如 "int|string"）。
type unionParam struct {
	name    *Node
	members string
}

// funcUnionParams 收集函数声明参数里的联合类型参数（含共享类型回填后的视图）。
func funcUnionParams(fn *Node) []unionParam {
	if fn == nil || fn.Kind != NFunc {
		return nil
	}
	v, ok := fn.View.(*FuncView)
	if !ok {
		return nil
	}
	var out []unionParam
	for _, p := range v.ParamsList {
		if p.Name == nil || p.Type == nil || p.Type.Kind != NUnion {
			continue
		}
		out = append(out, unionParam{name: p.Name, members: TypeText(p.Type)})
	}
	return out
}
