package compiler

// packagecontracts.go — 同包跨文件组件契约的预扫描与注入。
//
// 背景：widgets 等组件库按「逐文件 gox build a.gx -o a.go」转译（见 Makefile
// gxbuild）。单文件转译时编译器看不到同包兄弟文件里 `func Popover(props PopoverProps)`
// 的签名，于是 <Popover/> 调用退化成老式 scene.Props getter-map；但 Popover
// 迁移后签名是 struct，map 传给 struct 参数直接编译失败。
//
// 解法：编译单个文件前，CLI 扫描同目录所有 .gx（排除自身），用本文件管线的
// 同一批纯提取函数（collectStructTypes / collectSignalFieldDecls / ...）构建
// 一张包级契约表 PackageContracts，注入编译管线。管线在收集到本文件四张表后
// 与注入表合并，使跨文件组件调用命中 struct props 契约。
//
// 注入是纯增量的：单文件模式（无注入）行为零变化；兄弟文件扫描失败/无契约时
// 表为空，等价于原行为。

// PackageContracts 是一组同包兄弟源文件预扫描出的组件契约。
// 字段非导出：CLI 只负责构造与透传，不直接读取内部表。
type PackageContracts struct {
	comps   map[string]string        // 组件名 → props struct 类型名
	structs map[string]*structInfo   // 类型名 → struct 字段表（含默认值）
	sigs    signalFieldTable         // sig 字段表（响应式保鲜 + kebab 映射）
	defs    fieldDefaultTable        // 字段默认值表（缺失字段补全）
}

// ScanPackageContracts 扫描一组同包 .gx 源码（key 为文件路径，仅用于诊断），
// 汇总所有组件契约。提取顺序与本文件管线一致：
// sig 字段 / struct 字段 / 组件签名在未标记 token 上提取（collectAndStripFieldDefaults
// 会标记 Skip，故放最后），随后挂上字段默认值。
func ScanPackageContracts(sources map[string]string) *PackageContracts {
	pc := &PackageContracts{
		comps:   map[string]string{},
		structs: map[string]*structInfo{},
		sigs:    signalFieldTable{sig: map[string]map[string]string{}, all: map[string]map[string]string{}},
		defs:    fieldDefaultTable{},
	}
	for _, src := range sources {
		toks := New(src).AllTokens()
		defs := collectAndStripFieldDefaults(toks)
		decls := collectSignalFieldDecls(toks)
		sigs := buildSignalFieldTable(toks, decls)
		// 与本文件管线一致：collectStructTypes 前先降级 sig 字段，否则
		// `sig label string` 会被 parseStructField 误读成字段名为 "sig"。
		toks = downgradeSignalFields(toks, decls)
		// 与本文件管线一致：collectStructTypes 前先跑 pub 提升，使 structs
		// 表里的字段名是 Go 侧真实名字（如 `pub sig title` → Title）。调用方
		// 的 JSX 对象字面量键名据此生成，必须与提升后的字段名一致。
		// sig 表在上面（提升前）已建好，保留书写名供 sig 判定使用。
		toks = transformPub(toks, map[string]string{})
		structs := collectStructTypes(toks)
		comps := collectCompContracts(toks, structs)
		attachFieldDefaults(structs, defs)

		for k, v := range comps {
			pc.comps[k] = v
		}
		for k, v := range structs {
			pc.structs[k] = v
		}
		for typeName, fields := range sigs.sig {
			if pc.sigs.sig[typeName] == nil {
				pc.sigs.sig[typeName] = map[string]string{}
			}
			for f, t := range fields {
				pc.sigs.sig[typeName][f] = t
			}
		}
		for typeName, fields := range sigs.all {
			if pc.sigs.all[typeName] == nil {
				pc.sigs.all[typeName] = map[string]string{}
			}
			for f, t := range fields {
				pc.sigs.all[typeName][f] = t
			}
		}
		for typeName, fields := range defs {
			if pc.defs[typeName] == nil {
				pc.defs[typeName] = map[string]*fieldDefault{}
			}
			for f, d := range fields {
				pc.defs[typeName][f] = d
			}
		}
	}
	return pc
}

// IsEmpty 报告契约表是否为空（无任何组件签名）。CLI 可据此跳过注入。
func (pc *PackageContracts) IsEmpty() bool {
	return pc == nil || len(pc.comps) == 0
}

// mergeFieldDefaults 把外部字段默认值表并入本文件表。本文件已有项优先（同名
// struct 定义以本文件为准），只补本文件缺失的项。
func mergeFieldDefaults(dst fieldDefaultTable, pc *PackageContracts) {
	if pc == nil {
		return
	}
	for typeName, fields := range pc.defs {
		if dst[typeName] == nil {
			dst[typeName] = map[string]*fieldDefault{}
		}
		for f, d := range fields {
			if _, exists := dst[typeName][f]; !exists {
				dst[typeName][f] = d
			}
		}
	}
}

// mergeSignalFields 把外部 sig 字段表并入本文件表。同名类型以本文件为准。
func mergeSignalFields(dst *signalFieldTable, pc *PackageContracts) {
	if pc == nil {
		return
	}
	for typeName, fields := range pc.sigs.sig {
		if dst.sig[typeName] == nil {
			dst.sig[typeName] = map[string]string{}
		}
		for f, t := range fields {
			if _, exists := dst.sig[typeName][f]; !exists {
				dst.sig[typeName][f] = t
			}
		}
	}
	for typeName, fields := range pc.sigs.all {
		if dst.all[typeName] == nil {
			dst.all[typeName] = map[string]string{}
		}
		for f, t := range fields {
			if _, exists := dst.all[typeName][f]; !exists {
				dst.all[typeName][f] = t
			}
		}
	}
}

// mergeContracts 把外部组件契约与 struct 字段表并入本文件表。本文件已有项优先。
func mergeContracts(comps map[string]string, structs map[string]*structInfo, pc *PackageContracts) {
	if pc == nil {
		return
	}
	for name, typ := range pc.comps {
		if _, exists := comps[name]; !exists {
			comps[name] = typ
		}
	}
	for name, info := range pc.structs {
		if _, exists := structs[name]; !exists {
			structs[name] = info
		}
	}
}

// contractStructs 取出外部 struct 字段表供 objectlit 补全使用。
func contractStructs(pc *PackageContracts) map[string]*structInfo {
	if pc == nil {
		return nil
	}
	return pc.structs
}
