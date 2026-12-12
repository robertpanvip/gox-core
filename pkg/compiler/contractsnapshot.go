package compiler

// contractsnapshot.go — PackageContracts 的只读导出视图。
//
// PackageContracts 的内部表（comps/structs/sigs/defs）均为非导出类型，外部
// 前端（如 pkg/frontast）无法直接读取。本文件提供一份稳定的、由基本类型
// 构成的快照，供跨文件组件契约场景下的字节对拍与前端降级使用。
//
// 快照是纯增量：不改变 PackageContracts 的构造、合并与管线注入行为。

// ContractSnapshot 是同包兄弟文件预扫描出的组件契约快照（只读）。
type ContractSnapshot struct {
	// Comps 组件名 → props struct 类型名（如 Card → CardProps），键为 Go 侧名字
	// （本文件 pub 提升前书写名；与 collectCompContracts 输出一致）。
	Comps map[string]string
	// Structs 类型名 → 字段结构（字段名 → 类型文本，含声明顺序）。
	Structs map[string]*ContractStruct
	// SigFields 类型名 → sig 字段名 → 字段类型文本（书写名，JSX props sig 判定用）。
	SigFields map[string]map[string]string
	// AllFields 类型名 → 所有字段名 → 类型文本（书写名，链式 selector 用）。
	AllFields map[string]map[string]string
	// Defaults 类型名 → 字段名 → 默认值信息。
	Defaults map[string]map[string]ContractFieldDefault
}

// ContractStruct 是一个具名 struct 的字段结构与声明顺序。
type ContractStruct struct {
	Name   string
	Fields map[string]string // 字段名 → 类型文本
	Order  []string          // 字段声明顺序
}

// ContractFieldDefault 是一个字段的默认值信息。
type ContractFieldDefault struct {
	Expr  string // 默认值表达式文本（无空白，如 "9"、"\"x\""、"true"）
	IsSig bool   // 是否 sig 字段（补全时须包 Signal.New）
}

// Snapshot 把内部契约表转成只读导出快照。pc 为 nil 时返回 nil。
// 返回的结构全部是新分配的副本，调用方修改不影响内部表。
func (pc *PackageContracts) Snapshot() *ContractSnapshot {
	if pc == nil {
		return nil
	}
	snap := &ContractSnapshot{
		Comps:     map[string]string{},
		Structs:   map[string]*ContractStruct{},
		SigFields: map[string]map[string]string{},
		AllFields: map[string]map[string]string{},
		Defaults:  map[string]map[string]ContractFieldDefault{},
	}
	for name, typ := range pc.comps {
		snap.Comps[name] = typ
	}
	for name, info := range pc.structs {
		if info == nil {
			continue
		}
		cs := &ContractStruct{Name: info.name, Fields: map[string]string{}, Order: append([]string(nil), info.order...)}
		for f, t := range info.fields {
			cs.Fields[f] = t
		}
		snap.Structs[name] = cs
	}
	for typ, fields := range pc.sigs.sig {
		m := map[string]string{}
		for f, t := range fields {
			m[f] = t
		}
		snap.SigFields[typ] = m
	}
	for typ, fields := range pc.sigs.all {
		m := map[string]string{}
		for f, t := range fields {
			m[f] = t
		}
		snap.AllFields[typ] = m
	}
	for typ, fields := range pc.defs {
		m := map[string]ContractFieldDefault{}
		for f, d := range fields {
			if d == nil {
				continue
			}
			m[f] = ContractFieldDefault{Expr: tokensCompactText(d.tokens), IsSig: d.isSig}
		}
		snap.Defaults[typ] = m
	}
	return snap
}

// tokensCompactText 把默认值 token 序列拼成无空白文本（诊断/前端消费）。
func tokensCompactText(toks []Token) string {
	var b []byte
	for _, t := range toks {
		if t.Kind == Space || t.Kind == Newline || t.Kind == EOF {
			continue
		}
		b = append(b, t.Text...)
	}
	return string(b)
}
