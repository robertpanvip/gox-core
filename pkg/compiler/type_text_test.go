package compiler

import "testing"

// 类型文本规范化入口迁入 compiler 后，规则逐条锁定（gxcore 类型图依赖）。
func TestCoreTypeText(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"*T", "T"},
		{"[]T", "T"},
		{"[10]T", "T"},
		{"chan T", "T"},
		{"<-chan T", "T"},
		{"chan<- T", "T"},
		{"map[K]V", "V"},
		{"Box[int]", "Box"},
		{"f.Box[int]", "f.Box"},
		{"Box[map[K]V]", "Box"},
		{"Thing", "Thing"},
		{"f.Thing", "f.Thing"},
		{"func() int", ""},
		{"", ""},
		{"*[]map[K]Box[int]", "Box"},
	}
	for _, c := range cases {
		if got := CoreTypeText(c.in); got != c.want {
			t.Errorf("CoreTypeText(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
