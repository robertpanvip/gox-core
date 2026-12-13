package syntax

import "github.com/robertpanvip/gox-core/pkg/syntaxapi"

// contractsnapshot.go — PackageContracts 的只读导出视图。
//
// PackageContracts 的内部表（comps/structs/sigs/defs）均为非导出类型，外部
// 前端（如 pkg/frontast）无法直接读取。本文件提供一份稳定的、由基本类型
// 构成的快照，供跨文件组件契约场景下的字节对拍与前端降级使用。
//
// 快照是纯增量：不改变 PackageContracts 的构造、合并与管线注入行为。

// ContractSnapshot 是同包兄弟文件预扫描出的组件契约快照（只读）。
type ContractSnapshot = syntaxapi.ContractSnapshot

// ContractStruct 是一个具名 struct 的字段结构与声明顺序。
type ContractStruct = syntaxapi.ContractStruct

// ContractFieldDefault 是一个字段的默认值信息。
type ContractFieldDefault = syntaxapi.ContractFieldDefault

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
