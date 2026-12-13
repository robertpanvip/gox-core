package compiler

// qualify_import.go —— 把「依赖包 .gx 扫描出的组件契约」转换成「调用方视角」的契约快照。
//
// 背景：scanSiblingContracts 扫的是同包兄弟 .gx，字段名/类型名就是 Go 侧名字
// （同包 props 字段多为私有小写，生成 CardProps{title:...} 合法）。但跨包引用
// 组件库（widgets.Card）时，props 结构的字段在 Go 侧是 pub 导出的（Title），
// 且类型名必须带包限定（widgets.CardProps）。本文件做这层视角转换：
//   - Comps 的 value（props 类型名）加 `alias.` 前缀；key 保留导出名（Card），
//     供 JSX 书写名 card 经大小写还原后命中；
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
		out.Comps[name] = q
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
