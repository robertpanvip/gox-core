package frontast

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// 字节对拍用例：enum 声明展开与点号引用改写与 compiler.Compile 一致。
// 已知边界：enum×sig 的 import 注入空白（compiler 统一注入无空行，frontast 分次注入）。
var enumParityCases = []struct {
	name string
	src  string
}{
	{"pub-int", "package main\n\npub enum color { red, green, blue }\n\nfunc main() {\n    c := color.red\n    _ = c\n}\n"},
	{"private-int", "package main\n\nenum code { ok, fail }\n\nfunc f() code {\n    return code.ok\n}\n"},
	{"pub-string", "package main\n\npub enum status string { active = \"a\", paused = \"p\" }\n"},
	{"with-values", "package main\n\npub enum flag { a = 1, b = 2 }\n"},
	{"dotted-arg", "package main\n\npub enum color { red, green }\nfunc take(c color) color { return c }\nfunc main() { _ = take(color.red) }\n"},
	{"dotted-multi", "package main\n\npub enum color { red, blue }\nfunc take(a color, b color) color { return a }\nfunc main() { _ = take(color.red, color.blue) }\n"},
	{"private-upper", "package main\n\nenum Status { Active, Inactive }\nfunc f() Status { return Status.Active }\n"},
	{"private-upper-lower-ref", "package main\n\nenum Status { Active }\nfunc f() Status { return status.Active }\n"},
	{"alias", "package main\n\npub enum flag { a = 1, b = 2, c = 2 }\n"},
	{"bitflag", "package main\n\npub enum perm { read = 1, write = 2, rw = 3 }\n"},
	{"enum-expr", "package main\n\npub enum color { red, green }\nfunc f(c color) bool { return c == color.red }\n"},
	{"enum-two", "package main\n\npub enum color { red }\npub enum size { small }\n"},
}

func TestEnumRoundTrip(t *testing.T) {
	for _, c := range enumParityCases {
		t.Run(c.name, func(t *testing.T) {
			got := Print(Parse(c.src))
			if got != c.src {
				t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
		})
	}
}

// TestEnumNodeStructure 确认 enum 建成语义节点（名字/底层类型/成员），非散叶子。
func TestEnumNodeStructure(t *testing.T) {
	src := "package main\n\npub enum color { red, green }\n"
	root := Parse(src)
	found := false
	walk(root, func(n *Node) bool {
		if n.Kind == NEnum {
			found = true
			if n.Name != "color" || !n.IsPub {
				t.Errorf("enum name/pub 错误: name=%q pub=%v", n.Name, n.IsPub)
			}
			if n.EnumUnderlying != "int" {
				t.Errorf("underlying=%q want int", n.EnumUnderlying)
			}
			if len(n.EnumMembers) != 2 || n.EnumMembers[0].Name != "red" || n.EnumMembers[1].Name != "green" {
				t.Errorf("members=%+v", n.EnumMembers)
			}
		}
		return true
	})
	if !found {
		t.Error("未建立 NEnum 节点")
	}
}

func TestEnumLowerParity(t *testing.T) {
	for _, c := range enumParityCases {
		t.Run(c.name, func(t *testing.T) {
			res, err := compiler.Compile(c.name+".gx", c.src)
			if err != nil {
				t.Fatalf("compiler.Compile 失败: %v", err)
			}
			got := Print(Lower(Parse(c.src)))
			if got != res.GoSource {
				t.Errorf("字节对拍不一致\n got=%q\nwant=%q", got, res.GoSource)
			}
		})
	}
}

// TestEnumExpands 断言 enum 声明确实展开为 type/const/String/Parse，点号引用被改写。
func TestEnumExpands(t *testing.T) {
	src := "package main\n\npub enum color { red }\nfunc f() color { return color.red }\n"
	out := Print(Lower(Parse(src)))
	for _, want := range []string{"type Color int", "ColorRed Color = iota", "func (x Color) String()", "func ParseColor(", "return ColorRed"} {
		if !strings.Contains(out, want) {
			t.Errorf("期望含 %q，实际: %q", want, out)
		}
	}
	if strings.Contains(out, "enum color") {
		t.Errorf("enum 声明未展开: %q", out)
	}
}
