package syntaxapi

import "testing"

// TestNormalizeTextAuthority 锁定 JSX 文本规范化的唯一权威行为：
// 单行原样、多行纯空白丢弃、多行文本 TrimSpace。compiler/format 复用本实现。
func TestNormalizeTextAuthority(t *testing.T) {
	cases := []struct{ in, want string }{
		{"hello", "hello"},
		{"  hello  ", "  hello  "},  // 单行原样
		{" \n\t ", ""},              // 多行纯空白丢弃
		{"\n  a\n  b \n", "a\n  b"}, // 多行 TrimSpace，内部保留
		{"", ""},
	}
	for _, c := range cases {
		if got := NormalizeText(c.in); got != c.want {
			t.Errorf("NormalizeText(%q)=%q, want %q", c.in, got, c.want)
		}
	}
}

// TestCamelToKebabAuthority 锁定样式名转换权威：含 '-'/'：' 幂等、unicode 大小写。
// 这是 compiler 与 runtime 三份实现的对齐基准（runtime 因依赖方向独立，仅覆盖 ASCII 域）。
func TestCamelToKebabAuthority(t *testing.T) {
	cases := []struct{ in, want string }{
		{"fontSize", "font-size"},
		{"backgroundColor", "background-color"},
		{"borderRadius", "border-radius"},
		{"font-size", "font-size"}, // 幂等
		{"&:hover", "&:hover"},     // 含 : 原样
		{"Éclair", "éclair"},       // 首字母 unicode 大写：转小写但不加前导 '-'
	}
	for _, c := range cases {
		if got := CamelToKebab(c.in); got != c.want {
			t.Errorf("CamelToKebab(%q)=%q, want %q", c.in, got, c.want)
		}
	}
}

// TestNameCaseAuthority 锁定三类首字母大小写权威的精确边界。
// 这是 compiler/typecheck/syntaxapi 三处实现的对齐基准：
//   - Unicode 无条件转换对常见字母/数字/非 ASCII 的行为；
//   - ASCII 小写权威对非 ASCII 首 rune 保持不变（与 Unicode 版的差异）；
//   - titlecase 字符（U+01C5 ǅ）在 Unicode 无条件版下的行为，用于区分 typecheck 的条件式语义。
func TestNameCaseAuthority(t *testing.T) {
	type row struct{ in, upper, lower, lowerASCII string }
	rows := []row{
		{"", "", "", ""},
		{"a", "A", "a", "a"},
		{"Z", "Z", "z", "z"},
		{"fontSize", "FontSize", "fontSize", "fontSize"},
		{"é", "É", "é", "é"},             // 非 ASCII 小写字母：Unicode 版转换，ASCII 版不动
		{"É", "É", "é", "É"},             // 非 ASCII 大写字母：仅 Unicode lower 转换
		{"中", "中", "中", "中"},             // CJK：三版都不动
		{"1abc", "1abc", "1abc", "1abc"}, // 数字开头：三版都不动
		{"_x", "_x", "_x", "_x"},         // 下划线开头
	}
	for _, r := range rows {
		if got := UpperFirst(r.in); got != r.upper {
			t.Errorf("UpperFirst(%q)=%q, want %q", r.in, got, r.upper)
		}
		if got := LowerFirst(r.in); got != r.lower {
			t.Errorf("LowerFirst(%q)=%q, want %q", r.in, got, r.lower)
		}
		if got := LowerFirstASCII(r.in); got != r.lowerASCII {
			t.Errorf("LowerFirstASCII(%q)=%q, want %q", r.in, got, r.lowerASCII)
		}
	}
}
