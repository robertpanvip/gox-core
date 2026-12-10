package typecheck

// implements_bykey.go —— 统一类型判定的底层入口。
//
// 「类型判定」全仓只此一套 go/types 实现：Importer 的 srcImporter（Lookup 虚拟 FS +
// 递归 importer + 跨会话缓存）。此前 gxcore 另有一套 typeAuthority（importer.Default +
// 现场递归 Check），与此处重复且依赖磁盘 GOROOT、wasm 不可用。现在 gxcore 权威层委托
// 本函数，删去那套重复实现；对外 API 与行为保持不变。
//
// 本函数按 import path + 类型名判定 implements，供「已知两个 typeKey」的调用方
// （gxcore.Workspace.Implementations）使用——与 Implementations(src,cursor) 的光标入口
// 互补：后者从源码光标发现接口，前者在两个已解析类型间做身份判定。
//
// P1-1：新增加基于持久 *Importer 的 (*Importer).ImplementsByPath，让 gxcore 权威层
// 跨多次查询复用同一类型图（包级便捷函数仍可用，内部新建会话，行为不变）。
// P1-2：接口/候选签名含 invalid 时 decided=false，不把不可信的 false 当权威。

import (
	"go/types"
	"unicode"
)

// ImplementsByPath 判定 cand(candPath/candName) 是否实现 iface(ifacePath/ifaceName)。
//
// 包由 lookup 提供的虚拟 FS 解析（源码可来自 workspace 降级、磁盘 GOROOT 或 go:embed），
// 依赖递归加载，跨调用缓存于新建的 Importer 会话。
//
// 第二个返回值 decided=false 表示权威层不可用/不可信（包加载失败、类型缺失或
// 目标签名含未解析依赖），调用方应回退轻量签名匹配，保证零行为回归。decided=true
// 时 ok 即权威结论。
//
// 同时检查 T 与 *T：指针接收者方法只在 *T 方法集，与 gxcore 权威层语义一致。
//
// 这是便捷入口：每次新建 Importer 会话。需要跨查询复用类型图的调用方请持有
// *Importer 并调用 (*Importer).ImplementsByPath。
func ImplementsByPath(lookup Lookup, ifacePath, ifaceName, candPath, candName string) (ok, decided bool) {
	return NewImporter(lookup).ImplementsByPath(ifacePath, ifaceName, candPath, candName)
}

// ImplementsByPath 在持有会话上判定 implements，复用 in 内已缓存的类型图。
// 语义与包级 ImplementsByPath 完全一致（含 P1-2 可信度闸门）。
func (in *Importer) ImplementsByPath(ifacePath, ifaceName, candPath, candName string) (ok, decided bool) {
	ip, err := in.im.Import(ifacePath)
	if err != nil || ip == nil {
		return false, false
	}
	cp := ip
	if candPath != ifacePath {
		cp, err = in.im.Import(candPath)
		if err != nil || cp == nil {
			return false, false
		}
	}

	// P1-1 完整性闸门：涉事包只要有一个是部分包（有文档降级失败被跳过），
	// 方法集就不可信——缺失的方法不在类型图里，会伪装成"不存在"而误报权威
	// false。此时不给结论，让调用方回退轻量图。
	if !in.PackageComplete(ifacePath) || !in.PackageComplete(candPath) {
		return false, false
	}

	iObj := lookupPathType(ip, ifaceName)
	cObj := lookupPathType(cp, candName)
	if iObj == nil || cObj == nil {
		return false, false
	}
	ifaceType, isIface := types.Unalias(iObj.Type()).Underlying().(*types.Interface)
	if !isIface {
		return false, false
	}
	ct := types.Unalias(cObj.Type())

	// P1-2 可信度闸门：接口签名含未解析依赖 → 不给权威结论（连 true 也不给，
	// 因为缺失依赖可能让接口方法集变小而产生假阳性）。
	if !interfaceComplete(iObj.Type()) {
		return false, false
	}

	// 候选侧可信度闸门（code review P1-2 补齐）：必须在给出任何权威结论之前检查。
	// go/types 对 invalid 类型宽容——含缺失嵌入成员的类型（struct{ missing.Base }）
	// 会让 types.Implements 返回假的 true，而缺失方法会造成假的 false；两者都不可信。
	// 此前闸门只在 false 之后检查，true 分支直接放行，正是这类假阳性的来源。
	if !methodsComplete(ct) {
		return false, false
	}

	if types.Implements(ct, ifaceType) {
		return true, true
	}
	if canPtr(ct) && types.Implements(types.NewPointer(ct), ifaceType) {
		return true, true
	}
	return false, true
}

// lookupPathType 在包 scope 查类型名。GX 的 pub 声明降级时首字母大写，
// 故先按原名查、再按大写首字母查（与 gxcore 权威层 lookupTypeName 同语义）。
func lookupPathType(p *types.Package, name string) types.Object {
	if p == nil || name == "" {
		return nil
	}
	if o := p.Scope().Lookup(name); o != nil {
		return o
	}
	r := []rune(name)
	if len(r) > 0 && unicode.IsLower(r[0]) {
		r[0] = unicode.ToUpper(r[0])
		if o := p.Scope().Lookup(string(r)); o != nil {
			return o
		}
	}
	return nil
}

// canPtr 排除无法取指针的类型（接口自身、未实例化的泛型类型参数）。
func canPtr(t types.Type) bool {
	if t == nil {
		return false
	}
	if _, isIface := t.Underlying().(*types.Interface); isIface {
		return false
	}
	if named, ok := t.(*types.Named); ok && named.TypeParams() != nil && named.TypeParams().Len() > 0 {
		return false
	}
	return true
}
