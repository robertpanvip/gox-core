package compiler

import (
	"testing"
)

// TestSwitchInitStructured 断言 switch 三段式头部的 init 段建成 NAssign 子树
// （与 if/for 对齐），而非散叶透传。这是"消除 Parser 与 Resolver 隐式散叶协作"
// 的结构化欠账：init 一旦成 NAssign，遮蔽即可由递归 collectShortVarDecl 消费，
// 不再依赖 collectStmtInit 扫直接子节点的 ':='。
func TestSwitchInitStructured(t *testing.T) {
	cases := []struct {
		name       string
		src        string
		wantInit   bool
		wantLHSLen int
		lhsNames   []string
	}{
		{
			name:       "single-init",
			src:        "package p\nfunc f(){ switch x := g(); x { case 1: } }\n",
			wantInit:   true,
			wantLHSLen: 1,
			lhsNames:   []string{"x"},
		},
		{
			name:       "multi-init",
			src:        "package p\nfunc f(){ switch a, b := g(); a { case 1: } }\n",
			wantInit:   true,
			wantLHSLen: 2,
			lhsNames:   []string{"a", "b"},
		},
		{
			name:     "no-init-tag-only",
			src:      "package p\nfunc f(){ switch x { case 1: } }\n",
			wantInit: false,
		},
		{
			name:     "no-init-empty",
			src:      "package p\nfunc f(){ switch { case true: } }\n",
			wantInit: false,
		},
		{
			name:     "type-switch",
			src:      "package p\nfunc f(x any){ switch v := x.(type) { case int: _ = v } }\n",
			wantInit: false, // 类型无顶层 ';'，保持现状（type switch 特殊形态）
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := Parse(tc.src)
			if got := Print(root); got != tc.src {
				t.Fatalf("round-trip 有损：\ngot  %q\nwant %q", got, tc.src)
			}
			var sw *Node
			walk(root, func(n *Node) bool {
				if n.Kind == NSwitch {
					sw = n
					return false
				}
				return true
			})
			if sw == nil {
				t.Fatal("未找到 NSwitch")
			}
			var init *Node
			for _, c := range sw.Children {
				if c.Kind == NAssign {
					init = c
					break
				}
			}
			if !tc.wantInit {
				if init != nil {
					t.Fatalf("不应有 NAssign init 子树，但找到了：%s", dumpOpTree(init))
				}
				return
			}
			if init == nil {
				t.Fatalf("switch 三段式 init 仍是散叶，未建成 NAssign：\n%s", dumpOpTree(sw))
			}
			av, ok := init.View.(*AssignView)
			if !ok {
				t.Fatalf("init 节点无 AssignView")
			}
			// projectAssign 口径：逗号作为显著子节点落入 LHS，故只筛 NIdent 比对
			// （collectForInit/collectShortVarDecl 同样只登记其中的 NIdent）。
			var lhsIdents []string
			for _, c := range av.LHS {
				if c.Kind == NIdent && c.Name != "" {
					lhsIdents = append(lhsIdents, c.Name)
				}
			}
			if len(lhsIdents) != tc.wantLHSLen {
				t.Fatalf("LHS 标识符 got %v want %v（原始 LHS=%v）", lhsIdents, tc.lhsNames, av.LHS)
			}
			for i, want := range tc.lhsNames {
				if lhsIdents[i] != want {
					t.Errorf("LHS 标识符[%d]=%q, want %q", i, lhsIdents[i], want)
				}
			}
		})
	}
}

// TestSwitchInitEmitParity 保证 switch init 结构化后 emit 与 compiler 逐 token 对拍一致，
// 含 sig 遮蔽（init 变量遮蔽外层 sig）、默认参数补全、多 LHS、复合字面量 tag 等边界。
func TestSwitchInitEmitParity(t *testing.T) {
	cases := []string{
		"package p\nfunc f(){ switch x := g(); x { case 1: } }\n",
		"package p\nsig x = 0\nfunc f(){ switch x := 1; x { case 1: println(x) } }\n",
		"package p\nsig a = 0\nsig b = 0\nfunc f(){ switch a, b := 1, 2; a { case 1: println(a, b) } }\n",
		"package p\nfunc f(){ switch x := f2(); x+1 { case 1: } }\nfunc f2() int { return 0 }\n",
		"package p\ntype T struct{ K int }\nfunc f(){ switch x := (T{K: 1}).K; x { case 1: } }\n",
		"package p\nfunc f(x any){ switch v := x.(type) { case int: _ = v } }\n",
		"package p\nfunc f(){ switch x := 1; x { default: } }\n",
	}
	for _, src := range cases {
		assertGoParity(t, src)
	}
}

// TestSwitchInitShadowBinding 断言 switch init 变量遮蔽外层 sig 后，body 内引用不再读调用化
// （Bind.Kind 为 BVar 而非 sig）。这是结构化后 collectShortVarDecl 生效的直接证据。
func TestSwitchInitShadowBinding(t *testing.T) {
	src := "package p\nsig x = 0\nfunc f(){ switch x := 1; x { case 1: println(x) } }\n"
	root := Parse(src)
	// 定位 case body 里 println(x) 的参数 x：Name=x、父为 NCall、且位于 case 关键字之后。
	var printlnX *Node
	var caseFrom = -1
	walk(root, func(n *Node) bool {
		if n.Kind == NKeyword && n.Tok.Text == "case" && caseFrom < 0 {
			caseFrom = n.From
		}
		return true
	})
	walk(root, func(n *Node) bool {
		if n.Kind == NIdent && n.Name == "x" && n.Parent != nil &&
			n.Parent.Kind == NParen && caseFrom >= 0 && n.From > caseFrom {
			printlnX = n
			return false
		}
		return true
	})
	if printlnX == nil {
		t.Fatal("未找到 case body 内 println(x) 的参数 x")
	}
	b := printlnX.Bind
	if b == nil {
		t.Fatal("println(x) 的参数 x 无 Bind")
	}
	if b.IsSig() {
		t.Errorf("switch init 的 x 应遮蔽外层 sig，但 body 内 x.Bind 仍是 sig")
	}
}
