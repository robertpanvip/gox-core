// emit_funcdefaults.go —— 函数参数默认值：声明处 `= expr` 剥离（建完整子树旁挂）+ 调用点补尾部默认参数。
// 从 emit_defaults.go 按特性机械拆分，函数体逐字不变。
package compiler

import "strings"

// collectDefaults 是默认值机制的预收集入口：扫描函数参数默认值 + struct 字段默认值，
// 标注声明处的 defaultDrop，构建 funcDefaults / structLayouts / pendingGenDFuncs。
func (c *EmitCtx) collectDefaults(root *Node) {
	c.funcDefaults = map[string]*funcDefaultDef{}
	c.structLayouts = map[string]*structDefaultLayout{}
	c.defaultDrop = map[*Node]bool{}
	c.pendingGenDFuncs = []string{}
	c.ptrArgs = map[*Node]bool{}

	if root == nil {
		return
	}
	// 1) 函数参数默认值。
	walk(root, func(n *Node) bool {
		if n.Kind != NFunc {
			return true
		}
		fv, _ := n.View.(*FuncView)
		if fv == nil || fv.Name == nil || fv.Params == nil || len(fv.ParamsList) == 0 {
			return true
		}
		def := &funcDefaultDef{}
		anyDefault := false
		for _, pv := range fv.ParamsList {
			slot := paramDefaultSlot{}
			if pv.Name != nil {
				slot.Name = pv.Name.Name
			}
			if pv.Default != nil {
				slot.HasDefault = true
				anyDefault = true
				// 声明处：把参数段里的 `=` 与默认表达式叶子标记 drop，并返回
				// 完整表达式文本（复合表达式如 `1 + 2` 是散叶，不能直接取首节点）。
				slot.DefText = c.markParamDefaultDrop(fv.Params, pv)
			}
			def.Params = append(def.Params, slot)
		}
		if anyDefault {
			c.funcDefaults[fv.Name.Name] = def
		}
		return true
	})

	// 2.5) 指针实参补 &（adaptPtrCompositeArgs）：扫描调用点，标记期望 *T 而实参
	// 写作裸 T{...} 的复合字面量节点。放在 struct 布局收集之后，以便用到类型信息。
	c.collectPtrArgs(root)

	// 3) struct 字段默认值。
	walk(root, func(n *Node) bool {
		if n.Kind != NType {
			return true
		}
		tv, _ := n.View.(*TypeView)
		if tv == nil || tv.Kind != "struct" || tv.Name == nil {
			return true
		}
		lay := c.buildStructLayout(tv)
		if lay != nil {
			c.structLayouts[tv.Name.Name] = lay
			// ≥6 普通默认字段：生成 applyDefaults 函数。
			if lay.Apply != nil && !lay.Apply.Overflow {
				fnName := "genD" + lay.Name
				fn := c.genApplyDefaultFunc(lay, fnName)
				c.pendingGenDFuncs = append(c.pendingGenDFuncs, fn)
			}
		}
		return true
	})
}

// funcDefaultDef 是一个带默认值函数的参数定义（对齐 compiler.funcDefault）。
type funcDefaultDef struct {
	Params []paramDefaultSlot
}

// paramDefaultSlot 是单个参数位（对齐 compiler.paramDefault）。
type paramDefaultSlot struct {
	Name       string
	HasDefault bool
	DefText    string // 默认值表达式源码文本（cleanDefaultTokens 口径）
}

// markParamDefaultDrop 标记参数括号里 `= expr` 为 emit 期跳过，并返回完整默认
// 表达式文本。建树阶段（parseParenGroup）已把 `= expr` 建成完整子树，pv.Default
// 直接指向它，无需再按段边界扫描散叶：定位紧邻的 '=' 标记 drop，整棵子树标记
// drop，文本从子树递归取（TypeText 跳过 trivia，与对拍口径一致）。
func (c *EmitCtx) markParamDefaultDrop(paren *Node, pv ParamView) string {
	if pv.Default == nil {
		return ""
	}
	// '=' 是 Default 之前最近的显著兄弟节点（跳过 trivia）。
	children := paren.Children
	di := -1
	for i, ch := range children {
		if ch == pv.Default {
			di = i
			break
		}
	}
	if di > 0 {
		for i := di - 1; i >= 0; i-- {
			ch := children[i]
			if ch.Kind == NTrivia {
				continue
			}
			if ch.Kind == NPunct && ch.Text() == "=" {
				c.defaultDrop[ch] = true
			}
			break
		}
	}
	markTreeDrop(c.defaultDrop, pv.Default)
	return TypeText(pv.Default)
}

// markTreeDrop 递归标记子树所有节点为 drop（供 emitNode 顶部命中）。
func markTreeDrop(set map[*Node]bool, n *Node) {
	if n == nil {
		return
	}
	set[n] = true
	for _, ch := range n.Children {
		markTreeDrop(set, ch)
	}
}

// splitParenArgs 返回参数括号里的顶层实参节点列表（每段首节点）。
func splitParenArgs(paren *Node) [][]*Node {
	return splitTopParenSegs(paren)
}

// emitCallWithDefaults 在 emit NCall 时调用：若 callee 是带默认值的本文件函数，
// 且实参个数不足，则在参数表 ')' 前插入缺失的尾部默认参数（对齐 expandDefaults）。
// 返回 true 表示已接管整个 NCall 的输出。
func (e *Emitter) emitCallWithDefaults(n *Node, b *strings.Builder) bool {
	if n.Kind != NCall || e.ctx.funcDefaults == nil {
		return false
	}
	v, _ := n.View.(*CallView)
	if v == nil || v.Callee == nil || v.Paren == nil {
		return false
	}
	// 只处理裸标识符调用（selector 方法调用不补默认值，对齐 compiler）。
	if v.Callee.Kind != NIdent {
		return false
	}
	name := v.Callee.Name
	fd := e.ctx.funcDefaults[name]
	if fd == nil {
		return false
	}
	// 实参个数：括号内的顶层段数（忽略空参数）。
	argc := len(splitParenArgs(v.Paren))
	want := len(fd.Params)
	if argc >= want {
		return false
	}
	// 从 argc 到 want 必须全部有默认值，否则整个调用放弃补参。
	for i := argc; i < want; i++ {
		if i >= len(fd.Params) || !fd.Params[i].HasDefault {
			return false
		}
	}
	// 逐个 emit：callee → '(' → 原参数（到 ')' 前）→ 补默认值 → ')'。
	e.emitNode(v.Callee, b)
	parens := v.Paren.Children
	closeIdx := -1
	for i, ch := range parens {
		if ch.Kind == NPunct && ch.Text() == ")" {
			closeIdx = i
			break
		}
	}
	if closeIdx < 0 {
		return false
	}
	// 原参数区（'(' 之后到 ')' 之前）：emit。
	for i := 0; i < closeIdx; i++ {
		e.emitNode(parens[i], b)
	}
	// 补默认值：若原参数非空且最后不是 ','，先补逗号。
	hadArg := false
	for _, ch := range parens[1:closeIdx] {
		if ch.Kind != NTrivia {
			hadArg = true
			break
		}
	}
	for i := argc; i < want; i++ {
		if hadArg {
			b.WriteString(",")
		}
		b.WriteString(fd.Params[i].DefText)
		hadArg = true
	}
	e.emitNode(parens[closeIdx], b)
	return true
}
