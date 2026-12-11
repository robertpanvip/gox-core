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
			src:  "package ui\nfunc view() any {\nreturn <div><span>hi</span></div>\n}\n",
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

func TestFormatGoFacade(t *testing.T) {
	// 合法 Go：走标准 gofmt，Go 片段被真正格式化（含 tab 缩进）。
	src := "package main\nfunc main(){\nx:=1\nif x>0{\nx++\n}\n}\n"
	want := "package main\n\nfunc main() {\n\tx := 1\n\tif x > 0 {\n\t\tx++\n\t}\n}\n"
	if got := FormatGo(src); got != want {
		t.Fatalf("FormatGo 未按 gofmt 格式化:\nwant:\n%s\ngot:\n%s", want, got)
	}

	// gofmt 幂等。
	once := FormatGo(src)
	if twice := FormatGo(once); twice != once {
		t.Fatalf("FormatGo 非幂等:\nonce:\n%s\ntwice:\n%s", once, twice)
	}

	// 空源码原样返回。
	if got := FormatGo(""); got != "" {
		t.Fatalf("FormatGo 空源码应原样返回，got %q", got)
	}

	// 非法 Go（GX 语法糖）：回退到 compiler.Format，不返回空、不丢失内容。
	gx := "package ui\nfunc view() any {\nreturn <div><span>hi</span></div>\n}\n"
	if got := FormatGo(gx); !strings.Contains(got, "<div>") {
		t.Fatalf("FormatGo 对 GX 输入回退失败，got:\n%s", got)
	}
}
