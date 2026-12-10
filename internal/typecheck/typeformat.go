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
			// 基于所有冲突 path 动态找最短唯一后缀，保证不同 path 产出不同展示名。
			return shortestUniqueSuffix(p.Path(), paths)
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
	case *types.Alias:
		// 别名自身所在的包参与冲突统计，并继续展开其目标类型。
		if obj := x.Obj(); obj != nil && obj.Pkg() != nil {
			p := obj.Pkg()
			if acc[p.Name()] == nil {
				acc[p.Name()] = map[string]bool{}
			}
			acc[p.Name()][p.Path()] = true
		}
		collectPkgNames(types.Unalias(x), acc, seen)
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

// shortestUniqueSuffix 为 target 找最短的唯一后缀：从末段开始，逐步向左扩展，
// 直到该后缀在所有 conflictPaths 中只标识 target 一个 path。
//
// 例：github.com/foo/util 与 gitlab.com/foo/util 末两段都是 foo/util（冲突），
// 扩展到完整路径才唯一 → 分别输出 github.com/foo/util、gitlab.com/foo/util。
// a/util 与 b/util 末两段即唯一 → 分别输出 a/util、b/util。
// 保证任意两个不同 path 的展示名不相等（消歧的唯一性契约）。
func shortestUniqueSuffix(target string, conflictPaths map[string]bool) string {
	tp := strings.Split(strings.TrimSuffix(target, "/"), "/")
	n := len(tp)
	for k := 1; k <= n; k++ {
		suffix := strings.Join(tp[n-k:], "/")
		unique := true
		for other := range conflictPaths {
			if other == target {
				continue
			}
			op := strings.Split(strings.TrimSuffix(other, "/"), "/")
			if len(op) >= k && strings.Join(op[len(op)-k:], "/") == suffix {
				unique = false
				break
			}
		}
		if unique {
			return suffix
		}
	}
	return target // 极端兜底：完整路径
}

// disambiguatePath 是 shortestUniqueSuffix 的单 path 版本（测试/兼容用）：
// 取末两段，去掉 /v2 之类的语义化版本段以保持可读。
func disambiguatePath(path string) string {
	path = strings.TrimSuffix(path, "/")
	parts := strings.Split(path, "/")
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
