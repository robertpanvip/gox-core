// emit_lit_expect.go —— 匿名对象字面量的类型前缀改名辅助。
//
// 期望类型的【推断】已前移到建树阶段（infer_objlit.go）：匿名 `{...}` 在 Parse 时
// 建成 NCompositeLit，InferTypes 从父上下文把期望类型旁挂到节点 InferredType。
// emit 侧只剩两件事：
//   - 在 emitNode 的 NCompositeLit 分支读旁挂类型、输出前缀（见 emit_core.go）；
//   - 这里把类型文本按 pub 可见性规则改名（P → p_P），与标识符叶的横切一致。
//
// 不再有 splitCallArgs / argIsAnonObject 这类 token 偷看逻辑。
package compiler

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

// coerceAnonStructFieldTypes 对 inferAnonStructType 生成的匿名 struct 文本
// `struct{ name T; name2 T2 }` 逐字段降级类型名（T → p_T）。整串不是单标识符，
// coerceTypeName 无法处理；这里按 inferAnonStructType 的固定格式（字段用 "; " 拼接，
// 每字段 "name + " " + typeText"）切分，对每个字段的"首个空格之后"的类型走
// coerceTypeName。类型文本可能含空格（map[K]V / struct{...}），故只在第一个空格切开，
// 保证类型部分完整；非单标识符类型 coerceTypeName 原样返回，安全。
func (e *Emitter) coerceAnonStructFieldTypes(typ string) string {
	t := strings.TrimSpace(typ)
	if !strings.HasPrefix(t, "struct{") {
		return e.coerceTypeName(t)
	}
	inner := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(t, "struct{"), "}"))
	if inner == "" {
		return t
	}
	parts := strings.Split(inner, "; ")
	for i, p := range parts {
		sp := strings.IndexByte(p, ' ')
		if sp <= 0 {
			continue // 无字段名/类型分隔，原样保留该段
		}
		name, typeText := p[:sp], p[sp+1:]
		parts[i] = name + " " + e.coerceTypeName(strings.TrimSpace(typeText))
	}
	return "struct{ " + strings.Join(parts, "; ") + " }"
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
