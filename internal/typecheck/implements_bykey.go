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

import (
	"go/types"
	"unicode"
)

// ImplementsByPath 判定 cand(candPath/candName) 是否实现 iface(ifacePath/ifaceName)。
//
// 包由 lookup 提供的虚拟 FS 解析（源码可来自 workspace 降级、磁盘 GOROOT 或 go:embed），
// 依赖递归加载，跨调用缓存于新建的 Importer 会话。
//
// 第二个返回值 decided=false 表示权威层不可用（包/类型加载失败），调用方应回退轻量
// 签名匹配，保证零行为回归。decided=true 时 ok 即权威结论。
//
// 同时检查 T 与 *T：指针接收者方法只在 *T 方法集，与 gxcore 权威层语义一致。
func ImplementsByPath(lookup Lookup, ifacePath, ifaceName, candPath, candName string) (ok, decided bool) {
	in := NewImporter(lookup)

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
