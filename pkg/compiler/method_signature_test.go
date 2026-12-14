package compiler

import "testing"

// 验证签名规则迁入 compiler 后，输出格式与迁移前逐字节一致（implements 判定依赖）。
func TestMethodSignature(t *testing.T) {
	cases := []struct {
		decl string
		name string
		want string
	}{
		{"work(x int, y string) bool", "work", "(int,string)->bool"},
		{"work()", "work", "()->"},
		{"pub func (a A) work(x int, y string) bool {", "work", "(int,string)->bool"},
		{"pub func (b B) ping() {", "ping", "()->"},
		{"work(x []int) []string", "work", "([]int)->[]string"},
		{"work(v *Thing) *Other", "work", "(*Thing)->*Other"},
		{"work(int, string) bool", "work", "(int,string)->bool"},
		{"work(c chan int) chan string", "work", "(chan int)->chan string"},
		{"work(m map[string]int)", "work", "(map[string]int)->"},
		{"work(b Box[int]) *Box[int]", "work", "(Box[int])->*Box[int]"},
		{"work(x chan<- Thing) <-chan Thing", "work", "(chan<- Thing)-><-chan Thing"},
		{"work(x int, m map[K]V) bool", "work", "(int,map[K]V)->bool"},
	}
	for _, c := range cases {
		got := MethodSignature(c.decl, 0, len(c.decl), c.name)
		if got != c.want {
			t.Errorf("MethodSignature(%q) = %q, want %q", c.decl, got, c.want)
		}
	}
}
