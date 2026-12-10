package typecheck

// typeformat.go —— 统一类型展示入口（code review P2）。
//
// 此前 Hover（navigation.go）、Signature Help（signature.go）、方法 Hover
// （methodsig_bykey.go）各自拼 types.TypeString + 本地 qualifier，展示口径分散。
// 本文件把"展示"收敛到一处，并解决 reports 指出的包名歧义：只用 p.Name() 做
// 限定符时，两个不同 import path 但同名（a/util 与 b/util 都叫 util）的包会
// 产出无法区分的 `util.T`。
//
// 策略（保证零回归）：
//   - 基础 qualifier 由调用方提供（各功能的历史口径不变，如当前包返回 ""）；
//   - 仅当被展示类型引用了"同名但不同 path"的多个包时，冲突包升级为带父目录
//     的限定名（a/util、b/util）；无冲突时输出与历史完全一致。

import (
	"go/types"
	"strings"
)

// FormatType 用 base 作为基础限定策略展示 t；若 t 引用了同名不同 path 的包，
// 自动为这些冲突包消歧。base 返回 ""（当前包/内建不显示限定）时保持原样。
func FormatType(t types.Type, base types.Qualifier) string {
	conflicts := map[string]map[string]bool{}
	collectPkgNames(t, conflicts, map[types.Type]bool{})
	q := func(p *types.Package) string {
		if p == nil {
			return ""
		}
		s := base(p)
		if s == "" {
			return s // 当前包/内建：维持调用方口径
		}
		if paths := conflicts[p.Name()]; paths != nil && len(paths) > 1 {
			return disambiguatePath(p.Path())
		}
		return s
	}
	return types.TypeString(t, q)
}

// collectPkgNames 递归收集类型 t 引用的所有包：包名 → import path 集合。
// 用于判定是否存在"同名不同 path"的歧义。seen 防自引用类型无限递归。
func collectPkgNames(t types.Type, acc map[string]map[string]bool, seen map[types.Type]bool) {
	if t == nil || seen[t] {
		return
	}
	seen[t] = true
	switch x := t.(type) {
	case *types.Named:
		if p := x.Obj().Pkg(); p != nil {
			if acc[p.Name()] == nil {
				acc[p.Name()] = map[string]bool{}
			}
			acc[p.Name()][p.Path()] = true
		}
		if args := x.TypeArgs(); args != nil {
			for i := 0; i < args.Len(); i++ {
				collectPkgNames(args.At(i), acc, seen)
			}
		}
		collectPkgNames(x.Underlying(), acc, seen)
	case *types.Pointer:
		collectPkgNames(x.Elem(), acc, seen)
	case *types.Slice:
		collectPkgNames(x.Elem(), acc, seen)
	case *types.Array:
		collectPkgNames(x.Elem(), acc, seen)
	case *types.Map:
		collectPkgNames(x.Key(), acc, seen)
		collectPkgNames(x.Elem(), acc, seen)
	case *types.Chan:
		collectPkgNames(x.Elem(), acc, seen)
	case *types.Signature:
		collectPkgNames(x.Params(), acc, seen)
		collectPkgNames(x.Results(), acc, seen)
	case *types.Tuple:
		for i := 0; i < x.Len(); i++ {
			collectPkgNames(x.At(i).Type(), acc, seen)
		}
	case *types.Struct:
		for i := 0; i < x.NumFields(); i++ {
			collectPkgNames(x.Field(i).Type(), acc, seen)
		}
	case *types.Interface:
		for i := 0; i < x.NumMethods(); i++ {
			collectPkgNames(x.Method(i).Type(), acc, seen)
		}
		for i := 0; i < x.NumEmbeddeds(); i++ {
			collectPkgNames(x.EmbeddedType(i), acc, seen)
		}
	case *types.TypeParam:
		collectPkgNames(x.Constraint(), acc, seen)
	case *types.Union:
		for i := 0; i < x.Len(); i++ {
			collectPkgNames(x.Term(i).Type(), acc, seen)
		}
	}
}

// disambiguatePath 取 import path 末两段做限定名（a/util、b/util），path 无 '/'
// 时退化为末段。去掉 /v2 之类的语义化版本段，保持可读。
func disambiguatePath(path string) string {
	path = strings.TrimSuffix(path, "/")
	parts := strings.Split(path, "/")
	// 剥离尾部语义化版本段（/v2），使 example.com/lib/v2 → example.com/lib。
	if n := len(parts); n >= 2 && len(parts[n-1]) >= 2 && parts[n-1][0] == 'v' && allDigits(parts[n-1][1:]) {
		parts = parts[:n-1]
	}
	if len(parts) < 2 {
		return parts[len(parts)-1]
	}
	return parts[len(parts)-2] + "/" + parts[len(parts)-1]
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
