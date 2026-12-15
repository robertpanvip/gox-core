package syntaxapi

// namecase.go —— 首字母大小写转换的唯一权威层。
//
// 历史上 compiler / syntaxapi / typecheck / gxsymbol 各自实现了 upperFirst/lowerFirst，
// 名字相同但语义分三类，不能盲合并。本文件把这三类语义显式命名，作为导出权威：
//
//   - UpperFirst / LowerFirst：Unicode 无条件转换（unicode.ToUpper/Lower 首 rune）。
//     对齐原 syntaxapi.expUpperFirst/expLowerFirst 与 compiler.upperFirst（后者用
//     strings.ToUpper 处理单 rune，行为等价）。用于导出名/类型名等需要 Unicode 大写的场景。
//   - LowerFirstASCII：仅 ASCII 'A'-'Z' → 'a'-'z'，非 ASCII 首 rune 原样。
//     对齐原 compiler.lowerFirstStr、typecheck.lowerFirst、gxsymbol.LowerFirst 三份逐字实现。
//     用于需要严格 ASCII 小写、且不能改变 Unicode 标识符的保守场景。
//
// 不在此收敛的两种语义（刻意保持独立，见各处注释）：
//   - typecheck.upperFirst：仅当 unicode.IsLower(first) 才大写（条件式），
//     对 titlecase 字符（如 U+01C5 ǅ）行为不同；服务方法名容错查找，语义独立。
//   - gxsymbol.UpperFirst：符号扫描域的 ASCII 大写，被 LSP/WASM 符号表委托，保持原位。

import "unicode"

// UpperFirst 把首 rune 转为 Unicode 大写，其余原样。空串原样返回。
// 这是"无条件 Unicode 大写"语义的唯一权威。
func UpperFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

// LowerFirst 把首 rune 转为 Unicode 小写，其余原样。空串原样返回。
// 这是"无条件 Unicode 小写"语义的唯一权威。
func LowerFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToLower(r[0])
	return string(r)
}

// LowerFirstASCII 仅当首 rune 是 ASCII 'A'-'Z' 时转小写，其余原样。空串原样返回。
// 这是"保守 ASCII 小写"语义的唯一权威（三份历史逐字实现的收敛点）。
func LowerFirstASCII(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	if r[0] >= 'A' && r[0] <= 'Z' {
		r[0] += 'a' - 'A'
	}
	return string(r)
}
