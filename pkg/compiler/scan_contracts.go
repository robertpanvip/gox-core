package compiler

// scan_contracts.go — 跨文件组件契约扫描的 AST 实现（删 syntax 阶段 E-3）。
//
// 对齐 syntax.ScanPackageContracts(...).Snapshot()：从一组同包 .gx 源码提取
// 组件→props struct、struct 字段表、sig 字段、默认值，产出中立 ContractSnapshot。
// 完全基于 compiler 只读 AST（Parse/Resolve/TypeView/FieldView），不依赖 token
// desugar/emit 管线。行为由对拍测试锁定（syntax.ScanPackageContracts 作基准）。

import (
	"strings"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// ScanPackageContracts 扫描一组同包 .gx 源码，产出组件契约快照。
// sources 的 key 为文件路径（仅诊断用，语义只取 value 源码）。
func ScanPackageContracts(sources map[string]string) *syntaxapi.ContractSnapshot {
	snap := &syntaxapi.ContractSnapshot{
		Comps:     map[string]string{},
		Structs:   map[string]*syntaxapi.ContractStruct{},
		SigFields: map[string]map[string]string{},
		AllFields: map[string]map[string]string{},
		Defaults:  map[string]map[string]syntaxapi.ContractFieldDefault{},
	}
	for _, src := range sources {
		root := Parse(src)
		if root == nil {
			continue
		}
		r := Resolve(root)
		scanContractsTree(root, r, snap)
	}
	return snap
}

func scanContractsTree(root *Node, r *Resolver, snap *syntaxapi.ContractSnapshot) {
	// 1) struct 字段表 / sig 字段 / 默认值。
	walk(root, func(n *Node) bool {
		if n.Kind != NType {
			return true
		}
		tv, _ := n.View.(*TypeView)
		if tv == nil || tv.Kind != "struct" || tv.Name == nil || tv.Name.Name == "" {
			return true
		}
		typeName := tv.Name.Name
		cs := &syntaxapi.ContractStruct{Name: typeName, Fields: map[string]string{}}
		if snap.AllFields[typeName] == nil {
			snap.AllFields[typeName] = map[string]string{}
		}
		if snap.SigFields[typeName] == nil {
			snap.SigFields[typeName] = map[string]string{}
		}
		for _, f := range tv.Fields {
			fv, _ := f.View.(*FieldView)
			if fv == nil || len(fv.Names) == 0 {
				continue
			}
			typeText := ""
			if fv.Type != nil {
				typeText = strings.TrimSpace(TypeOf(fv.Type).String())
			}
			defText, _ := fieldDefaultFromChildren(f)
			for _, nm := range fv.Names {
				name := nm.Name
				cs.Order = append(cs.Order, name)
				cs.Fields[name] = typeText
				snap.AllFields[typeName][name] = typeText
				isSig := f.IsSig || isSignalTypeText(typeText)
				if isSig {
					// sig 字段快照存剥掉 Signal[T] 的元素类型（对齐 syntax fieldType）。
					elem := typeText
					if i := strings.Index(elem, "["); i >= 0 && strings.HasSuffix(elem, "]") {
						elem = strings.TrimSpace(elem[i+1 : len(elem)-1])
					}
					snap.SigFields[typeName][name] = elem
				}
				if defText != "" {
					if snap.Defaults[typeName] == nil {
						snap.Defaults[typeName] = map[string]syntaxapi.ContractFieldDefault{}
					}
					snap.Defaults[typeName][name] = syntaxapi.ContractFieldDefault{
						Expr:  strings.Join(strings.Fields(defText), ""),
						IsSig: isSig,
					}
				}
			}
		}
		snap.Structs[typeName] = cs
		return true
	})

	// 2) 组件 → props struct 名（复用 collectCompContracts 的判据）。
	for name, cc := range collectCompContracts(root, r) {
		snap.Comps[name] = cc.PropsType
	}
}
