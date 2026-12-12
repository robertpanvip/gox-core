// emitter_lit_expect.go —— 匿名对象字面量的类型前缀改名辅助。
//
// 期望类型的【推断】已前移到建树阶段（infer_objlit.go）：匿名 `{...}` 在 Parse 时
// 建成 NCompositeLit，InferTypes 从父上下文把期望类型旁挂到节点 InferredType。
// emit 侧只剩两件事：
//   - 在 emitNode 的 NCompositeLit 分支读旁挂类型、输出前缀（见 emitter.go）；
//   - 这里把类型文本按 pub 可见性规则改名（P → p_P），与标识符叶的横切一致。
//
// 不再有 splitCallArgs / argIsAnonObject 这类 token 偷看逻辑。
package frontast

import (
	"strings"
)

// coerceTypeName 把期望类型文本按 pub 规则改名（P → p_P）。类型可能是简单标识符
// 或限定名/指针，这里只处理匿名对象字面量期望的常见形态：单标识符（可带 * 前缀）。
func (e *Emitter) coerceTypeName(typ string) string {
	t := strings.TrimSpace(typ)
	if t == "" {
		return t
	}
	if strings.HasPrefix(t, "*") {
		return "&" + e.coerceTypeName(strings.TrimSpace(strings.TrimPrefix(t, "*")))
	}
	// 单标识符：查 nameCase 改名。限定名/泛型等复杂形态原样返回（后续切片）。
	if isGoIdentText(t) {
		if mapped, ok := e.ctx.nameCase[t]; ok {
			return mapped
		}
	}
	return t
}

func isGoIdentText(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (i > 0 && r >= '0' && r <= '9') {
			continue
		}
		return false
	}
	return true
}

// isPunctText 判断节点是否为指定文本的标点叶。infer_objlit 的实参序号切分复用它。
func isPunctText(n *Node, text string) bool {
	return n != nil && n.Kind == NPunct && n.Text() == text
}
