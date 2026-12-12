package frontast

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// TestLowerParity 对拍：新管线（Parse→Lower→Print）产物必须与现有 compiler.Compile
// 逐字节一致。这是「前端 AST 降级可行」的核心证明——字节等价保证了 trivia 无损与
// 降级语义正确，且旧管线不动。
//
// 当前覆盖 pubonly 语义（纯声明 + 表达式，无 sig/union 代码生成）。
func TestLowerParity(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			"private-upper-func",
			"package main\n\nfunc Add(a int, b int) int {\n    return a + b\n}\n",
		},
		{
			"private-upper-func-ref",
			"package main\n\nfunc Get() int {\n    return 3\n}\n\nfunc Use() int {\n    return Get()\n}\n",
		},
		{
			"pub-lower-func",
			"package main\n\npub func greet(name string) {\n    println(name)\n}\n",
		},
		{
			"var-lower",
			"package main\n\nvar x int = 3\n\nfunc Get() int {\n    return x\n}\n",
		},
		{
			"comment-and-pub",
			"package main\n\n// Greet says hi\npub func greet() {\n    println(\"hi\")\n}\n",
		},
		{
			"pub-decl-with-call",
			"package main\n\npub func add(a int, b int) int {\n    return a + b\n}\n\nfunc main2() int {\n    return add(1, 2)\n}\n",
		},
		{
			"binary-chain",
			"package main\n\nfunc Calc(a int, b int, c int) int {\n    return a + b * c\n}\n",
		},
		{
			"selector-call",
			"package main\n\nimport \"fmt\"\n\npub func show() {\n    fmt.Println(\"x\")\n}\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			wantRes, err := compiler.Compile(c.name+".gx", c.src)
			if err != nil {
				t.Fatalf("compiler.Compile 失败: %v", err)
			}
			got := Print(Lower(Parse(c.src)))
			if got != wantRes.GoSource {
				t.Errorf("对拍不一致\n--- frontast got ---\n%q\n--- compiler want ---\n%q", got, wantRes.GoSource)
			}
		})
	}
}

// TestLowerPubFlag 直接验证树上 pub 标记与名字改写（结构级断言，不依赖 compiler）。
func TestLowerPubFlag(t *testing.T) {
	root := Parse("package main\n\npub func greet() {}\n\nfunc Foo() {}\n")
	Lower(root)
	pubOK, privOK := false, false
	walk(root, func(n *Node) bool {
		if n.Kind == NFunc {
			d := declNameNode(n)
			if d == nil {
				return true
			}
			if n.IsPub && d.Text() == "Greet" {
				pubOK = true
			}
			if !n.IsPub && d.Text() == "p_Foo" {
				privOK = true
			}
		}
		return true
	})
	if !pubOK {
		t.Error("pub func greet 未提升为 Greet")
	}
	if !privOK {
		t.Error("无 pub 大写 func Foo 未私有化为 p_Foo")
	}
}
