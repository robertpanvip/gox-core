package typecheck

// completeness.go —— 类型结果可信度：判定 go/types 产出的签名是否"良构"。
//
// 背景（code review P1）：srcImporter.Import 用 types.Config.Error 收集错误但
// 不中断，依赖无法解析（虚拟 FS 白名单外、缺 std/第三方）时 conf.Check 仍返回
// 一个"部分" Package——未解析的类型被 go/types 记为 types.Typ[types.Invalid]。
// 若把这种部分类型图上的 types.Implements 结果当成权威 false，IDE 会错误地
// 声称"类型不实现接口"，且这种错误极难排查。
//
// 本文件不引入"整个包有无错误"这种粗粒度开关（那会误伤 GX 注入的 signal/list
// 等无关依赖），而是精确检查**目标类型自身的签名**：只要接口/候选的方法签名
// 里出现 invalid 类型，就认为结论不可信，交给调用方回退轻量签名图。
//
// 依此达成报告的约定：完整类型检查才给权威 true/false；目标接口依赖无法解析
// 时不允许给权威结论；无关依赖缺失不影响同包良构类型的判定（零回归）。

import "go/types"

// signatureComplete 报告 sig 的参数与结果类型是否全部良构（不含 invalid）。
func signatureComplete(s *types.Signature) bool {
	if s == nil {
		return false
	}
	seen := map[types.Type]bool{}
	for i := 0; i < s.Params().Len(); i++ {
		if !typeComplete(s.Params().At(i).Type(), seen) {
			return false
		}
	}
	for i := 0; i < s.Results().Len(); i++ {
		if !typeComplete(s.Results().At(i).Type(), seen) {
			return false
		}
	}
	return true
}

// typeComplete 递归判定 t 是否含 invalid 类型。seen 防自引用类型无限递归。
func typeComplete(t types.Type, seen map[types.Type]bool) bool {
	if t == nil {
		return false
	}
	if seen[t] {
		return true
	}
	seen[t] = true
	if b, ok := t.(*types.Basic); ok && b.Kind() == types.Invalid {
		return false
	}
	switch x := t.(type) {
	case *types.Pointer:
		return typeComplete(x.Elem(), seen)
	case *types.Slice:
		return typeComplete(x.Elem(), seen)
	case *types.Array:
		return typeComplete(x.Elem(), seen)
	case *types.Map:
		return typeComplete(x.Key(), seen) && typeComplete(x.Elem(), seen)
	case *types.Chan:
		return typeComplete(x.Elem(), seen)
	case *types.Named:
		if args := x.TypeArgs(); args != nil {
			for i := 0; i < args.Len(); i++ {
				if !typeComplete(args.At(i), seen) {
					return false
				}
			}
		}
		return true
	case *types.Signature:
		return signatureComplete(x)
	case *types.Interface:
		for i := 0; i < x.NumMethods(); i++ {
			s, ok := x.Method(i).Type().(*types.Signature)
			if !ok || !signatureComplete(s) {
				return false
			}
		}
		return true
	case *types.Struct:
		for i := 0; i < x.NumFields(); i++ {
			if !typeComplete(x.Field(i).Type(), seen) {
				return false
			}
		}
		return true
	}
	// TypeParam / Union / 其它：不引入 invalid，视为良构。
	return true
}

// interfaceComplete 判定接口方法的签名是否全部良构。接口依赖无法解析时返回 false。
func interfaceComplete(t types.Type) bool {
	iface, ok := t.Underlying().(*types.Interface)
	if !ok {
		return false
	}
	for i := 0; i < iface.NumMethods(); i++ {
		s, ok := iface.Method(i).Type().(*types.Signature)
		if !ok || !signatureComplete(s) {
			return false
		}
	}
	return true
}

// methodsComplete 判定类型 t（含 *T 方法集）的方法签名是否全部良构。
// 用于 implements=false 时排除"候选方法因依赖缺失被跳过/类型 invalid"的假否定。
func methodsComplete(t types.Type) bool {
	for _, recv := range []types.Type{t, types.NewPointer(t)} {
		ms := types.NewMethodSet(recv)
		for i := 0; i < ms.Len(); i++ {
			f, ok := ms.At(i).Obj().(*types.Func)
			if !ok {
				continue
			}
			s, ok := f.Type().(*types.Signature)
			if !ok || !signatureComplete(s) {
				return false
			}
		}
	}
	return true
}
