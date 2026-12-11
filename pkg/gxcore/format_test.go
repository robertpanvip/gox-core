package gxcore

import (
	"strings"
	"testing"
)

func TestFormatFacade(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string // 期望输出包含的子串
	}{
		{
			name: "jsx nested indented",
			src: "package ui\nfunc view() any {\nreturn <div><span>hi</span></div>\n}\n",
			want: "    <span>hi</span>\n", // 子元素逐行缩进
		},
		{
			name: "go-only unchanged",
			src:  "package main\nfunc main() {}\n",
			want: "func main() {}",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := Format(c.src)
			if !strings.Contains(out, c.want) {
				t.Fatalf("Format 输出缺少 %q:\n%s", c.want, out)
			}
			if again := Format(out); again != out {
				t.Fatalf("Format 非幂等:\nonce:\n%s\ntwice:\n%s", out, again)
			}
		})
	}
}

func TestFormatFacadeEmpty(t *testing.T) {
	if got := Format(""); got != "" {
		t.Fatalf("空源码应原样返回，got %q", got)
	}
}
