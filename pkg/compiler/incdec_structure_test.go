package compiler

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// TestIncDecStructure 是 NIncDec 补齐的先红测试（评审）。
// 目标：++ / -- 必须在 Parser 层建成完整 NIncDec 节点，普通语句和 ForPost
// 走同一条路径，而不是依赖于 emit 扫描相邻散叶 NExprStmt。
//
// 目标结构：
//
//	NExprStmt
//	└── NIncDec (Name="++"/"--")
//	    ├── <操作数 NIdent / NSelector / NIndex>
//	    └── NPunct("++"/"--")
func TestIncDecStructure(t *testing.T) {
	cases := []struct {
		name    string
		src     string
		op      string   // 期望 NIncDec.Name
		operand NodeKind // 期望操作数节点 Kind
	}{
		{"stmt-ident-inc", "package p\nfunc f(){ i++ }\n", "++", NIdent},
		{"stmt-ident-dec", "package p\nfunc f(){ i-- }\n", "--", NIdent},
		{"forpost-inc", "package p\nfunc f(){ for i := 0; i < 10; i++ {} }\n", "++", NIdent},
		{"forpost-dec", "package p\nfunc f(){ for i := 0; i > 0; i-- {} }\n", "--", NIdent},
		{"selector-inc", "package p\ntype S struct{ n int }\nfunc f(s S){ s.n++ }\n", "++", NSelector},
		{"index-inc", "package p\nfunc f(a []int){ a[0]++ }\n", "++", NIndex},
		{"sig-inc", "package p\nsig count = 0\nfunc f(){ count++ }\n", "++", NIdent},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := Parse(tc.src)
			if got := Print(root); got != tc.src {
				t.Fatalf("Print 不等于源码（round-trip 必须无损）：\ngot  %q\nwant %q", got, tc.src)
			}
			var inc *Node
			walk(root, func(n *Node) bool {
				if n.Kind == NIncDec {
					inc = n
					return false
				}
				return true
			})
			if inc == nil {
				t.Fatalf("未找到 NIncDec 节点——++/-- 仍是散叶，未结构化（got AST 如下）:\n%s", dumpOpTree(root))
			}
			if inc.Name != tc.op {
				t.Errorf("NIncDec.Name=%q, want %q", inc.Name, tc.op)
			}
			// 操作数：第一个非 trivia、非 ++/-- 标点子节点，类型须匹配。
			var operand *Node
			var opLeaf *Node
			for _, c := range inc.Children {
				if c.Kind == NTrivia {
					continue
				}
				if c.Kind == NPunct && (c.Text() == "++" || c.Text() == "--") {
					opLeaf = c
					continue
				}
				if operand == nil {
					operand = c
				}
			}
			if operand == nil || operand.Kind != tc.operand {
				t.Errorf("NIncDec 操作数 Kind=%v, want %v", nodeKindOf(operand), tc.operand)
			}
			if opLeaf == nil || opLeaf.Text() != tc.op {
				t.Errorf("NIncDec 缺少 ++/-- 标点叶（got %v）", opLeaf)
			}
			// 父节点须是 NExprStmt（普通语句或 ForPost 壳）。
			if inc.Parent == nil || inc.Parent.Kind != NExprStmt {
				t.Errorf("NIncDec 父节点 Kind=%v, want NExprStmt", nodeKindOf(inc.Parent))
			}
		})
	}
}

func nodeKindOf(n *Node) NodeKind {
	if n == nil {
		return NodeKind(-1)
	}
	return n.Kind
}

// TestIncDecTokenLex 锁定 ++/-- 在 lexer 层是单个 operator token（Parser 判别的依据）。
func TestIncDecTokenLex(t *testing.T) {
	for _, op := range []string{"++", "--"} {
		toks := syntaxapi.New(op).AllTokens()
		found := false
		for _, tk := range toks {
			if tk.Text == op && tk.Kind == syntaxapi.Operator {
				found = true
			}
		}
		if !found {
			t.Errorf("%q 未被 lexer 识别为单个 operator token", op)
		}
	}
}
