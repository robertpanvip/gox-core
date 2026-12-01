package compiler

import (
	"errors"
	"testing"
)

func TestParseErrorPos(t *testing.T) {
	cases := []struct {
		name    string
		msg     string
		wantL   int
		wantC   int
		wantOk  bool
	}{
		{"行:列前缀", "3:24: 当前函数最后一个返回值必须是 error", 3, 24, true},
		{"行:列前缀-首行首列", "1:1: 孤立的 ?", 1, 1, true},
		{"文件前缀", "input.gx:5:9: 不允许直接调用底层 API", 5, 9, true},
		{"无坐标", "编译失败", 0, 0, false},
		{"行列为0", "0:0: bad", 0, 0, false},
		{"列缺失", "3: bad", 0, 0, false},
		{"非数字行", "a:24: bad", 0, 0, false},
		{"冒号后非数字", "3:x: bad", 0, 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			l, col, ok := ParseErrorPos(errors.New(c.msg))
			if ok != c.wantOk || l != c.wantL || col != c.wantC {
				t.Fatalf("ParseErrorPos(%q) = (%d,%d,%v), want (%d,%d,%v)",
					c.msg, l, col, ok, c.wantL, c.wantC, c.wantOk)
			}
		})
	}
}

func TestParseErrorPosNil(t *testing.T) {
	if l, c, ok := ParseErrorPos(nil); ok || l != 0 || c != 0 {
		t.Fatalf("nil error 应返回 (0,0,false), got (%d,%d,%v)", l, c, ok)
	}
}
