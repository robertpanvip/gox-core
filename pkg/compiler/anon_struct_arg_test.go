package compiler

import "testing"

// TestAnonStructLitAsCallArg 锁定匿名 struct 复合字面量作为函数实参的解析与发射。
//
// 回归 bug：parsePrimary 判定 `struct{...}{...}` 时只看 struct 紧邻下一个 token
// 是否为 '{'，`struct {`（带空格）因下一 token 是 Space 而漏判，被当成名为 struct
// 的普通标识符；类型体与值体拆成两个 compositelit，emit 阶段把实参期望类型重复
// 注入，生成 `}struct{ A int }{...}` 非法 Go（cmd/trace、net/http 多处命中）。
func TestAnonStructLitAsCallArg(t *testing.T) {
	cases := []struct{ name, src string }{
		{"space-brace", `package p
type R struct{}
func exec(a any, r struct { A int; B string }) {}
func f() {
	exec(1, struct {
		A int
		B string
	}{A: 1, B: "x"})
}
`},
		{"interface-arg", `package p
func exec(v interface { M() }) {}
func f() {
	exec(struct{}{})
}
`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := Parse(c.src)
			if got := Print(root); got != c.src {
				t.Errorf("round-trip 有损:\ngot  %q\nwant %q", got, c.src)
			}
			res, err := Compile("t.gx", c.src)
			if err != nil {
				t.Fatalf("Compile 失败: %v", err)
			}
			if err := res.Validate(); err != nil {
				t.Errorf("生成 Go 非法: %v\nAST:\n%s", err, dumpOpTree(root))
			}
		})
	}
}

// TestAnonStructArgSingleCompositeLit 确认 struct{...}{...} 实参建成单个 NCompositeLit，
// 而非两个相邻节点（后者是期望类型重复注入的结构根因）。
func TestAnonStructArgSingleCompositeLit(t *testing.T) {
	src := `package p
func exec(r struct { A int }) {}
func f() {
	exec(struct { A int }{A: 1})
}
`
	root := Parse(src)
	// 找 exec 调用实参括号内，顶层恰应有 1 个 compositelit。
	walk(root, func(n *Node) bool {
		if n.Kind == NCall && len(n.Children) >= 2 {
			paren := n.Children[len(n.Children)-1]
			if paren.Kind == NParen {
				cnt := 0
				for _, ch := range paren.Children {
					if ch.Kind == NCompositeLit {
						cnt++
					}
				}
				if cnt != 1 {
					t.Errorf("exec 实参括号内 compositelit 数量=%d, want 1:\n%s", cnt, dumpOpTree(paren))
				}
			}
		}
		return true
	})
}
