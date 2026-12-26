// emit_contract.go —— 从只读 AST 收集组件契约（component→props struct→字段/sig）。
//
// 对齐 syntax.ScanPackageContracts + buildSignalFieldTable + collectCompContracts，
// 但完全基于 compiler 已有视图（FuncView / TypeInfo / Resolver.fieldTable），
// 不依赖 compiler token 扫描，符合「只读 AST 旁路生成」方向。
//
// 收集结果挂到 EmitCtx，供三处共用：
//   - 强类型组件调用 compCallTyped（func Card(props CardProps) → Card(CardProps{...})）；
//   - sig 字段 prop 分档（透传 / Computed / New）；
//   - For item 精确逃逸（仅普通字段逃逸，sig 字段豁免）。
//
// 跨文件契约通过注入 ContractSnapshot 合并（Round-trip 只读，不改树）。
package compiler

import (
	"strings"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// CompContract 是一个组件的契约：props struct 类型名 + 该 struct 的字段表。
// 字段表用源码书写名（sig 判定用），并标记每个字段是否 sig、字段类型文本。
type CompContract struct {
	PropsType string
	// Fields 书写字段名 → 字段信息。
	Fields map[string]CompField
	// Order 字段声明顺序（供 JSX 组件调用补全缺失字段时按声明序输出）。
	Order []string
	// Defaults 有默认值的字段 → 默认表达式文本（sig 字段也在此，补全时包 Signal.New）。
	Defaults map[string]string
}

// CompField 是 props struct 的一个字段。
type CompField struct {
	Type string // 声明类型文本（sig 字段为剥掉 sig 后的元素类型，如 string）
	Sig  bool   // 是否 sig 字段
}

// collectCompContracts 从 AST 收集本文件的组件契约。
//
// 组件判据：func <Name>(<param> <StructType>) —— 单参数、参数类型是本文件声明的
// 具名 struct（对齐 syntax.collectCompContracts）。结构体字段与 sig 标记取自
// Resolver.fieldTable（收集 struct 时已按 Binding.Sig 标注）。
func collectCompContracts(root *Node, r *Resolver) map[string]*CompContract {
	out := map[string]*CompContract{}
	if root == nil || r == nil {
		return out
	}
	// 本文件具名 struct 类型集合：fieldTable 的 key 即 collectStructFields 登记过的类型。
	structTypes := map[string]bool{}
	for tn := range r.fieldTable {
		structTypes[tn] = true
	}
	// 本文件 struct 的字段声明顺序与默认值：供本文件内 JSX 组件调用补全
	// 缺失 sig 字段（否则生成 nil Signal，运行时调用 props.X() 会 panic）。
	type structMeta struct {
		order    []string
		defaults map[string]string
	}
	meta := map[string]*structMeta{}
	walk(root, func(n *Node) bool {
		if n.Kind != NType {
			return true
		}
		tv, _ := n.View.(*TypeView)
		if tv == nil || tv.Kind != "struct" || tv.Name == nil || tv.Name.Name == "" {
			return true
		}
		m := &structMeta{defaults: map[string]string{}}
		for _, f := range tv.Fields {
			fv, _ := f.View.(*FieldView)
			if fv == nil || len(fv.Names) == 0 {
				continue
			}
			defText, _ := fieldDefaultFromChildren(f)
			def := strings.Join(strings.Fields(defText), "")
			for _, nm := range fv.Names {
				m.order = append(m.order, nm.Name)
				if def != "" {
					m.defaults[nm.Name] = def
				}
			}
		}
		meta[tv.Name.Name] = m
		return true
	})
	walk(root, func(n *Node) bool {
		if n.Kind != NFunc {
			return true
		}
		fv, _ := n.View.(*FuncView)
		if fv == nil || fv.Name == nil || len(fv.ParamsList) != 1 {
			return true
		}
		// 单参数且带类型；类型须是本文件声明的具名 struct。
		p := fv.ParamsList[0]
		if p.Type == nil {
			return true
		}
		ti := TypeOf(p.Type)
		ptName := structTypeName(ti)
		if !structTypes[ptName] {
			return true
		}
		cc := &CompContract{PropsType: ptName, Fields: map[string]CompField{}, Defaults: map[string]string{}}
		for name, b := range r.fieldTable[ptName] {
			cc.Fields[name] = CompField{Type: fieldTypeText(tiForBinding(b)), Sig: b.Sig}
		}
		if m := meta[ptName]; m != nil {
			cc.Order = append(cc.Order, m.order...)
			for f, def := range m.defaults {
				cc.Defaults[f] = def
			}
		}
		out[fv.Name.Name] = cc
		return true
	})
	return out
}

// tiForBinding 从字段 Binding 取类型文本：sig 字段在 Binding.Type 里是 Signal[T]，
// 剥一层得到元素类型（对齐 compiler signalFields.fieldType 存的是元素类型）。
func tiForBinding(b *Binding) string {
	if b == nil {
		return ""
	}
	t := b.Type
	if b.Sig && t.Kind == TGeneric && len(t.Elem) > 0 {
		return t.Elem[0].String()
	}
	if b.Sig {
		s := t.String()
		if i := strings.Index(s, "["); i >= 0 && strings.HasSuffix(s, "]") {
			return s[i+1 : len(s)-1]
		}
	}
	return t.String()
}

func fieldTypeText(s string) string { return strings.TrimSpace(s) }

// structTypeName 从 TypeInfo 取具名 struct 的类型名（限定名取末段；泛型实参忽略）。
func structTypeName(t TypeInfo) string {
	if t.Kind == TGeneric && len(t.Elem) > 0 {
		// Signal[T] / Box[T] 不是 props struct 本身；但 props 类型一般不带泛型。
		return ""
	}
	if t.Name == "" {
		return ""
	}
	return t.Name
}

// mergeContractSnapshot 把外部注入的契约快照并入本文件表（本文件优先，对齐
// syntax.mergeContracts / mergeSignalFields 的「本文件已有项优先」语义）。
// contractFieldName 返回跨文件契约字段在 Go 产物中的字面量名：pub 字段按
// pubonly 规则 upperFirst 到导出名（本文件 nameCase 不含兄弟文件 pub 映射），
// 私有字段保留源码书写名（产物不导出）。PubFields 为空时（如外部包已由
// QualifyImportedSnapshot 统一 upperFirst 的快照）保持原名。
func contractFieldName(snap *syntaxapi.ContractSnapshot, propsType, name string) string {
	if snap.PubFields != nil && snap.PubFields[propsType][name] {
		return upperFirst(name)
	}
	return name
}

func mergeContractSnapshot(dst map[string]*CompContract, snap *syntaxapi.ContractSnapshot) {
	if snap == nil {
		return
	}
	for name, propsType := range snap.Comps {
		if _, exists := dst[name]; exists {
			continue
		}
		cc := &CompContract{PropsType: propsType, Fields: map[string]CompField{}, Defaults: map[string]string{}}
		if st := snap.Structs[propsType]; st != nil {
			for _, f := range st.Order {
				cc.Order = append(cc.Order, contractFieldName(snap, propsType, f))
			}
			for f, t := range st.Fields {
				cc.Fields[contractFieldName(snap, propsType, f)] = CompField{Type: fieldTypeText(t), Sig: false}
			}
		}
		for f, t := range snap.SigFields[propsType] {
			cc.Fields[contractFieldName(snap, propsType, f)] = CompField{Type: fieldTypeText(t), Sig: true}
		}
		// 跨文件字段默认值（含 sig 字段的 Signal.New 补全与 genD mask）。
		for f, d := range snap.Defaults[propsType] {
			uf := contractFieldName(snap, propsType, f)
			cc.Defaults[uf] = d.Expr
			cf := cc.Fields[uf]
			cf.Sig = cf.Sig || d.IsSig
			cc.Fields[uf] = cf
			found := false
			for _, nm := range cc.Order {
				if nm == uf {
					found = true
					break
				}
			}
			if !found {
				cc.Order = append(cc.Order, uf)
			}
		}
		dst[name] = cc
	}
}

// compContract 查一个组件的契约（先精确名，再 pub 书写名）。
func compContract(contracts map[string]*CompContract, name string) *CompContract {
	return contracts[name]
}

// fieldNameNorm 把 JSX 属性名归一为可比形式：丢弃 kebab/snake 分隔符、大写转小写。
// ASCII-only 归一，供 isSigProp / matchCompField 的字段名容错匹配共用。
func fieldNameNorm(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == '-' || r == '_' {
			continue
		}
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		b.WriteRune(r)
	}
	return b.String()
}

// isSigProp 报告组件的某属性字段是否 sig 字段。
func isSigProp(cc *CompContract, field string) bool {
	if cc == nil {
		return false
	}
	if f, ok := cc.Fields[field]; ok {
		return f.Sig
	}
	// kebab/snake → Go 字段名的兜底匹配（对齐 signalFields 书写名匹配）。
	for n, f := range cc.Fields {
		if fieldNameNorm(n) == fieldNameNorm(field) {
			return f.Sig
		}
	}
	return false
}

// collectSigFields 汇总所有组件 props struct 里的 sig 字段书写名。
// 供 JSX 插值路径判断 `props.xxx` 是否 sig getter（读需补 ()）。
func collectSigFields(comps map[string]*CompContract) map[string]bool {
	out := map[string]bool{}
	for _, cc := range comps {
		for name, f := range cc.Fields {
			if f.Sig {
				out[name] = true
			}
		}
	}
	return out
}
