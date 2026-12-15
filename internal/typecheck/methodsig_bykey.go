package typecheck

// methodsig_bykey.go —— 方法真实签名查询（底座唯一实现）。
//
// MethodSignatureByPath 按 import path + 类型名 + 方法名，用 go/types 的
// 方法集（含值/指针接收者、别名展开）取出方法签名，返回 types.Signature
// 的标准文本（如 `func(x int, y string) bool`）。供 gxcore 方法调用 hover
// 替换硬编码空壳签名 `func (pkg.T) m()`——用户可见的类型文本统一由底座产出。
//
// 与 ImplementsByPath 同源：Lookup 虚拟 FS + 递归 importer + 会话内缓存，
// wasm 可用。decided=false 表示包/类型/方法加载失败或签名不可信，调用方回退原文。
//
// P1-1：新增 (*Importer).MethodSignatureByPath 供 gxcore 权威层复用类型图。
// P1-2：方法签名含 invalid（未解析依赖）时 decided=false，不展示不可信签名。

import (
	"go/types"
	"unicode"
)

// MethodSignatureByPath 返回 path 包中 typeName 类型的 methodName 方法签名文本。
//
// 这是便捷入口：每次新建 Importer 会话。需要跨查询复用类型图的调用方请持有
// *Importer 并调用 (*Importer).MethodSignatureByPath。
func MethodSignatureByPath(lookup Lookup, path, typeName, methodName string) (sig string, decided bool) {
	return NewImporter(lookup).MethodSignatureByPath(path, typeName, methodName)
}

// MethodSignatureByPath 在持有会话上查方法签名，复用 in 内已缓存的类型图。
// 语义与包级 MethodSignatureByPath 完全一致（含 P1-2 可信度闸门）。
func (in *Importer) MethodSignatureByPath(path, typeName, methodName string) (sig string, decided bool) {
	ip, err := in.im.Import(path)
	if err != nil || ip == nil {
		return "", false
	}
	// P1-1：部分包的方法集不完整，签名不可信（缺方法可能被误判为"方法不存在"）。
	if !in.PackageComplete(path) {
		return "", false
	}
	obj := lookupPathType(ip, typeName)
	if obj == nil {
		return "", false
	}
	t := types.Unalias(obj.Type())

	// 查方法：先具名类型的完整方法集（含指针接收者），再接口的显式方法。
	// GX 的 pub 小写方法降级时首字母大写（doWork→DoWork），故原名与大写首字母都试。
	m := lookupMethod(t, methodName)
	if m == nil {
		m = lookupMethod(t, upperFirst(methodName))
	}
	if m != nil {
		if s, ok := m.Type().(*types.Signature); ok {
			// P1-2：签名含未解析依赖时不展示，回退调用方原文。
			if !signatureComplete(s) {
				return "", false
			}
			return typeString(s), true
		}
	}
	return "", false
}

// lookupMethod 在类型 t 的方法集里按名字找方法，兼容 T 与 *T。
func lookupMethod(t types.Type, name string) *types.Func {
	if t == nil {
		return nil
	}
	// 接口：显式方法集。
	if iface, ok := t.Underlying().(*types.Interface); ok {
		for i := 0; i < iface.NumMethods(); i++ {
			if m := iface.Method(i); m.Name() == name {
				return m
			}
		}
		return nil
	}
	// 具名/其他类型：值方法集 + 指针方法集。
	for _, recv := range []types.Type{t, types.NewPointer(t)} {
		ms := types.NewMethodSet(recv)
		for i := 0; i < ms.Len(); i++ {
			if m, ok := ms.At(i).Obj().(*types.Func); ok && m.Name() == name {
				return m
			}
		}
	}
	return nil
}

// typeString 生成稳定、无包名噪声的签名文本。 qualifier 对 nil 返回空串，
// 外部包返回包名末段——方法 hover 的参数类型多为内置/同包类型，读起来干净。
// 统一走 FormatType：无同名包歧义时输出与历史一致；同名不同 path 时自动消歧。
func typeString(s *types.Signature) string {
	q := func(p *types.Package) string {
		if p == nil {
			return ""
		}
		return p.Name()
	}
	return FormatType(s, q)
}

// upperFirst 是 typecheck 域的"条件式 Unicode 大写"（仅 IsLower 才转）。
// 刻意不委托 syntaxapi.UpperFirst（Unicode 无条件大写）：二者对 titlecase 字符
// （如 U+01C5 ǅ）行为不同——无条件版得 Ǆ，条件式保持 ǅ。此函数服务方法名容错查找，
// 与 lookupPathType 的大小写兼容策略对齐；语义独立，保留本实现。
func upperFirst(name string) string {
	if name == "" {
		return name
	}
	r := []rune(name)
	if unicode.IsLower(r[0]) {
		r[0] = unicode.ToUpper(r[0])
	}
	return string(r)
}
