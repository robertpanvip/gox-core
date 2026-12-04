package lsp

import (
	"strings"
	"testing"
)

func TestPathToFileURI(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"unix", "/usr/local/go/src/fmt/print.go", "file:///usr/local/go/src/fmt/print.go"},
		{"windows 盘符", `C:\Go\src\fmt\print.go`, "file:///C:/Go/src/fmt/print.go"},
		{"windows 正斜杠", "C:/Go/src/fmt/print.go", "file:///C:/Go/src/fmt/print.go"},
		{"windows 空格转义", `C:\Program Files\Go\src\fmt\print.go`, "file:///C:/Program%20Files/Go/src/fmt/print.go"},
		{"windows 其他盘符", `D:\src\fmt\print.go`, "file:///D:/src/fmt/print.go"},
		{"相对路径", "src/fmt/print.go", "file://src/fmt/print.go"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := pathToFileURI(c.in)
			if got != c.want {
				t.Fatalf("pathToFileURI(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// 回归：Windows 风格 GOROOT 路径转出的 URI 必须含 /src/fmt/，
// 这正是 definition_typed / refs_actions 两个桌面断言在 Windows 失败的根因。
func TestPathToFileURI_StdFmtAssertion(t *testing.T) {
	for _, p := range []string{
		`C:\Go\src\fmt\print.go`,
		`C:\Program Files\Go\src\fmt\print.go`,
		"/usr/local/go/src/fmt/print.go",
	} {
		uri := pathToFileURI(p)
		if !strings.Contains(uri, "/src/fmt/") {
			t.Fatalf("URI 应含 /src/fmt/: %q (from %q)", uri, p)
		}
	}
}
