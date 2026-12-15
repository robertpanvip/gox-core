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

// coerceAnonStructType 把 inferAnonStructType 旁挂的匿名 struct 类型投影成 Go 类型
// 文本，并对每个字段的类型【递归】按 pub 规则降级具名类型（Inner → p_Inner）。
//
// 关键点：消费 TypeInfo 结构（Fields + Elem），不再对 `struct{ name T; ... }` 文本做
// strings.Split("; ")。文本切分会在嵌套匿名 struct 的内层 '; ' 处误切；且无法降级
// []T / map[K]V / [N]T / *T 中的具名类型（旧实现甚至把 *Inner 错降成 &p_Inner）。
//
//   - TStruct 且有 Fields：逐字段递归 coerceTypeText，最后按 `struct{ n T; ... }` 重建；
//   - 其余（非匿名 struct 的期望类型，如具名 P / 限定名 app.Config / 指针）：走
//     coerceTypeName，与匿名对象字面量的其他期望类型口径一致；
//   - Fields 为空的 TStruct（源码中手写的匿名 struct 类型，非反推产物）：无结构化
//     字段可降级，文本原样返回，避免猜测性改写。
func (e *Emitter) coerceAnonStructType(t TypeInfo) string {
	if t.Kind != TStruct || len(t.Fields) == 0 {
		return e.coerceTypeName(t.String())
	}
	parts := make([]string, 0, len(t.Fields))
	for _, f := range t.Fields {
		parts = append(parts, f.Name+" "+e.coerceTypeText(f.Type))
	}
	return "struct{ " + strings.Join(parts, "; ") + " }"
}

// coerceTypeText 递归把 TypeInfo 投影为 Go 类型文本，并对其中所有具名类型按 pub
// 规则降级（P → p_P）。覆盖匿名 struct 字段可能出现的复合类型形态：
//
//   - TNamed：单标识符查 nameCase；限定名/复杂形态 coerceTypeName 原样保留；
//   - TStruct：有 Fields 则逐字段递归，无则原样文本；
//   - TPointer/TSlice/TArray/TMap：解构 Elem 递归降级元素/键值类型；
//   - TGeneric：基名 + 递归降级实参（如 Signal[Inner] → Signal[p_Inner]）；
//   - 其他（chan/func/union/interface）：coerceTypeName 文本口径兜底。
//
// 注意指针在【类型位置】必须输出 `*p_T` 而非 `&p_T`：旧 coerceTypeName 的 `*`→`&`
// 是给值位置用的，类型位置不能用（会生成非法 Go，probe 已证实）。这里独立处理。
func (e *Emitter) coerceTypeText(t TypeInfo) string {
	switch t.Kind {
	case TStruct:
		return e.coerceAnonStructType(t)
	case TPointer:
		if len(t.Elem) > 0 {
			return "*" + e.coerceTypeText(t.Elem[0])
		}
	case TSlice:
		if len(t.Elem) > 0 {
			return "[]" + e.coerceTypeText(t.Elem[len(t.Elem)-1])
		}
	case TArray:
		if len(t.Elem) > 0 {
			// 保留 [N] 的长度片段：Text 形如 "[2]Inner"，取 ']'（含）之前。
			s := strings.TrimSpace(t.String())
			if i := strings.IndexByte(s, ']'); i >= 0 {
				return s[:i+1] + e.coerceTypeText(t.Elem[len(t.Elem)-1])
			}
			return "[]" + e.coerceTypeText(t.Elem[len(t.Elem)-1])
		}
	case TMap:
		if len(t.Elem) >= 2 {
			return "map[" + e.coerceTypeText(t.Elem[0]) + "]" + e.coerceTypeText(t.Elem[1])
		}
	case TGeneric:
		base := t.Name
		if t.Pkg != "" {
			base = t.Pkg + "." + base
		}
		base = e.coerceTypeName(base)
		if len(t.Elem) > 0 {
			args := make([]string, 0, len(t.Elem))
			for _, a := range t.Elem {
				args = append(args, e.coerceTypeText(a))
			}
			return base + "[" + strings.Join(args, ", ") + "]"
		}
		return base
	}
	return e.coerceTypeName(t.String())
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
