// emit_structdefaults.go —— struct 字段默认值：布局收集/剥离、具名字面量补全、genD 掩码函数、sig 字段三档包装、跨文件 snapshot 合并。
// 从 emit_defaults.go 按特性机械拆分，函数体逐字不变。
package compiler

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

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
			lay.Apply = buildApplyLayout(lay)
		}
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
	lay.Apply = buildApplyLayout(lay)
	return lay
}

// buildApplyLayout 按声明序为有默认值的普通（非 sig）字段分配 genD 位。
// 达到 maxApplyDefaultBits 即标记 overflow 并停止；不足 minApplyDefaultFields 或
// overflow 时返回 nil（消费端对 nil 与 overflow 走同一条内联路径，产物一致）。
// 主 struct 构建与兄弟文件 snapshot 重建共用本函数，避免两处循环各写一遍。
func buildApplyLayout(lay *structDefaultLayout) *applyLayout {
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
	if len(apply.Slots) < minApplyDefaultFields || apply.Overflow {
		return nil
	}
	return apply
}

// fieldDefaultFromChildren 从字段节点提取 `= expr` 的表达式文本与需 drop 的节点。
// 建树阶段 parseField 已把 `=` 后的表达式建成完整子树并旁挂到 MemberDefault，
// 这里直接取子树文本（TypeText）并把子树根交给 markTreeDrop 递归 drop，无需再
// 逐叶扫描 Children 拼文本（原实现与函数参数默认值同属散叶建树欠债）。
// 返回 ("", nil) 表示字段无默认值。
func fieldDefaultFromChildren(f *Node) (string, []*Node) {
	def := f.MemberDefault
	if def == nil {
		return "", nil
	}
	var nodes []*Node
	for _, ch := range f.Children {
		if ch.Kind == NPunct && ch.Text() == "=" {
			nodes = append(nodes, ch) // '=' 叶子
			break
		}
	}
	nodes = append(nodes, def) // 子树根，markTreeDrop 递归 drop 整棵
	return TypeText(def), nodes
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
	fnName = c.emittedTypeName(fnName)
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

func (c *EmitCtx) emittedFieldName(typeName, field string) string {
	// 私有字段保护：若该名字是本文件的私有字段声明（可能与同名 pub 方法/声明
	// 共用 nameCase 映射），保持小写书写名，不用被 pub 污染的全局映射。
	// 注意：只对「确实存在私有字段声明」的名字生效——补全字段、pub 字段不受影响。
	if c.privateFields[field] {
		return field
	}
	// 字段 pub 降级：大写字段若被 nameCase 映射则用映射名。
	if mapped, ok := c.nameCase[field]; ok {
		return mapped
	}
	return field
}

// ---------------------------------------------------------------------------
// emit 期消费：调用点补默认参数 / 对象字面量补全 / sig 字段包装
// ---------------------------------------------------------------------------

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
	// 泛型实例化类型 valueCell[T]{}：typeNode 是 valueCell 名字叶，类型实参 [T]
	// 是它之后、'{' 之前的散叶。lay.EmittedType 只含类型名，需把 [T] 原样补上，
	// 否则产出 valueCell{}（丢失实例化，无法编译）。
	for i := 1; i < openIdx; i++ {
		c := n.Children[i]
		if c.Kind == NTrivia {
			continue
		}
		lit.WriteString(c.Text())
	}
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
		fnName := e.ctx.emittedTypeName("genD" + lay.Name)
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
		// 【AST 4b】值可能是结构化子树（NBinary/NCall…），Text() 对内部节点为空；
		// 用 nodeFlatText 递归拼出子树原文，保持与散叶时逐叶 Text 拼接一致。
		expr.WriteString(nodeFlatText(v))
	}
	text := strings.TrimSpace(expr.String())
	// 透传档：已是 Signal.New / Computed / 裸 sig 标识符调用。
	// GX 源用小写书写外部符号（Signal.new / Signal.computed），emit 时由 external
	// 口径还原为大写（.New/.Computed）；必须在【原始文本】上同时识别小写形式，
	// 否则小写 new 会被误判为普通字面量，二次包装成 Signal.New(Signal.new(...))。
	if strings.Contains(text, ".New(") || strings.Contains(text, ".Computed(") ||
		strings.Contains(text, ".new(") || strings.Contains(text, ".computed(") {
		for _, v := range vals {
			e.emitNode(v, b)
		}
		return
	}
	// 裸 sig 标识符透传：值就是单个 sig 变量（如 `sig open=...; return &S{open:open}`），
	// 该变量本身就是 Signal 对象，直接透传；若走 computed 档会包成
	// Signal.Computed(func() any{return open()})，类型变 Signal[any] 与字段
	// Signal[T] 不符（见 modal/popover 的 newXState）。
	// 用 text 判定形态（vals 可能含 trivia 叶）：去空白后是单个标识符，且它
	// 绑定为 sig 变量，才透传其 Signal 对象。
	if isBareIdent(text) {
		for _, v := range vals {
			if v.Kind == NIdent && v.Bind != nil && v.Bind.IsSig() {
				b.WriteString(e.identName(v))
				return
			}
		}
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

// isBareIdent 判断文本是否为单个 Go 标识符（字母/下划线开头，后续字母数字下划线）。
func isBareIdent(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || (i > 0 && r >= '0' && r <= '9') {
			continue
		}
		return false
	}
	return true
}
