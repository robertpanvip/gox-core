package goxlsp

// selector_call_test.go —— code review P1：浏览器端 isSelectorCall 与桌面同语义，
// 只认方法调用形态，排除字段访问 / 包限定常量。

import "testing"

func TestSessionIsSelectorCall(t *testing.T) {
	s := New()
	cases := []struct {
		name  string
		line  string
		ident string
		want  bool
	}{
		{"方法调用", "\tt.DoWork(1)", "DoWork", true},
		{"方法调用带空格", "\tt.DoWork (1)", "DoWork", true},
		{"字段访问", "\tuser.Name", "Name", false},
		{"包常量", "\thttp.StatusOK", "StatusOK", false},
		{"普通函数", "\tGreet(1)", "Greet", false},
	}
	for _, c := range cases {
		s.SetSource("package foo\n" + c.line + "\n")
		idx := strIndexOf(c.line, c.ident)
		if idx < 0 {
			t.Fatalf("[%s] 测试串有误，找不到 %q", c.name, c.ident)
		}
		got := s.isSelectorCall(1, idx+1)
		if got != c.want {
			t.Errorf("[%s] isSelectorCall(line1, %d) = %v, want %v", c.name, idx+1, got, c.want)
		}
	}
}

func strIndexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
