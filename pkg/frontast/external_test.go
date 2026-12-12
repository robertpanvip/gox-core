package frontast

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// 字节对拍用例：external pass（selector 右侧大小写还原）与 compiler.Compile 一致。
var externalParityCases = []struct {
	name string
	src  string
}{
	{"any-field", "package main\n\nfunc f(p any) {\n    _ = p.name\n}\n"},
	{"call-field", "package main\n\nfunc f(p any) {\n    p.name()\n}\n"},
	{"chain", "package main\n\nfunc f(p any) {\n    _ = p.name.inner\n}\n"},
	{"private-field", "package main\ntype Student struct { name string }\nfunc f(p Student) { _ = p.name }\n"},
	{"pub-field-lower", "package main\ntype Student struct { pub Age int }\nfunc f(p Student) { _ = p.age }\n"},
	{"pub-field-upper", "package main\ntype Student struct { pub Age int }\nfunc f(p Student) { _ = p.Age }\n"},
	{"import-go", "package main\nimport \"net/http\"\nfunc f() { _ = http.get }\n"},
	{"import-alias", "package main\nimport h \"net/http\"\nfunc f() { _ = h.statusOK }\n"},
	{"import-good", "package main\nimport \"net/http\"\nfunc f() { _ = http.StatusOK }\n"},
	{"own-pub-func", "package main\npub func Foo() {}\nfunc f(p any) { _ = p.foo }\n"},
	{"chain-call", "package main\nfunc make() any { return nil }\nfunc f() { _ = make().lowerMethod() }\n"},
	{"chain-index", "package main\nfunc f(xs []any) { _ = xs[0].lowerMethod() }\n"},
	{"mixed", "package main\nimport \"fmt\"\ntype Student struct { name string; pub Age int }\nfunc f(s Student) {\n    _ = s.name\n    _ = s.age\n    fmt.println(s.name)\n}\n"},
	{"ext-union", "package main\nfunc f(p int|string) { _ = p.name }\n"},
	{"ext-question", "package main\nfunc g() (int, error) { return 1, nil }\nfunc f(p any) (int, error) { n := g()?; _ = p.name; return n, nil }\n"},
	{"ext-typeguard", "package main\nfunc f(x int|string) { if x is int { println(x) }; _ = x.name }\n"},
	{"ext-sig", "package main\n\nsig total = 0\nfunc f(p any) { total = 1; _ = p.name }\n"},
	{"nested-selector", "package main\ntype B struct { val int }\ntype A struct { b B }\nfunc f(a A) { _ = a.b.val }\n"},
}

func TestExternalRoundTrip(t *testing.T) {
	for _, c := range externalParityCases {
		t.Run(c.name, func(t *testing.T) {
			got := Print(Parse(c.src))
			if got != c.src {
				t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
		})
	}
}

// TestExternalSelectorStructure 确认 selector 在树上是 NSelector 节点（非散叶子），
// 且右侧标识符带正确的 Name —— 这是 external pass 能精确改写的结构前提。
func TestExternalSelectorStructure(t *testing.T) {
	src := "package main\n\nfunc f(p any) {\n    _ = p.name\n}\n"
	root := Parse(src)
	found := false
	walk(root, func(n *Node) bool {
		if n.Kind == NSelector {
			found = true
			if len(n.Children) != 3 {
				t.Errorf("selector 应有 3 个子节点，实际 %d", len(n.Children))
			}
			right := n.Children[2]
			if right.Kind != NIdent || right.Name != "name" {
				t.Errorf("selector 右侧应为 NIdent(name)，实际 kind=%v name=%q", right.Kind, right.Name)
			}
		}
		return true
	})
	if !found {
		t.Error("未建立 NSelector 节点")
	}
}

// TestExternalImportPkgName 验证 import 包名提取（别名与路径末段）。
func TestExternalImportPkgName(t *testing.T) {
	cases := []struct{ src, want string }{
		{"import \"net/http\"\n", "http"},
		{"import h \"net/http\"\n", "h"},
		{"import \"github.com/x/y\"\n", "y"},
	}
	for _, c := range cases {
		root := Parse("package main\n" + c.src)
		var got string
		walk(root, func(n *Node) bool {
			if n.Kind == NImport {
				got = importPackageName(n)
			}
			return true
		})
		if got != c.want {
			t.Errorf("importPackageName(%q)=%q want %q", c.src, got, c.want)
		}
	}
}

func TestExternalLowerParity(t *testing.T) {
	for _, c := range externalParityCases {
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

// TestExternalRaisesUnqualifiedField 断言 external 确实提升了无声明字段（不是透传）。
func TestExternalRaisesUnqualifiedField(t *testing.T) {
	src := "package main\n\nfunc f(p any) { _ = p.name }\n"
	out := Print(Lower(Parse(src)))
	if !strings.Contains(out, "p.Name") {
		t.Errorf("期望无声明字段被提升为 p.Name，实际: %q", out)
	}
}
