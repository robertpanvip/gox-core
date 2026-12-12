// emitter_external.go —— 外部符号大小写还原（对应 compiler.transformExternal +
// transformCompositeFields）在只读 AST 上的等价实现。
//
// compiler 在 token 流上用 Scope（import 包名 / 私有字段 / pubNames）把 selector
// 右侧的外部符号还原成 Go 导出名：fmt.println→fmt.Println、p.name→p.Name（外部
// 结构体字段）、http.newRequest→http.NewRequest、xs[0].method()→.Method()。
// frontast 一次性 emit、无下游 token pass，故在节点分发时按 AST 旁挂信息就地判定：
//   - import 包名集合：源码 NImport 路径末段/别名（EmitCtx.importPkgs，已有）；
//   - 自身 pub 名：nameCase（pub 字段/方法已提升为大写，identName 覆盖）；
//   - 自身私有字段/方法：privateFields（本文件 struct 字段 + 方法名，小写开头），
//     与 compiler「pub 转换后收集」口径对齐——已在 nameCase 里的（pub/降级）不收。
//
// 所有信息旁挂/只读，不改树，Print(Parse(src))==src 恒等。
package frontast

import (
	"strings"
	"unicode"
)

func isLowerStartFront(s string) bool {
	if s == "" {
		return false
	}
	return unicode.IsLower([]rune(s)[0])
}

// collectExternalPrivateFields 收集本文件「会出现在 selector 右侧」的私有符号：
// struct 字段名 + 方法名（有接收者的 func 名）。大小写口径对齐 compiler.collectPrivate
// 的 addField：只要小写开头、非 Go 关键字的字段名/方法名；已在 nameCase 的（pub 提升
// 或非 pub 大写降级的声明）不再收录，避免误保护外部同名字段。
func collectExternalPrivateFields(root *Node, nameCase map[string]string) map[string]bool {
	out := map[string]bool{}
	add := func(name string) {
		if name == "" || !isLowerStartFront(name) {
			return
		}
		if _, mapped := nameCase[name]; mapped {
			return
		}
		out[name] = true
	}
	if root == nil {
		return out
	}
	walk(root, func(n *Node) bool {
		switch n.Kind {
		case NField:
			if v, ok := n.View.(*FieldView); ok {
				for _, nm := range v.Names {
					add(nm.Name)
				}
			}
			// 无 View 时回退：struct 字段行的每个小写开头 NIdent 叶（排除类型名/关键字）。
		case NFunc:
			if v, ok := n.View.(*FuncView); ok && v.Recv != nil && v.Name != nil {
				add(v.Name.Name) // 方法名（有接收者）
			}
		}
		return true
	})
	return out
}

// externalFieldName 返回 selector 右侧字段的最终文本（大小写还原后）。
//   - 非小写开头（含已由 nameCase 提升的 pub 名，走 identName 得到的大写）：原样；
//   - 左侧直接基是 import 包名 → 外部包符号 → upperFirst（单文件模式 Go 来源）；
//   - 字段在 privateFields（本文件私有字段/方法）→ 保持原样；
//   - 字段在 nameCase（自身 pub 字段/方法，小写书写）→ 用导出名；
//   - 其余（左侧是变量 → 外部结构体字段/方法）→ upperFirst。
func (e *Emitter) externalFieldName(field *Node, base *Node) string {
	if field == nil {
		return ""
	}
	name := field.Name
	if name == "" {
		return field.Tok.Text
	}
	// 先走 nameCase（自身 pub 字段/方法，可能小写书写），得到基础名。
	baseName := name
	if mapped, ok := e.ctx.nameCase[name]; ok {
		baseName = mapped
	}
	// 已是小写以外的开头（含 pub 提升结果）：不再机械大写。
	if !isLowerStartFront(name) {
		return baseName
	}
	// import 包名左侧 → 外部包符号。
	if base != nil && base.Kind == NIdent && e.ctx.importPkgs[base.Name] {
		return upperFirst(baseName)
	}
	// 本文件私有字段/方法 → 保持书写（小写）。
	if e.ctx.privateFields[name] {
		return name
	}
	// 自身 pub（在 nameCase 里已映射为大写）→ 用导出名。
	if baseName != name {
		return baseName
	}
	// 其余 → 外部结构体字段/方法，机械大写。
	return upperFirst(name)
}

// emitExternalSelector 输出普通 NSelector：左侧基递归 emit，右侧字段按 external 口径还原。
// enum 成员 / 集合链 / sig 读三类 selector 已在 emitNode 更早分支短路，不会走到这里。
func (e *Emitter) emitExternalSelector(n *Node, b *strings.Builder) {
	v, ok := n.View.(*SelectorView)
	if !ok || v.Base == nil || v.Field == nil {
		for _, c := range n.Children {
			e.emitNode(c, b)
		}
		return
	}
	e.emitNode(v.Base, b)
	b.WriteString(".")
	b.WriteString(e.externalFieldName(v.Field, v.Base))
}

// emitExternalCompositeLit 还原「外部包类型复合字面量」的顶层字段名（对齐
// compiler.transformCompositeFields/promoteLiteralFields）：lib.Box{value: 9}
// → lib.Box{Value: 9}。只识别 Children 首子是 import 包名 + '.' 的形态；
// 本包类型 point{x:1}、map 字面量、匿名结构一律不碰。返回 true 表示已接管输出。
func (e *Emitter) emitExternalCompositeLit(n *Node, b *strings.Builder) bool {
	if n == nil || n.Kind != NCompositeLit || len(n.Children) < 4 {
		return false
	}
	// 首子必须是 import 包名标识符（外部包类型前缀）。
	first := n.Children[0]
	if first.Kind != NIdent || !e.ctx.importPkgs[first.Name] {
		return false
	}
	// 第二个有效子节点应为 '.'（pkg.Type{...}）。
	j := 1
	for j < len(n.Children) && n.Children[j].Kind == NTrivia {
		j++
	}
	if j >= len(n.Children) || n.Children[j].Tok.Text != "." {
		return false
	}
	// 逐顶层字段：相对深度 0（花括号内）的 `Ident :` 字段名小写 → 大写；
	// 嵌套字面量走各自 emit。深度从第一个 '{' 起算。
	depth := 0
	for i, c := range n.Children {
		switch c.Tok.Text {
		case "{", "(", "[":
			depth++
			b.WriteString(c.Tok.Text)
			continue
		case "}", ")", "]":
			depth--
			b.WriteString(c.Tok.Text)
			continue
		}
		if depth == 1 && c.Kind == NIdent && isLowerStartFront(c.Name) {
			// 字段名后（跳过 trivia）紧跟 ':' → 外部字段，补大写。
			k := i + 1
			for k < len(n.Children) && n.Children[k].Kind == NTrivia {
				k++
			}
			if k < len(n.Children) && n.Children[k].Tok.Text == ":" {
				b.WriteString(upperFirst(c.Name))
				continue
			}
		}
		e.emitNode(c, b)
	}
	return true
}
