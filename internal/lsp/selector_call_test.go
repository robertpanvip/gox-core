package lsp

// selector_call_test.go —— code review P1：isSelectorCall 必须只认方法调用，
// 排除字段访问 / 包限定常量等"有 . 但不是方法调用"的形态。

import "testing"

func TestIsSelectorCall(t *testing.T) {
	// character 为 1 基字节列；传入标识符内任意一个字节位置都应命中同一判定。
	cases := []struct {
		name string
		line string
		// ident 是要判定标识符的子串，col 传其内某字节的 1 基位置
		ident string
		want  bool
	}{
		{"方法调用", "\tt.DoWork(1, \"a\")", "DoWork", true},
		{"方法调用带空格", "\tt.DoWork (1)", "DoWork", true},
		{"字段访问", "\tuser.Name", "Name", false},
		{"包常量", "\thttp.StatusOK", "StatusOK", false},
		{"普通函数", "\tGreet(1)", "Greet", false},
		{"方法调用后链式", "\tt.DoWork(1).Foo()", "DoWork", true},
		{"字段后调用(非方法)", "\tcfg.Handler()", "Handler", true}, // 形态同方法调用，按 selector call 处理
	}
	for _, c := range cases {
		// 取 ident 首字母的 1 基列
		idx := indexOf(c.line, c.ident)
		if idx < 0 {
			t.Fatalf("[%s] 测试串有误，找不到 %q", c.name, c.ident)
		}
		got := isSelectorCall(c.line, idx+1)
		if got != c.want {
			t.Errorf("[%s] isSelectorCall(%q, %d) = %v, want %v", c.name, c.line, idx+1, got, c.want)
		}
	}
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
