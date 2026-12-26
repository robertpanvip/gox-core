// emit_external.go —— 外部符号大小写还原（对应 compiler.transformExternal +
// transformCompositeFields）在只读 AST 上的等价实现。
//
// compiler 在 token 流上用 Scope（import 包名 / 私有字段 / pubNames）把 selector
// 右侧的外部符号还原成 Go 导出名：fmt.println→fmt.Println、p.name→p.Name（外部
// 结构体字段）、http.newRequest→http.NewRequest、xs[0].method()→.Method()。
// compiler 一次性 emit、无下游 token pass，故在节点分发时按 AST 旁挂信息就地判定：
//   - import 包名集合：源码 NImport 路径末段/别名（EmitCtx.importPkgs，已有）；
//   - 自身 pub 名：nameCase（pub 字段/方法已提升为大写，identName 覆盖）；
//   - 自身私有字段/方法：privateFields（本文件 struct 字段 + 方法名，小写开头），
//     与 compiler「pub 转换后收集」口径对齐——已在 nameCase 里的（pub/降级）不收。
//
// 所有信息旁挂/只读，不改树，Print(Parse(src))==src 恒等。
package compiler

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
// 的 addField：只要小写开头、非 Go 关键字的字段名/方法名。
//
// 关键：不能仅因 nameCase 里有同名映射就排除。GX 允许「私有 sig 字段 scrollTop」与
// 「pub 方法 scrollTop」同名——pub 方法把 nameCase[scrollTop] 提升成 ScrollTop，若据此
// 排除该名字，私有字段的读写就失去保护，被误改成 ScrollTop 而与 pub 方法撞名。
// 因此改为看声明节点自身的）：
//   - 字段：名字叶绑定声明非 pub（或该 NField 无 pub 修饰）→ 私有，收录；
//   - 方法：仅非 pub 的接收者方法收录（pub 方法由 nameCase 提升，不收）；
//   - nameCase 仅作兜底：无绑定信息时，沿用旧口径（已在 nameCase 则不收）。
func collectExternalPrivateFields(root *Node, nameCase map[string]string) map[string]bool {
	out := map[string]bool{}
	add := func(name string) {
		if name == "" || !isLowerStartFront(name) {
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
					// 字段自身 pub → 由 nameCase 提升，不收；否则（含同名 pub 方法污染
					// nameCase 的情形）按私有收录。
					fieldPub := n.IsPub
					if nm.Bind != nil && nm.Bind.Decl != nil {
						fieldPub = nm.Bind.Decl.IsPub
					}
					if fieldPub {
						continue
					}
					add(nm.Name)
				}
			}
		case NFunc:
			if v, ok := n.View.(*FuncView); ok && v.Recv != nil && v.Name != nil {
				// 非 pub 的接收者方法才是私有符号；pub 方法走 nameCase 提升。
				methodPub := n.IsPub
				if v.Name.Bind != nil && v.Name.Bind.Decl != nil {
					methodPub = v.Name.Bind.Decl.IsPub
				}
				if !methodPub {
					add(v.Name.Name)
				}
			}
		}
		return true
	})
	// 与旧口径对齐：privateFields 里若存在与 pub 提升名冲突、但确实有私有声明的，
	// 保留；其余不动。nameCase 不再作为排除条件。
	return out
}

// externalFieldName 返回 selector 右侧字段的最终文本（大小写还原后）。
//   - 左侧基是 cgo 伪包 C → 字面 C 标识符，原样透传；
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
	// cgo 伪包 C：成员是字面 C 标识符（sqrt/double/Window 等大小写敏感），
	// 不属于任何 external 大小写还原口径——importPkgs 里 "C" 会命中
	// 「外部包符号 upperFirst」分支，把 C.sqrt 污染成 C.Sqrt、C.double
	// 变成 C.Double，产出非法 cgo。凡左侧基是标识符 C 一律原样透传。
	if base != nil && base.Kind == NIdent && base.Name == "C" {
		return name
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
	// 泛型实例化类型 T[A] / pkg.T[A,B] 在 parser 里也用 NSelector 承载（见
	// ast_parser_type.go 的 ensureContainer），但它不是 a.b 选择器。若按 external
	// selector 处理，'[' 会被当成字段名 emit 成 '.'、类型实参丢失，产出 *T.]
	// 这类非法 Go（widgets/theme.gx 的 *Context[Theme] 即此）。识别这种形态：
	// 子树扁平文本含 '['，则原样透传所有叶子，只对 base 标识符做 external 还原。
	if selectorHasGenericArgs(n) {
		e.emitGenericInstSelector(n, b)
		return
	}
	v, ok := n.View.(*SelectorView)
	if !ok || v.Base == nil || v.Field == nil {
		for _, c := range n.Children {
			e.emitNode(c, b)
		}
		return
	}
	// 多级链 a.b.c…：View 只承载 Base/Field 两元。扁平解析（括号二元表达式等
	// 上下文）会把整条链放进同一个 NSelector（成员与 '.' 平铺为兄弟），按 View
	// 发射会丢中间成员——sc.Bounds.Width 曾塌缩成 sc.Width。逐成员发射：
	// 每个 NIdent 成员以前一个成员为 base 走 externalFieldName 还原大小写。
	dots := 0
	for _, c := range n.Children {
		if c.Kind == NPunct && c.Tok.Text == "." {
			dots++
		}
	}
	if dots > 1 {
		var prev *Node
		for _, c := range n.Children {
			switch {
			case c.Kind == NPunct && c.Tok.Text == ".":
				e.writeLeaf(c, b, ".")
			case c.Kind == NIdent && prev != nil:
				b.WriteString(e.externalFieldName(c, prev))
			default:
				e.emitNode(c, b)
			}
			prev = c
		}
		return
	}
	// Signal/signal 语法糖前缀 rename：用户可用大写 `Signal.xxx` 或小写
	// `signal.xxx` 书写语法糖（大小写无关，见 isSignalSugarPrefix）。源码已
	// import runtime/signal 时两者与生成的 Signal.New 指同一包，对齐
	// compiler.ReconcileImports 把占位符 rename 成实际别名（signal 或自定义
	// 别名）；未 import 时统一写成占位名 Signal（needSignalImport 注入的
	// import 别名就是 Signal），保证产物可编译。
	if v.Base.Kind == NIdent && e.ctx.isSignalSugarPrefix(v.Base.Name) && e.ctx.signalAlias != "" {
		b.WriteString(e.ctx.signalAlias)
	} else if v.Base.Kind == NIdent && v.Base.Name == "signal" &&
		e.ctx.signalAlias == "" && e.ctx.isSignalSugarPrefix("signal") {
		// 小写 signal 占位且未导入：统一写成 needSignalImport 注入的别名 Signal
		//（大写 Signal 占位走 else 的 emitNode 原样输出，保留 sourcemap 锚点）。
		b.WriteString("Signal")
	} else {
		e.emitNode(v.Base, b)
	}
	// 点号与字段名也用 writeLeaf 输出，登记精确 sourcemap span。
	// 直接 b.WriteString 会丢锚点：LSP 补全靠 GxToGo 映射点号定位补全位置，
	// 缺锚点会落到前一个 span（base 标识符）并按列差偏移，定位到错误列。
	dot := selectorDotLeaf(n)
	if dot != nil {
		e.writeLeaf(dot, b, ".")
	} else {
		b.WriteString(".")
	}
	e.writeLeaf(v.Field, b, e.externalFieldName(v.Field, v.Base))
}

// selectorDotLeaf 返回 NSelector 子树里承载 '.' 的标点叶，供 sourcemap 锚点用。
func selectorDotLeaf(n *Node) *Node {
	if n == nil {
		return nil
	}
	for _, c := range n.Children {
		if c.Kind == NPunct && c.Tok.Text == "." {
			return c
		}
	}
	return nil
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

// flatSelectorField 处理「散叶 selector」右侧标识符的大小写还原。箭头 block lambda
// 的 body 是平铺 token 流（fmt / . / println 各自为叶子，未投影成 NSelector），
// emitExternalSelector 覆盖不到。这里在叶子横切层识别「前一有效兄弟是 '.'」的 ident，
// 用其左侧叶子作 base 走 externalFieldName，对齐 compiler 对 token 流的统一还原。
// 返回 (还原文本, true)；非散叶 selector 右侧返回 ("", false)。
func (e *Emitter) flatSelectorField(n *Node) (string, bool) {
	if n == nil || n.Kind != NIdent || n.Parent == nil {
		return "", false
	}
	kids := n.Parent.Children
	// 找 n 在 parent 中的位置。
	at := -1
	for i, c := range kids {
		if c == n {
			at = i
			break
		}
	}
	if at < 1 {
		return "", false
	}
	// 前一个有效子节点必须是 '.'。
	j := at - 1
	for j >= 0 && kids[j].Kind == NTrivia {
		j--
	}
	if j < 0 || kids[j].Tok.Text != "." {
		return "", false
	}
	// '.' 前一个有效子节点是 base（标识符/paren/call 等）。仅 base 是 NIdent 时还原。
	k := j - 1
	for k >= 0 && kids[k].Kind == NTrivia {
		k--
	}
	if k < 0 || kids[k].Kind != NIdent {
		return "", false
	}
	// 若父是真正的 NSelector，则该字段已由 emitExternalSelector 直接写出，不走这里。
	if n.Parent.Kind == NSelector {
		return "", false
	}
	return e.externalFieldName(n, kids[k]), true
}

// fieldFollowedByColon 判断 parent 的 Children 里 field 之后（跳过 trivia）紧跟 ':'，
// 即它是复合字面量的字段名而非值。
func fieldFollowedByColon(parent, field *Node) bool {
	for i, c := range parent.Children {
		if c != field {
			continue
		}
		for k := i + 1; k < len(parent.Children); k++ {
			nk := parent.Children[k]
			if nk.Kind == NTrivia {
				continue
			}
			return nk.Tok.Text == ":"
		}
		return false
	}
	return false
}

// selectorHasGenericArgs 判断 NSelector 是否为泛型实例化类型 T[A] / pkg.T[A]。
// 判据：'[' 必须是 selector 的【直接平铺叶】（ast_parser_type.go 的 ensureContainer
// 把泛型实参作为叶子直接 Add 进 selector）。索引 xs[0].f() 的 '[' 位于 NIndex
// 子节点内部、不是 selector 直接叶，故不会被误判——避免回归链式索引调用。
func selectorHasGenericArgs(n *Node) bool {
	for _, c := range n.Children {
		if c.Kind == NPunct && c.Tok.Text == "[" {
			return true
		}
	}
	return false
}

// emitGenericInstSelector 原样透传泛型实例化类型的所有子节点。
// base 标识符（第一个 NIdent）按 external 口径还原大小写（如小写书写的外部
// 包类型），其余叶子（'.' / '[' / 类型实参 / ']'）原样 emit，保证 T[A] 结构完整。
func (e *Emitter) emitGenericInstSelector(n *Node, b *strings.Builder) {
	baseDone := false
	var emit func(*Node)
	emit = func(x *Node) {
		if x == nil {
			return
		}
		if len(x.Children) == 0 {
			if x.Kind == NIdent && !baseDone {
				baseDone = true
				// 泛型实例化的 base 是类型名：本文件已声明的类型（有 Bind，如
				// valueCell[T]）用 identName 保持书写名；无绑定的外部包类型按
				// external 还原。否则私有泛型类型 valueCell 被误写成 ValueCell。
				if x.Bind != nil && x.Bind.Decl != nil {
					b.WriteString(e.identName(x))
				} else {
					b.WriteString(e.externalFieldName(x, nil))
				}
			} else {
				e.emitNode(x, b)
			}
			return
		}
		for _, c := range x.Children {
			emit(c)
		}
	}
	for _, c := range n.Children {
		emit(c)
	}
}
