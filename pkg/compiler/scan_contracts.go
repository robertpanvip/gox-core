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
		Comps:       map[string]string{},
		Structs:     map[string]*syntaxapi.ContractStruct{},
		SigFields:   map[string]map[string]string{},
		AllFields:   map[string]map[string]string{},
		Defaults:    map[string]map[string]syntaxapi.ContractFieldDefault{},
		PackageSigs:      map[string]bool{},
		NameCase:         map[string]string{},
		PackageVoidFuncs: map[string]bool{},
		PubFields:        map[string]map[string]bool{},
		PrivateMembers:   map[string]bool{},
	}
	// 两遍扫描：第一遍解析全部文件并汇总包级 struct 字段表，第二遍用完整字段表
	// 判定组件契约。这样同包跨文件共享 Props 类型（如 iconSet.gx 的 iconXxx 复用
	// icon.gx 声明的 IconProps）也能进入契约，JSX 调用自动走强类型路径。
	type parsedFile struct {
		root *Node
		r    *Resolver
	}
	var files []parsedFile
	pkgFields := map[string]map[string]*Binding{}
	for _, src := range sources {
		root := Parse(src)
		if root == nil {
			continue
		}
		r := Resolve(root)
		files = append(files, parsedFile{root: root, r: r})
		for typeName, fields := range r.fieldTable {
			if pkgFields[typeName] == nil {
				pkgFields[typeName] = map[string]*Binding{}
			}
			for f, b := range fields {
				if pkgFields[typeName][f] == nil {
					pkgFields[typeName][f] = b
				}
			}
		}
	}
	for _, f := range files {
		root, r := f.root, f.r
		// 包级私有符号（私有字段 + 私有方法）收集进快照，供 emit 期豁免
		// selector 右侧成员的 external 大小写还原（见 ContractSnapshot.PrivateMembers）。
		for name := range collectExternalPrivateFields(root, buildNameCase(root, r)) {
			snap.PrivateMembers[name] = true
		}
		// 补全本文件 fieldTable：只补缺失的跨文件 struct，不覆盖本文件定义。
		for typeName, fields := range pkgFields {
			if r.fieldTable[typeName] == nil {
				r.fieldTable[typeName] = map[string]*Binding{}
			}
			for fname, b := range fields {
				if r.fieldTable[typeName][fname] == nil {
					r.fieldTable[typeName][fname] = b
				}
			}
		}
		scanContractsTree(root, r, snap)
		// 包级 sig 变量：sig 降级为包级 var，同包跨文件可见。
		// r.File.Names 是文件(package)作用域，只含顶层声明；struct 字段 sig 不在此。
		if r != nil && r.File != nil {
			for name, b := range r.File.Names {
				if b != nil && b.Kind == BSig {
					snap.PackageSigs[name] = true
				}
			}
		}
		// 无返回值顶层函数：JSX 插值 fragment 的 lambda 返回推断看不到宿主文件
		// 函数声明，据此清单把调用无返回值函数的箭头校正为 void（见 PackageVoidFuncs）。
		if r != nil && r.File != nil {
			for name, b := range r.File.Names {
				if b == nil || b.Kind != BFunc || b.Decl == nil {
					continue
				}
				if !known(declaredFuncReturn(b.Decl)) {
					snap.PackageVoidFuncs[name] = true
				}
			}
		}
		// 顶层 const/func 改名映射：跨文件引用大写 const（C_BG → p_C_BG）、
		// 组件函数（Stage → p_Stage）时兜底。不收 BType——struct 类型名
		// （如 PopoverProps）跨文件靠组件契约按原名匹配，降级会污染 genD 等
		// 契约生成代码（见 TestCompileApiCrossFileDefaults）。BVar 同理排除。
		if r != nil && r.File != nil {
			nc := buildNameCase(root, r)
			for name, b := range r.File.Names {
				if b == nil || (b.Kind != BConst && b.Kind != BFunc) {
					continue
				}
				if mapped, ok := nc[name]; ok {
					if _, exists := snap.NameCase[name]; !exists {
						snap.NameCase[name] = mapped
					}
				}
			}
		}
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
		if snap.PubFields[typeName] == nil {
			snap.PubFields[typeName] = map[string]bool{}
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
				if f.IsPub {
					snap.PubFields[typeName][name] = true
				}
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
