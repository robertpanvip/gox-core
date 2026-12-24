package compiler

// qualify_import.go —— 把「依赖包 .gx 扫描出的组件契约」转换成「调用方视角」的契约快照。
//
// 背景与 key 约定：scanSiblingContracts 扫的是同包兄弟 .gx，字段名/类型名就是 Go 侧名字
// （同包 props 字段多为私有小写，生成 CardProps{title:...} 合法）。但跨包引用
// 组件库（widgets.Card）时，props 结构的字段在 Go 侧是 pub 导出的（Title），
// 且类型名必须带包限定（widgets.CardProps）。本文件做这层视角转换：
//   - Comps 的 key 用完整组件身份 `alias.组件名`（如 widgetsA.Card）——跨包同名
//     组件互不覆盖；value（props 类型名）加 `alias.` 前缀；调用点书写名 card 经
//     大小写还原后按限定名命中（emit_jsx_comp.go）；
//   - Structs / SigFields / AllFields / Defaults 的 key 同步换成限定类型名；
//   - 所有字段名 upperFirst（跨包 props 字段必须导出）。
//
// 纯函数：输入快照不被修改，返回新快照。

import (
	"strings"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// QualifyImportedSnapshot 把依赖包契约快照转成调用方（外部包）视角。
// alias 为调用方源码里对该包的 import 别名（如 widgets）。
func QualifyImportedSnapshot(snap *syntaxapi.ContractSnapshot, alias string) *syntaxapi.ContractSnapshot {
	if snap == nil {
		return nil
	}
	qualify := func(typeName string) string {
		if typeName == "" {
			return typeName
		}
		// 已带包限定的类型名不重复加前缀。
		if strings.Contains(typeName, ".") {
			return typeName
		}
		return alias + "." + typeName
	}
	upperFields := func(m map[string]string) map[string]string {
		if m == nil {
			return nil
		}
		out := map[string]string{}
		for f, t := range m {
			out[upperFirst(f)] = t
		}
		return out
	}

	out := &syntaxapi.ContractSnapshot{
		Comps:     map[string]string{},
		Structs:   map[string]*syntaxapi.ContractStruct{},
		SigFields: map[string]map[string]string{},
		AllFields: map[string]map[string]string{},
		Defaults:  map[string]map[string]syntaxapi.ContractFieldDefault{},
	}
	// 类型名映射：原 typeName → 限定 typeName（一份即可，多组件可共享同一 struct）。
	typeQ := map[string]string{}
	for name, propsType := range snap.Comps {
		q := qualify(propsType)
		typeQ[propsType] = q
		// key 用完整组件身份 `alias.组件名`（如 widgetsA.Card），而非裸导出名：
		// 两个依赖包同时导出同名 Card / Button 时互不覆盖，jsxCompCall 按调用点
		// 书写的限定名精确命中（见 emit_jsx_comp.go 的候选名查找顺序）。
		out.Comps[alias+"."+name] = q
		// 小写源码名的 pub 组件（如 iconHouse）导出后为大写（IconHouse），
		// JSX 以导出名 <widgets.IconHouse/> 书写时按大写限定名命中契约。
		if upper := upperFirst(name); upper != name {
			out.Comps[alias+"."+upper] = q
		}
	}
	// 没有 Comps 引用到的 struct 也照常转换（保留信息完整性）。
	for typeName := range snap.Structs {
		if _, ok := typeQ[typeName]; !ok {
			typeQ[typeName] = qualify(typeName)
		}
	}
	for typeName := range snap.SigFields {
		if _, ok := typeQ[typeName]; !ok {
			typeQ[typeName] = qualify(typeName)
		}
	}
	for typeName := range snap.Defaults {
		if _, ok := typeQ[typeName]; !ok {
			typeQ[typeName] = qualify(typeName)
		}
	}
	// 防御（评审 P2-1）：AllFields 的 key 也必须有 typeQ 映射。当前 scan_contracts
	// 对每个 struct 同时初始化 SigFields，使 SigFields 的 key 集合覆盖 AllFields；
	// 但这是隐式不变量——若将来外部注入只含 AllFields 的快照，下面的重定 key 会
	// 得到空串。显式补映射，消除对隐式不变量的依赖（零成本、幂等）。
	for typeName := range snap.AllFields {
		if _, ok := typeQ[typeName]; !ok {
			typeQ[typeName] = qualify(typeName)
		}
	}
	for typeName, st := range snap.Structs {
		q := typeQ[typeName]
		cs := &syntaxapi.ContractStruct{Name: q, Fields: upperFields(st.Fields)}
		for _, f := range st.Order {
			cs.Order = append(cs.Order, upperFirst(f))
		}
		out.Structs[q] = cs
	}
	for typeName, m := range snap.SigFields {
		out.SigFields[typeQ[typeName]] = upperFields(m)
	}
	for typeName, m := range snap.AllFields {
		out.AllFields[typeQ[typeName]] = upperFields(m)
	}
	for typeName, m := range snap.Defaults {
		q := typeQ[typeName]
		dst := map[string]syntaxapi.ContractFieldDefault{}
		for f, d := range m {
			dst[upperFirst(f)] = d
		}
		out.Defaults[q] = dst
	}
	return out
}

// MergeContractSnapshots 把 src 的各契约表并入 dst（同 key 已有项优先）。
//
// key 语义（P0-B 起约定）：Comps 的 key 是完整组件身份 `alias.组件名`（如
// widgetsA.Card），不同依赖包的同名组件 key 不同，合并不再互相覆盖。
// 这是跨包契约合并的唯一实现：module.Project.Build / cmd/gox 单文件 CLI 共用。
func MergeContractSnapshots(dst, src *syntaxapi.ContractSnapshot) {
	if src == nil || dst == nil {
		return
	}
	for k, v := range src.Comps {
		if _, ok := dst.Comps[k]; !ok {
			dst.Comps[k] = v
		}
	}
	for k, v := range src.Structs {
		if _, ok := dst.Structs[k]; !ok {
			dst.Structs[k] = v
		}
	}
	for k, v := range src.SigFields {
		if _, ok := dst.SigFields[k]; !ok {
			dst.SigFields[k] = v
		}
	}
	for k, v := range src.AllFields {
		if _, ok := dst.AllFields[k]; !ok {
			dst.AllFields[k] = v
		}
	}
	for k, v := range src.Defaults {
		if _, ok := dst.Defaults[k]; !ok {
			dst.Defaults[k] = v
		}
	}
}
