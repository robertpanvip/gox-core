package compiler

// pubonly 语义（默认开启）：
//   GX 源码的大小写与「导出」彻底解耦——只有 pub 决定导出，大写书写不再是
//   导出的信号。无 pub 声明一律私有；pub 声明才大写导出。
//
//   私有化规则（统一、简单）：
//   - 无 pub 大写声明 → 加 p_ 前缀保留大小写：Foo → p_Foo
//   - 无 pub 小写声明 → 原样：foo → foo
//   - pub 声明 → 提升为大写导出：foo → Foo
//
//   大写一律加前缀后，p_Foo 与 p_foo / foo 都不可能撞名，无需撞名检测。
//
// 实现方式：管线内部全程保持 GX 书写原名，所有 transform 按书写名工作；只在
// 最终 emit 时用 buildCaseMap 的映射统一改写。这样既覆盖 transform 生成的
// token，又不破坏任何以书写名为 key 的内部逻辑。

// isUpperStart 判断标识符是否大写开头（rune 级）。
func isUpperStart(s string) bool {
	if s == "" {
		return false
	}
	return upperFirst(s) == s && lowerFirst(s) != s
}

// emittedDeclKind 判断某类绑定是否会出现在产物 Go 源码的声明里。
func emittedDeclKind(k BindingKind) bool {
	switch k {
	case BkFunc, BkType, BkVar, BkConst, BkField, BkEnumMember:
		return true
	}
	return false
}

// privatePrefix 是私有化大写声明统一加的前缀。
// p_ 小写开头 → 产物是 Go 私有；保留其后大写 → 与原本的小写声明不会撞名。
const privatePrefix = "p_"

// buildCaseMap 收集本文件「无 pub 大写声明」的书写名 → p_ + 书写名映射，供 emit
// 统一改写。pub 声明、小写书写声明、import 别名、label 一律不纳入。
//
// enum 的三类符号由 enum 子系统自行加 p_ 前缀处理（见 enum.go），这里只处理
// Binder 登记的常规声明；两者不重叠。
func buildCaseMap(b *Bindings, exempt map[string]bool) map[string]string {
	out := map[string]string{}
	if b == nil {
		return out
	}
	for _, bd := range b.all {
		if bd.IsPub || !bd.DeclPos.valid() || !isUpperStart(bd.Name) || !emittedDeclKind(bd.Kind) {
			continue
		}
		// pub type 的 sig 字段名无法在源码写 pub，但语义上导出，豁免 p_ 降级。
		if exempt[bd.Name] {
			continue
		}
		if _, exists := out[bd.Name]; !exists {
			out[bd.Name] = privatePrefix + bd.Name
		}
	}
	return out
}
