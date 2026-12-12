package typecheck

// external_method_param.go —— 外部包方法实参的期望类型查询（供 AST 建树阶段消费）。
//
// 场景：handle := app.use(...); handle.render(build, { Title: ... }) 里的裸对象字面量
// 应按 *Handle.Render 第 argIdx 参数类型 app.WindowConfig 补全。本文件给出基于 go/types
// 底座的精确查询：走 Lookup 虚拟 FS（磁盘 DiskLookup / wasm embedstd.Lookup 均可），
// 不 fork go list、不读真实磁盘，故 js/wasm 可用。
//
// decided=false 表示包/构造函数/方法/参数任一不可信（未解析依赖、部分包等），
// 调用方回退轻量文本签名法，保证零行为回归。

import "go/types"

// MethodParamTypeByPath 便捷入口：每次新建 Importer 会话。
// 需要跨查询复用类型图的调用方请持有 *Importer 并调用其方法。
func MethodParamTypeByPath(lookup Lookup, path, ctorFn, methodName string, argIdx int) (string, bool) {
	return NewImporter(lookup).MethodParamTypeByPath(path, ctorFn, methodName, argIdx)
}

// MethodParamTypeByPath 在持有会话上查询，复用 in 内已缓存的类型图。
//
// 解析链：ctorFn 构造函数的首个返回类型（*Handle）→ 剥指针/别名得 receiver 具名类型
// → 该类型 methodName 方法（lookupMethod 兼容 T/*T 与首字母大写）→ 第 argIdx 参数类型。
//
// 返回类型文本口径与 compiler 文本签名法一致：同包类型去限定（WindowConfig），
// 外包类型保留包名末段（scene.Instance），便于调用方按源码 import 别名补前缀。
// 签名不可信（含 invalid 类型）或任何环节查不到时返回 ("", false)。
func (in *Importer) MethodParamTypeByPath(path, ctorFn, methodName string, argIdx int) (string, bool) {
	if path == "" || ctorFn == "" || methodName == "" || argIdx < 0 {
		return "", false
	}
	ip, err := in.im.Import(path)
	if err != nil || ip == nil || !in.PackageComplete(path) {
		return "", false
	}
	// 构造函数：lookupPathType 已含「原名 + 首字母大写」容错（GX 小写 use → Go Use）。
	ctorObj := lookupPathType(ip, ctorFn)
	ctor, _ := ctorObj.(*types.Func)
	if ctor == nil {
		return "", false
	}
	csig, ok := ctor.Type().(*types.Signature)
	if !ok || csig.Results().Len() == 0 {
		return "", false
	}
	// 首个返回类型 → receiver 具名类型（剥指针与别名：*Handle → Handle）。
	recv := csig.Results().At(0).Type()
	if p, ok := recv.(*types.Pointer); ok {
		recv = p.Elem()
	}
	recv = types.Unalias(recv)
	// 查方法：lookupMethod 内部兼容值/指针接收者；再试首字母大写（GX pub 小写降级）。
	m := lookupMethod(recv, methodName)
	if m == nil {
		m = lookupMethod(recv, upperFirst(methodName))
	}
	if m == nil {
		return "", false
	}
	msig, ok := m.Type().(*types.Signature)
	if !ok || argIdx >= msig.Params().Len() || !signatureComplete(msig) {
		return "", false
	}
	pt := msig.Params().At(argIdx).Type()
	q := func(p *types.Package) string {
		if p == nil {
			return ""
		}
		if p.Path() == path { // 同包（外部包）类型去限定，调用方按源码别名补前缀
			return ""
		}
		return p.Name()
	}
	text := types.TypeString(pt, q)
	if text == "" {
		return "", false
	}
	return text, true
}
