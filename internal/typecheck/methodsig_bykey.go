package typecheck

// methodsig_bykey.go —— 方法真实签名查询（底座唯一实现）。
//
// MethodSignatureByPath 按 import path + 类型名 + 方法名，用 go/types 的
// 方法集（含值/指针接收者、别名展开）取出方法签名，返回 types.Signature
// 的标准文本（如 `func(x int, y string) bool`）。供 gxcore 方法调用 hover
// 替换硬编码空壳签名 `func (pkg.T) m()`——用户可见的类型文本统一由底座产出。
//
// 与 ImplementsByPath 同源：Lookup 虚拟 FS + 递归 importer + 会话内缓存，
// wasm 可用。decided=false 表示包/类型/方法任一加载失败，调用方回退原文。

import (
	"go/types"
	"unicode"
)

// MethodSignatureByPath 返回 path 包中 typeName 类型的 methodName 方法签名文本。
//
// 同时查 T 与 *T 的方法集（指针接收者方法只在 *T 方法集）。返回签名文本为
// go/types 标准形态（`func(...)` 或 `func(...) Result`），不含 receiver、不含
// 包名限定——调用方按需要拼接展示前缀。
//
// 第二个返回值 decided=false 表示底座不可用（包/类型加载失败或方法不存在），
// 调用方应回退到自己的兜底文本，保证零行为回归。
func MethodSignatureByPath(lookup Lookup, path, typeName, methodName string) (sig string, decided bool) {
	in := NewImporter(lookup)
	ip, err := in.im.Import(path)
	if err != nil || ip == nil {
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

// typeString 生成稳定、无包名噪声的签名文本。 qualifier 对本包返回空串，
// 外部包返回包名末段——方法 hover 的参数类型多为内置/同包类型，读起来干净。
func typeString(s *types.Signature) string {
	q := func(p *types.Package) string {
		if p == nil {
			return ""
		}
		return p.Name()
	}
	return types.TypeString(s, q)
}

// upperFirst 保留给未来按首字母容错查方法名（当前方法名原样精确匹配）。
// 与 lookupPathType 的大小写兼容策略对齐，避免遗漏。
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
