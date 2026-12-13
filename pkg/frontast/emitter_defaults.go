// emitter_defaults.go —— 默认值整套机制（对齐 compiler 的 6 环节连锁）。
//
// 覆盖 compiler 的：
//   - stripDefaults：函数声明参数 `= expr` 剥离（声明处只留类型）。
//   - expandDefaultsByTree：调用点按缺失的尾部参数位补默认值。
//   - collectAndStripFieldDefaults / mergeFieldDefaults：struct 字段默认值收集与剥离。
//   - transformObjectLitsWithDefaults/WithContracts：具名字面量缺失字段补全。
//   - wrapNamedCompositeWithDefaults / injectApplyDefaultFuncs：genD mask + applyDefaults。
//   - wrapSignalFieldLiterals：sig 字段构造三档包装（New / computed / 透传）。
//
// 全部信息在 NewEmitCtx 预收集旁挂（不改主树），emit 期只读消费。声明处的
// `= expr` 通过 defaultDrop 集合在输出时跳过；调用点/字面量补全通过 emit 期
// 改写输出文本实现。Print(Parse(src))==src 恒等成立（defaultDrop 只影响 emit）。
package frontast

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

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

// structDefaultLayout 是一个 struct 的字段顺序 + 默认值布局（对齐 compiler.structInfo
// + fieldDefaultTable + applyDefaultLayout）。
type structDefaultLayout struct {
	Name   string
	Order  []string                     // 字段声明顺序
	Fields map[string]*fieldDefaultInfo // 字段名 → 信息
	// sig 字段集合（含 IsSig 与底层为 Signal[T] 的字段）。
	SigFields map[string]bool
	// 普通默认字段位分配（≥6 才有；nil 表示调用点内联）。
	Apply *applyLayout
	// pub 降级后的类型名（emit 产物名，如 p_Style / Style）。
	EmittedType string
}

// fieldDefaultInfo 是单个字段的默认值信息。
type fieldDefaultInfo struct {
	HasDefault bool
	DefText    string // 默认值表达式源码文本
	IsSig      bool   // 声明为 sig 字段
	TypeText   string // 字段类型文本（用于 sig 零值判定）
}

// applyLayout 是 applyDefaults 的位分配（对齐 compiler.applyDefaultLayout）。
type applyLayout struct {
	Slots    []applySlot // 有默认值的普通字段
	Overflow bool
}

type applySlot struct {
	Name string
	Bit  int
	Def  string
}

const minApplyDefaultFields = 6
const maxApplyDefaultBits = 64

// mergeFieldDefaultsSnapshot 把同包兄弟文件的 struct 字段默认值并入本文件的
// structLayouts（对齐 compiler.mergeFieldDefaults）：本文件已定义的字段优先，
// 只补缺失字段；兄弟文件独有的 struct 新建 layout。applyDefaults 函数（genD）的
// 定义由「定义该 struct 的文件」产出，本文件只在调用点引用 genD 名，故这里不往
// pendingGenDFuncs 追加函数（与 compiler 跨文件口径一致）。
func (c *EmitCtx) mergeFieldDefaultsSnapshot() {
	snap := c.contractSnap
	if snap == nil || len(snap.Defaults) == 0 {
		return
	}
	for typ, fields := range snap.Defaults {
		if len(fields) == 0 {
			continue
		}
		lay := c.structLayouts[typ]
		if lay == nil {
			// 兄弟文件独有 struct：新建 layout，字段顺序/类型取自契约结构。
			lay = &structDefaultLayout{
				Name:        typ,
				Fields:      map[string]*fieldDefaultInfo{},
				SigFields:   map[string]bool{},
				EmittedType: c.emittedTypeName(typ),
			}
			if st := snap.Structs[typ]; st != nil {
				lay.Order = append(lay.Order, st.Order...)
				for f, t := range st.Fields {
					lay.Fields[f] = &fieldDefaultInfo{TypeText: t}
				}
			}
			c.structLayouts[typ] = lay
		}
		for f, d := range fields {
			fi := lay.Fields[f]
			if fi == nil {
				fi = &fieldDefaultInfo{}
				lay.Fields[f] = fi
				found := false
				for _, nm := range lay.Order {
					if nm == f {
						found = true
						break
					}
				}
				if !found {
					lay.Order = append(lay.Order, f)
				}
			}
			if !fi.HasDefault {
				fi.HasDefault = true
				fi.DefText = d.Expr
			}
			if d.IsSig {
				fi.IsSig = true
				lay.SigFields[f] = true
			}
		}
		// 为兄弟文件独有 struct 重建 apply 位分配（≥6 普通默认字段走 genD 调用）。
		if lay.Apply == nil {
			apply := &applyLayout{}
			for _, name := range lay.Order {
				fi := lay.Fields[name]
				if fi == nil || !fi.HasDefault || fi.IsSig {
					continue
				}
				if len(apply.Slots) >= maxApplyDefaultBits {
					apply.Overflow = true
					break
				}
				apply.Slots = append(apply.Slots, applySlot{Name: name, Bit: len(apply.Slots), Def: fi.DefText})
			}
			if len(apply.Slots) >= minApplyDefaultFields && !apply.Overflow {
				lay.Apply = apply
			}
		}
	}
}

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

// markParamDefaultDrop 标记参数括号里 `= expr` 的叶子为 emit 期跳过，并返回
// 完整默认表达式文本。pv.Default 指向默认表达式首节点；'=' 在其前的兄弟节点里定位。
// 默认值表达式在 parser 里可能是散叶（如 `1 + 2` 建成 '1','+','2'），必须按段
// 边界（下一个顶层 ',' 或 ')'）把后续节点一并 drop，并拼回完整文本。
func (c *EmitCtx) markParamDefaultDrop(paren *Node, pv ParamView) string {
	if pv.Default == nil {
		return ""
	}
	children := paren.Children
	// 找到默认表达式首节点在 children 中的位置。
	di := -1
	for i, ch := range children {
		if ch == pv.Default {
			di = i
			break
		}
	}
	if di < 0 {
		return nodeExprText(pv.Default)
	}
	// 往前找最近的 '='（跳过 trivia）。
	eq := -1
	for i := di - 1; i >= 0; i-- {
		ch := children[i]
		if ch.Kind == NTrivia {
			continue
		}
		if ch.Kind == NPunct && ch.Text() == "=" {
			eq = i
		}
		break
	}
	if eq < 0 {
		return nodeExprText(pv.Default)
	}
	c.defaultDrop[children[eq]] = true
	var text strings.Builder
	depth := 0
endSeg:
	for i := eq + 1; i < len(children); i++ {
		ch := children[i]
		t := ch.Text()
		switch t {
		case "(", "[", "{":
			depth++
		case ")":
			if depth == 0 {
				break endSeg // 参数表收尾括号，段结束
			}
			depth--
		case "]":
			if depth > 0 {
				depth--
			}
		case "}":
			if depth > 0 {
				depth--
			}
		case ",":
			if depth == 0 {
				break endSeg // 下一段开始
			}
		}
		markTreeDrop(c.defaultDrop, ch)
		if ch.Kind != NTrivia {
			text.WriteString(t)
		}
	}
	return strings.TrimSpace(text.String())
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

// nodeExprText 返回表达式子树的源码文本（去首尾 trivia，但保留内部 token）。
func nodeExprText(n *Node) string {
	if n == nil {
		return ""
	}
	var b strings.Builder
	collectExprText(n, &b, true)
	return strings.TrimSpace(b.String())
}

// collectExprText 递归拼接节点文本（叶子取 Tok.Text）。
func collectExprText(n *Node, b *strings.Builder, top bool) {
	if n == nil {
		return
	}
	if len(n.Children) == 0 {
		b.WriteString(n.Tok.Text)
		return
	}
	for _, ch := range n.Children {
		collectExprText(ch, b, false)
	}
}

// buildStructLayout 从 TypeView 构建 struct 默认值布局。
func (c *EmitCtx) buildStructLayout(tv *TypeView) *structDefaultLayout {
	lay := &structDefaultLayout{
		Name:        tv.Name.Name,
		Fields:      map[string]*fieldDefaultInfo{},
		SigFields:   map[string]bool{},
		EmittedType: c.emittedTypeName(tv.Name.Name),
	}
	for _, f := range tv.Fields {
		fv, _ := f.View.(*FieldView)
		if fv == nil || len(fv.Names) == 0 {
			continue
		}
		typeText := ""
		if fv.Type != nil {
			typeText = TypeOf(fv.Type).String()
		}
		// 默认值：字段 Children 里 '=' 之后的表达式子树。
		defText, defNodes := fieldDefaultFromChildren(f)
		for _, nm := range fv.Names {
			name := nm.Name
			lay.Order = append(lay.Order, name)
			info := &fieldDefaultInfo{TypeText: typeText}
			if defText != "" {
				info.HasDefault = true
				info.DefText = defText
			}
			info.IsSig = f.IsSig || isSignalTypeText(typeText)
			lay.Fields[name] = info
			if info.IsSig {
				lay.SigFields[name] = true
			}
			// 声明处剥离：'=' 与默认表达式节点标记 drop。
			if len(defNodes) > 0 {
				for _, dn := range defNodes {
					markTreeDrop(c.defaultDrop, dn)
				}
			}
		}
	}
	// 构建 applyDefaults 位分配（≥6 普通默认字段）。
	apply := &applyLayout{}
	for _, name := range lay.Order {
		fi := lay.Fields[name]
		if fi == nil || !fi.HasDefault || fi.IsSig {
			continue
		}
		if len(apply.Slots) >= maxApplyDefaultBits {
			apply.Overflow = true
			break
		}
		apply.Slots = append(apply.Slots, applySlot{Name: name, Bit: len(apply.Slots), Def: fi.DefText})
	}
	if len(apply.Slots) < minApplyDefaultFields && !apply.Overflow {
		apply = nil
	}
	lay.Apply = apply
	return lay
}

// fieldDefaultFromChildren 从字段节点提取 `= expr` 的表达式文本与节点列表。
// 返回 (表达式文本, 需 drop 的节点列表)。若字段无默认值返回 ("", nil)。
func fieldDefaultFromChildren(f *Node) (string, []*Node) {
	// 定位顶层 '='（NField 的直接子节点中 punct '='）。
	eq := -1
	for i, ch := range f.Children {
		if ch.Kind == NPunct && ch.Text() == "=" {
			eq = i
			break
		}
	}
	if eq < 0 {
		return "", nil
	}
	var nodes []*Node
	var b strings.Builder
	for i := eq + 1; i < len(f.Children); i++ {
		ch := f.Children[i]
		if ch.Kind == NTrivia {
			continue
		}
		nodes = append(nodes, ch)
		b.WriteString(ch.Text())
	}
	text := strings.TrimSpace(b.String())
	if text == "" {
		return "", nil
	}
	// '=' 本身也 drop。
	nodes = append([]*Node{f.Children[eq]}, nodes...)
	return text, nodes
}

// emittedTypeName 返回类型名的 emit 产物名（pub 降级）。
func (c *EmitCtx) emittedTypeName(name string) string {
	if mapped, ok := c.nameCase[name]; ok {
		return mapped
	}
	return name
}

// isSignalTypeText 判断类型文本是否为 Signal[T]（含包名限定 Signal.Signal[T]）。
func isSignalTypeText(t string) bool {
	s := strings.TrimSpace(t)
	if i := strings.LastIndex(s, "."); i >= 0 {
		s = s[i+1:]
	}
	return strings.HasPrefix(s, "Signal[") || strings.HasPrefix(s, "Signal . Signal[")
}

// genApplyDefaultFunc 生成 applyDefaults 函数源码（对齐 compiler.genApplyDefaultFuncSource）。
// 类型名与字段名均走 emit 产物名（pub 降级），默认值表达式原样。
func (c *EmitCtx) genApplyDefaultFunc(lay *structDefaultLayout, fnName string) string {
	typ := c.emittedTypeName(lay.Name)
	fnName = c.emittedFuncName(fnName)
	var b strings.Builder
	fmt.Fprintf(&b, "func %s(a %s, assigned uint64) %s {\n", fnName, typ, typ)
	sort.SliceStable(lay.Apply.Slots, func(i, j int) bool { return lay.Apply.Slots[i].Bit < lay.Apply.Slots[j].Bit })
	for _, slot := range lay.Apply.Slots {
		fieldName := c.emittedFieldName(lay.Name, slot.Name)
		fmt.Fprintf(&b, "if assigned&(uint64(1)<<%d) == 0 { a.%s = %s }\n", slot.Bit, fieldName, slot.Def)
	}
	b.WriteString("return a\n}\n")
	return b.String()
}

func (c *EmitCtx) emittedFuncName(name string) string {
	if mapped, ok := c.nameCase[name]; ok {
		return mapped
	}
	return name
}

func (c *EmitCtx) emittedFieldName(typeName, field string) string {
	// 字段 pub 降级：大写字段若被 nameCase 映射则用映射名。
	if mapped, ok := c.nameCase[field]; ok {
		return mapped
	}
	return field
}

// zeroValueForType 返回类型 T 的零值文本（对齐 compiler.signalZeroValueToken）。
func zeroValueForType(t string) string {
	s := strings.TrimSpace(t)
	inner := s
	if i := strings.Index(s, "["); i >= 0 {
		if j := strings.LastIndex(s, "]"); j > i {
			inner = strings.TrimSpace(s[i+1 : j])
		}
	}
	switch inner {
	case "string":
		return `""`
	case "bool":
		return "false"
	case "int", "int8", "int16", "int32", "int64", "uint", "uint8",
		"uint16", "uint32", "uint64", "uintptr", "byte", "rune",
		"float32", "float64", "complex64", "complex128":
		return "0"
	default:
		return "nil"
	}
}

// ---------------------------------------------------------------------------
// emit 期消费：调用点补默认参数 / 对象字面量补全 / sig 字段包装
// ---------------------------------------------------------------------------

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

// splitParenArgs 返回参数括号里的顶层实参节点列表（每段首节点）。
func splitParenArgs(paren *Node) [][]*Node {
	return splitTopParenSegs(paren)
}

// emitCompositeLitWithDefaults 在 emit NCompositeLit 时调用：对具名 struct 字面量
// `Type{...}`，补全缺失字段（sig 包 Signal.New、普通默认字段内联或 genD mask），
// 并对显式 sig 字段值做三档包装。返回 true 表示已接管输出。
func (e *Emitter) emitCompositeLitWithDefaults(n *Node, b *strings.Builder) bool {
	if n.Kind != NCompositeLit || e.ctx.structLayouts == nil || len(n.Children) == 0 {
		return false
	}
	// 类型名：首个子节点（NIdent 或 selector）。只处理本文件具名 struct。
	typeNode := n.Children[0]
	typeName := ""
	if typeNode.Kind == NIdent {
		typeName = typeNode.Name
	} else if typeNode.Kind == NSelector {
		// 外部包类型：走既有 external 分支，不做默认值补全。
		return false
	}
	lay := e.ctx.structLayouts[typeName]
	if lay == nil {
		return false
	}
	// 找 '{' 与 '}' 在 Children 中的位置。
	openIdx, closeIdx := -1, -1
	for i, ch := range n.Children {
		if ch.Kind == NPunct && ch.Text() == "{" && openIdx < 0 {
			openIdx = i
		}
		if ch.Kind == NPunct && ch.Text() == "}" {
			closeIdx = i
		}
	}
	if openIdx < 0 || closeIdx < 0 {
		return false
	}
	// 收集显式字段（field → value 节点列表）。
	seen := map[string]bool{}
	for i := openIdx + 1; i < closeIdx; i++ {
		ch := n.Children[i]
		if ch.Kind == NIdent && i+1 < closeIdx && n.Children[i+1].Kind == NPunct && n.Children[i+1].Text() == ":" {
			seen[ch.Name] = true
		}
	}
	// 用局部 builder 构造字面量本体（不能写全局 b——genD 包裹时不能 Reset 全局输出）。
	var lit strings.Builder
	lit.WriteString(lay.EmittedType)
	// 显式字段区：逐字段 emit，sig 字段值做包装。
	e.emitLitFieldsWithSigWrap(n, openIdx, closeIdx, lay, &lit)
	// 补全缺失字段：按声明顺序。
	for _, name := range lay.Order {
		if seen[name] {
			continue
		}
		fi := lay.Fields[name]
		if fi == nil {
			continue
		}
		switch {
		case fi.HasDefault && fi.IsSig:
			e.writeFieldAssign(&lit, name, lay, sigNewCall(fi.DefText, e.ctx.signalPrefix()))
		case fi.HasDefault && !fi.IsSig:
			if lay.Apply == nil || lay.Apply.Overflow {
				e.writeFieldAssign(&lit, name, lay, fi.DefText)
			}
			// 否则交给 genD，不内联。
		default:
			// 无默认值的 sig 字段 / 普通字段：普通字面量调用不补零值（对齐 compiler
			// f(P{}) 原样输出 p_P{}）；JSX 组件路径的补零值由 emitter_jsx_comp.go 独立处理。
		}
	}
	lit.WriteString("}")
	// 取址前缀（adaptPtrCompositeArgs）：期望 *T 时 '&' 放最外层——
	// 有 genD 时是 &genDType(T{...}, mask)，否则 &T{...}。
	if e.ctx.ptrArgs[n] {
		b.WriteString("&")
	}
	// genD 包裹：genDType(Type{...}, mask)。
	if lay.Apply != nil && !lay.Apply.Overflow {
		mask := uint64(0)
		for _, slot := range lay.Apply.Slots {
			if seen[slot.Name] {
				mask |= uint64(1) << uint(slot.Bit)
			}
		}
		fnName := e.ctx.emittedFuncName("genD" + lay.Name)
		b.WriteString(fnName)
		b.WriteString("(")
		b.WriteString(lit.String())
		b.WriteString(",")
		b.WriteString(strconv.FormatUint(mask, 10))
		b.WriteString(")")
	} else {
		b.WriteString(lit.String())
	}
	return true
}

// emitLitFieldsWithSigWrap emit 显式字段区：原样透传源码 token（含逗号/trivia），
// 仅对 sig 字段的值做三档包装替换。对齐 compiler 的
// `for k := open+1; k < close; k++ { toks = append(toks, out[k]) }` —— 显式区不改逗号。
func (e *Emitter) emitLitFieldsWithSigWrap(n *Node, openIdx, closeIdx int, lay *structDefaultLayout, b *strings.Builder) {
	b.WriteString("{")
	for i := openIdx + 1; i < closeIdx; i++ {
		ch := n.Children[i]
		// sig 字段：Ident ':' 之后的值需包装；字段名与 ':' 原样 emit。
		if ch.Kind == NIdent && i+1 < closeIdx && n.Children[i+1].Kind == NPunct && n.Children[i+1].Text() == ":" {
			fieldName := ch.Name
			if lay.SigFields[fieldName] {
				// 字段名（pub 降级）+ ':' + 包装值。
				b.WriteString(e.ctx.emittedFieldName(lay.Name, fieldName))
				b.WriteString(":")
				valStart := i + 2
				valEnd := valStart
				depth := 0
			collectVal:
				for j := valStart; j < closeIdx; j++ {
					t := n.Children[j].Text()
					switch t {
					case "(", "[", "{":
						depth++
					case ")", "]", "}":
						if depth > 0 {
							depth--
						}
					case ",":
						if depth == 0 {
							break collectVal
						}
					}
					valEnd = j + 1
				}
				e.emitSigFieldValue(n.Children[valStart:valEnd], b)
				i = valEnd - 1 // 下一轮从逗号继续（原样透传）
				continue
			}
		}
		// 其余节点原样透传（含逗号、trivia —— trivia 忽略空白对拍无影响，但保留更安全）。
		e.emitNode(ch, b)
	}
}

// emitSigFieldValue 对 sig 字段的显式值做三档包装：
//   - 裸字面量 / 变量 / selector → Signal.New(expr)
//   - 含 sig 读的表达式 → Signal.Computed(func() T {return expr})
//   - 已是 Signal.New/Computed/裸 sig 链 → 透传
func (e *Emitter) emitSigFieldValue(vals []*Node, b *strings.Builder) {
	var expr strings.Builder
	for _, v := range vals {
		expr.WriteString(v.Text())
	}
	text := strings.TrimSpace(expr.String())
	// 透传档：已是 Signal.New / Computed / 裸 sig 标识符调用。
	if strings.Contains(text, ".New(") || strings.Contains(text, ".Computed(") {
		for _, v := range vals {
			e.emitNode(v, b)
		}
		return
	}
	// computed 档：表达式里含 sig 读（Bind 指向 sig 的标识符）。
	if e.exprHasSigReadNodes(vals) {
		b.WriteString(e.ctx.signalPrefix())
		b.WriteString(".Computed(func() any {return ")
		for _, v := range vals {
			e.emitNode(v, b)
		}
		b.WriteString("})")
		return
	}
	// 字面量档：Signal.New(expr)。
	b.WriteString(sigNewCall(text, e.ctx.signalPrefix()))
}

// exprHasSigRead 判断值节点里是否含 sig 读（递归查 Bind.Sig）。
func (e *Emitter) exprHasSigReadNodes(vals []*Node) bool {
	found := false
	for _, v := range vals {
		walk(v, func(n *Node) bool {
			if found {
				return false
			}
			if n.Kind == NIdent && n.Bind != nil && n.Bind.IsSig() && !e.ctx.resolver.IsDeclName(n) {
				found = true
				return false
			}
			return true
		})
	}
	return found
}

// sigNewCall 生成 `Signal.New(expr)` 文本（prefix 为包名前缀）。
func sigNewCall(expr, prefix string) string {
	return prefix + ".New(" + expr + ")"
}

// writeFieldAssign 写一个字段赋值 `name:value,`（name 走 pub 降级）。
func (e *Emitter) writeFieldAssign(b *strings.Builder, name string, lay *structDefaultLayout, value string) {
	b.WriteString(e.ctx.emittedFieldName(lay.Name, name))
	b.WriteString(":")
	b.WriteString(value)
	b.WriteString(",")
}

// ---------------------------------------------------------------------------
// adaptPtrCompositeArgs：期望 *T 而实参写作裸 T{...} 时补 '&'
// ---------------------------------------------------------------------------

// collectPtrArgs 扫描所有调用点，对期望类型为 *T、实参为裸 T{...}（无 & 前缀、
// 非 pkg.T）的 NCompositeLit 节点，标记到 c.ptrArgs，emit 期补 '&'。
// 期望类型来源：本文件函数声明的参数类型（FuncView.ParamsList）；外部包函数/方法
// 走 queryExternalType 注入点（默认磁盘 go/types，wasm 可注入）。
func (c *EmitCtx) collectPtrArgs(root *Node) {
	if root == nil || c.resolver == nil {
		return
	}
	walk(root, func(n *Node) bool {
		if n.Kind != NCall {
			return true
		}
		v, _ := n.View.(*CallView)
		if v == nil || v.Paren == nil {
			return true
		}
		segs := splitTopParenSegs(v.Paren)
		for idx, seg := range segs {
			if len(seg) == 0 {
				continue
			}
			// 段首节点即实参（NCompositeLit 或 &NCompositeLit）。
			arg := seg[0]
			// 排除 &T{...}（已带取址）。
			if arg.Kind == NUnary && len(arg.Children) > 0 && arg.Children[0].Kind == NPunct && arg.Children[0].Text() == "&" {
				continue
			}
			if arg.Kind != NCompositeLit || len(arg.Children) == 0 {
				continue
			}
			// 字面量类型名（裸标识符，排除 pkg.T selector）。
			tn := arg.Children[0]
			if tn.Kind != NIdent || tn.Name == "" {
				continue
			}
			// 查期望类型。
			expect := c.callParamType(v.Callee, idx)
			if !strings.HasPrefix(expect, "*") {
				continue
			}
			elem := strings.TrimSpace(strings.TrimPrefix(expect, "*"))
			if elem != tn.Name {
				continue
			}
			c.ptrArgs[arg] = true
		}
		return true
	})
}

// callParamType 返回调用 callee 的第 idx 个参数期望类型文本（源码口径）。
func (c *EmitCtx) callParamType(callee *Node, idx int) string {
	if callee == nil {
		return ""
	}
	if callee.Kind == NIdent {
		bd := c.resolver.LookupFrom(callee, callee.Name)
		if bd != nil && bd.Kind == BFunc && bd.Decl != nil && bd.Decl.Kind == NFunc {
			fv, ok := bd.Decl.View.(*FuncView)
			if ok && idx < len(fv.ParamsList) && fv.ParamsList[idx].Type != nil {
				return TypeOf(fv.ParamsList[idx].Type).String()
			}
		}
		return ""
	}
	if callee.Kind == NSelector {
		// selector 调用：取 receiver 变量名与方法名，走外部类型查询注入点。
		recvName, method := "", ""
		walk(callee, func(n *Node) bool {
			if n.Kind == NSelector {
				if n.Children[0].Kind == NIdent {
					recvName = n.Children[0].Name
				}
				if n.Children[len(n.Children)-1].Kind == NIdent {
					method = n.Children[len(n.Children)-1].Name
				}
				return false
			}
			return true
		})
		if recvName != "" && method != "" {
			pkg, ctor := recvCtorCall(recvName, callee, c.resolver)
			if pkg != "" && ctor != "" {
				importPath := ""
				for _, sp := range importSpecs(astRoot(callee)) {
					if sp.alias == pkg {
						importPath = sp.path
						break
					}
				}
				if importPath != "" {
					if t, ok := queryExternalType(importPath, ctor, method, idx); ok && t != "" {
						return t
					}
				}
			}
		}
	}
	return ""
}
