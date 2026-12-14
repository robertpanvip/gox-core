package compiler

import "testing"

// TestCompositeKeyStructured 是 P1「CompositeLit Key 结构化」的先红测试。
// 复合 key（含运算符/调用/选择器的多 token 表达式）应建成子树；
// 单 token key（struct 字段名、标识符/字面量 key）保持散叶，避免触碰 struct
// 字段名链路（Go struct 字段名与 map key 语法不同，不能一刀切当表达式解析）。
func TestCompositeKeyStructured(t *testing.T) {
	cases := []struct {
		name, src   string
		structured  bool     // true: 期望子节点含结构化子树；false: 期望散叶 NIdent
		wantKind    NodeKind // structured=true 时的期望 kind
		wantKeyText string   // key 的源码文本（nodeFlatText）
	}{
		{"map-binary-key", "package p\nfunc f(){ _ = map[int]string{1+2: \"x\"} }\n", true, NBinary, "1+2"},
		{"map-shift-key", "package p\nfunc f(){ _ = map[int]string{1<<2: \"x\"} }\n", true, NBinary, "1<<2"},
		{"struct-field-name-stays-leaf", "package p\ntype T struct{ Name string }\nfunc f(){ _ = T{Name: \"x\"} }\n", false, 0, "Name"},
		{"map-ident-key-stays-leaf", "package p\nconst K = 3\nfunc f(){ _ = map[int]string{K: \"x\"} }\n", false, 0, "K"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := Parse(tc.src)
			found := false
			walk(root, func(n *Node) bool {
				if n.Kind != NCompositeLit {
					return true
				}
				// 找顶层冒号散叶，取冒号前最后一个非 trivia child 作为 key。
				for i, c := range n.Children {
					if c.Kind != NPunct || c.Tok.Text != ":" {
						continue
					}
					found = true
					key := (*Node)(nil)
					for j := i - 1; j >= 0; j-- {
						if n.Children[j].Kind != NTrivia {
							key = n.Children[j]
							break
						}
					}
					if key == nil {
						t.Fatal("冒号前无 key 节点")
					}
					if tc.structured {
						if key.Kind != tc.wantKind {
							t.Fatalf("key 应为 %s，实为 %s", tc.wantKind, key.Kind)
						}
						if len(key.Children) == 0 {
							t.Fatal("复合 key 应为结构化子树(有 Children)，实为散叶")
						}
					} else if len(key.Children) != 0 || key.Kind != NIdent {
						t.Fatalf("单 token key 应保持散叶 NIdent，got %s children=%d", key.Kind, len(key.Children))
					}
					if got := nodeFlatText(key); got != tc.wantKeyText {
						t.Fatalf("key 文本 got %q want %q", got, tc.wantKeyText)
					}
					break
				}
				return true
			})
			if !found {
				t.Fatal("未找到含顶层冒号的 NCompositeLit")
			}
		})
	}
}

// TestCompositeKeyEmitParity 保证复合 key 结构化后 emit 与 compiler 逐 token 对拍一致。
func TestCompositeKeyEmitParity(t *testing.T) {
	cases := []string{
		"package p\nfunc g() int { return 3 }\nfunc f(){ _ = map[int]string{g(): \"x\", 1<<2: \"y\"} }\n",
		"package p\nfunc f(){ _ = map[int]int{1+2: 3, 4*5: 6, 10-1: 2} }\n",
		"package p\nvar a = 1\nfunc f(){ _ = map[int]int{a: 2, a+1: 3} }\n",
		"package p\ntype T struct{ Name string }\nfunc f(){ _ = T{Name: \"x\"} }\n",
	}
	for i, src := range cases {
		t.Run(itoa(i), func(t *testing.T) { assertGoParity(t, src) })
	}
}
