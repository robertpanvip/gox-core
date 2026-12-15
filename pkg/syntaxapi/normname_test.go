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
