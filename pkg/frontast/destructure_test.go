package frontast

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// 字节对拍用例：destructure 语句级 desugar 与 compiler.Compile 一致。
// 已知边界：连续两条 destructure（编译器 token 下标漂移使第二条不展开）、
// 右值含对象字面量（objectlit 未迁移）、解构名与 pub 字段大小写不匹配（编译器字段校验报错）。
var destructureParityCases = []struct {
	name string
	src  string
}{
	{"short-simple", "package main\n\nfunc f(p any) {\n    { name, age } := p\n    _, _ = name, age\n}\n"},
	{"var-decl", "package main\n\nfunc f(p any) {\n    var { name, age } = p\n    _, _ = name, age\n}\n"},
	{"complex-rhs", "package main\n\nfunc f() any { return nil }\nfunc g() {\n    { name, age } := f()\n    _, _ = name, age\n}\n"},
	{"complex-expr", "package main\n\nfunc f() any { return nil }\nfunc g() {\n    { name, age } := f() + 1\n    _, _ = name, age\n}\n"},
	{"single", "package main\n\nfunc f(p any) {\n    { name } := p\n    _ = name\n}\n"},
	{"struct-private", "package main\ntype Student struct { name string; age int }\nfunc f(p Student) {\n    { name, age } := p\n    _, _ = name, age\n}\n"},
	{"ds-multi", "package main\n\nfunc f(p any) {\n    { a, b, c } := p\n    _, _, _ = a, b, c\n}\n"},
	{"ds-in-if", "package main\nfunc f(p any) {\n    if p != nil {\n        { name } := p\n        _ = name\n    }\n}\n"},
	{"ds-pubfunc", "package main\npub func F(p any) {\n    { name } := p\n    _ = name\n}\n"},
}

func TestDestructureRoundTrip(t *testing.T) {
	for _, c := range destructureParityCases {
		t.Run(c.name, func(t *testing.T) {
			got := Print(Parse(c.src))
			if got != c.src {
				t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
		})
	}
}

// TestDestructureNodeStructure 确认 destructure 建成语义节点，字段名/var/rhs 下标正确。
func TestDestructureNodeStructure(t *testing.T) {
	cases := []struct {
		src      string
		names    []string
		useVar   bool
		rhsToken string
	}{
		{"package main\nfunc f(p any) { { name, age } := p }\n", []string{"name", "age"}, false, "p"},
		{"package main\nfunc f(p any) { var { x } = p }\n", []string{"x"}, true, "p"},
	}
	for _, c := range cases {
		root := Parse(c.src)
		found := false
		walk(root, func(n *Node) bool {
			if n.Kind != NDestructure {
				return true
			}
			found = true
			if strings.Join(n.DsNames, ",") != strings.Join(c.names, ",") {
				t.Errorf("字段名=%v want %v", n.DsNames, c.names)
			}
			if n.DsUseVar != c.useVar {
				t.Errorf("useVar=%v want %v", n.DsUseVar, c.useVar)
			}
			if n.DsRhsFrom < 0 {
				t.Error("rhsFrom 应 >= 0")
			}
			return true
		})
		if !found {
			t.Errorf("未建立 NDestructure 节点: %q", c.src)
		}
	}
}

func TestDestructureLowerParity(t *testing.T) {
	for _, c := range destructureParityCases {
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

// TestDestructureRaisesField 断言 desugar 确实展开（不是透传），且字段名被 external 提升。
func TestDestructureRaisesField(t *testing.T) {
	src := "package main\nfunc f(p any) {\n    { name } := p\n    _ = name\n}\n"
	out := Print(Lower(Parse(src)))
	if !strings.Contains(out, "name := p.Name") {
		t.Errorf("期望 name := p.Name，实际: %q", out)
	}
	if strings.Contains(out, "{ name }") {
		t.Errorf("解构语句未被展开: %q", out)
	}
}
