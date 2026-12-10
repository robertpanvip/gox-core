package typecheck

// completeness.go —— 类型结果可信度：判定 go/types 产出的签名是否"良构"。
//
// 背景（code review P1）：srcImporter.Import 用 types.Config.Error 收集错误但
// 不中断，依赖无法解析（虚拟 FS 白名单外、缺 std/第三方）时 conf.Check 仍返回
// 一个"部分" Package——未解析的类型被 go/types 记为 types.Typ[types.Invalid]。
// 若把这种部分类型图上的 types.Implements 结果当成权威 false，IDE 会错误地
// 声称"类型不实现接口"，且这种错误极难排查。
//
// 本文件做**真正的递归类型遍历**：只要目标接口/候选的方法签名树里任何位置
// 出现 invalid 类型（别名背后、具名类型底层、接口嵌入、泛型约束、Union 等），
// 就判定不可信，交给调用方回退轻量签名图。无关依赖缺失不影响同包良构类型。

import "go/types"

// signatureComplete 报告 sig 的参数与结果类型是否全部良构（不含 invalid）。
// 独立入口：新建 seen；递归场景请用 signatureCompleteWithSeen 复用上层访问集合。
func signatureComplete(s *types.Signature) bool {
	return signatureCompleteWithSeen(s, map[types.Type]bool{})
}

// signatureCompleteWithSeen 与 signatureComplete 同语义，但复用调用方传入的
// seen——这是 code review P1 的关键修复：此前每次进入签名都新建 seen，导致
// `type Handler func(Handler)` 这类合法递归函数类型在
// typeComplete→Underlying→signatureComplete→typeComplete 链路里永不截断，最终
// 栈溢出。现在所有递归入口共享同一个 seen，自引用被正确识别为"已访问=良构"。
func signatureCompleteWithSeen(s *types.Signature, seen map[types.Type]bool) bool {
	if s == nil {
		return false
	}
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
//
// 关键点（code review P1-2 补齐）：
//   - 先 Unalias：别名（type A = missing.Data）会把 invalid 藏在别名后；
//   - Named 递归查 Underlying + TypeArgs：底层可能引用未解析类型；
//   - Interface：Complete() 后再查方法集 + 显式嵌入类型；
//   - TypeParam 查 Constraint、Union 查 terms：泛型约束可能引用缺失依赖。
func typeComplete(t types.Type, seen map[types.Type]bool) bool {
	if t == nil {
		return false
	}
	t = types.Unalias(t) // 剥开 alias，避免把 invalid 藏在别名后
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
		return typeComplete(x.Underlying(), seen)
	case *types.Signature:
		return signatureCompleteWithSeen(x, seen)
	case *types.Interface:
		x.Complete() // 计算完整方法集（含嵌入展开）
		for i := 0; i < x.NumMethods(); i++ {
			s, ok := x.Method(i).Type().(*types.Signature)
			if !ok || !signatureCompleteWithSeen(s, seen) {
				return false
			}
		}
		// 显式嵌入类型本身也要检查：嵌入的接口若依赖缺失，会在其方法里现形；
		// 但如果嵌入是类型约束（Union），也递归进去。
		for i := 0; i < x.NumEmbeddeds(); i++ {
			if !typeComplete(x.EmbeddedType(i), seen) {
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
	case *types.TypeParam:
		return typeComplete(x.Constraint(), seen)
	case *types.Union:
		for i := 0; i < x.Len(); i++ {
			if !typeComplete(x.Term(i).Type(), seen) {
				return false
			}
		}
		return true
	case *types.Alias:
		// Unalias 已在函数开头处理；走到这里说明是递归类型别名，避免漏判。
		return typeComplete(types.Unalias(x), seen)
	}
	// 其它可判定类型（Basic 非 Invalid 等）：视为良构。
	return true
}

// interfaceComplete 判定接口方法的签名是否全部良构。接口依赖无法解析时返回 false。
func interfaceComplete(t types.Type) bool {
	t = types.Unalias(t)
	iface, ok := t.Underlying().(*types.Interface)
	if !ok {
		return false
	}
	return typeComplete(iface, map[types.Type]bool{})
}

// methodsComplete 判定类型 t（含 *T 方法集）是否足以支撑权威的"不实现"结论。
// 用于 implements=false 时排除"候选方法因依赖缺失被跳过/类型 invalid"的假否定。
func methodsComplete(t types.Type) bool {
	return methodsCompleteWithSeen(t, map[types.Type]bool{})
}

// methodsCompleteWithSeen 除检查现有方法集签名外，还检查底层结构中的嵌入成员
// （code review P1-2）：只有匿名嵌入字段会贡献提升方法，若嵌入类型不完整
// （如 `type Impl struct{ missing.Base }`，Base 本应提供 Run()），缺失的方法
// 不会进入方法集，导致现有方法集检查误判为"完整"而给出假权威 false。
// 因此：嵌入成员不完整 ⇒ 不可信（decided=false 回退）；普通命名字段不贡献
// 方法、其依赖缺失不影响方法集，不检查，以保留局部判断能力。
func methodsCompleteWithSeen(t types.Type, seen map[types.Type]bool) bool {
	t = types.Unalias(t)
	if t == nil {
		return false
	}
	if !embeddedComplete(t, seen) {
		return false
	}
	for _, recv := range []types.Type{t, types.NewPointer(t)} {
		ms := types.NewMethodSet(recv)
		for i := 0; i < ms.Len(); i++ {
			f, ok := ms.At(i).Obj().(*types.Func)
			if !ok {
				continue
			}
			s, ok := f.Type().(*types.Signature)
			if !ok || !signatureCompleteWithSeen(s, seen) {
				return false
			}
		}
	}
	return true
}

// embeddedComplete 检查类型 t 的底层结构中所有匿名嵌入字段是否完整。
// 普通命名字段不贡献提升方法，跳过；嵌入字段（含指针嵌入）递归检查其类型。
func embeddedComplete(t types.Type, seen map[types.Type]bool) bool {
	t = types.Unalias(t)
	if t == nil {
		return false
	}
	if seen[t] {
		return true
	}
	seen[t] = true
	x, ok := t.Underlying().(*types.Struct)
	if !ok {
		return true
	}
	for i := 0; i < x.NumFields(); i++ {
		f := x.Field(i)
		if !f.Embedded() {
			continue
		}
		if !typeComplete(f.Type(), seen) {
			return false
		}
	}
	return true
}
