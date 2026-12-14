package compiler

import (
	goparser "go/parser"
	"go/token"
	"strings"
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

// findIncDec 返回树中第一个 NIncDec 节点（用于结构断言）。
func findIncDec(root *Node) *Node {
	var inc *Node
	walk(root, func(n *Node) bool {
		if n.Kind == NIncDec {
			inc = n
			return false
		}
		return true
	})
	return inc
}

// incDecOperand 返回 NIncDec 的操作数（跳过 trivia 与 ++/-- 标点叶）。
func incDecOperand(inc *Node) *Node {
	if inc == nil {
		return nil
	}
	for _, c := range inc.Children {
		if c.Kind == NTrivia {
			continue
		}
		if c.Kind == NPunct && (c.Text() == "++" || c.Text() == "--") {
			continue
		}
		return c
	}
	return nil
}

// TestIncDecTriviaBoundary 锁定后缀 ++/-- 的 trivia 边界（第七轮 P2）：
// 行内空格、不含换行的块注释可跨越并保留为 NIncDec 内部 trivia；真换行与
// 含换行的块注释必须停止（Go 自动分号插入），不得尝试把 ++/-- 挂到前一表达式。
// 所有用例都必须 round-trip 无损。
func TestIncDecTriviaBoundary(t *testing.T) {
	cases := []struct {
		name    string
		src     string
		wantInc bool
		op      string
		operand NodeKind
	}{
		{"adjacent", "package p\nfunc f(){ i++ }\n", true, "++", NIdent},
		{"space-before", "package p\nfunc f(){ i ++ }\n", true, "++", NIdent},
		{"dec-space-before", "package p\nfunc f(){ i -- }\n", true, "--", NIdent},
		{"inline-block-comment", "package p\nfunc f(){ i /* c */ ++ }\n", true, "++", NIdent},
		{"paren-operand", "package p\nfunc f(){ (i)++ }\n", true, "++", NParen},
		{"deref-operand", "package p\nfunc f(){ *p++ }\n", true, "++", NUnary}, // *p++ → (*p)++
		{"newline-stop", "package p\nfunc f(){ i\n++ }\n", false, "", 0},
		{"multiline-comment-stop", "package p\nfunc f(){ i /* a\n b */ ++ }\n", false, "", 0},
		{"literal-illegal", "package p\nfunc f(){ 1++ }\n", false, "", 0},
		{"call-illegal", "package p\nfunc f(){ f()++ }\n", false, "", 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := Parse(tc.src)
			if got := Print(root); got != tc.src {
				t.Fatalf("round-trip 有损：\ngot  %q\nwant %q", got, tc.src)
			}
			inc := findIncDec(root)
			if !tc.wantInc {
				if inc != nil {
					t.Fatalf("不应建成 NIncDec，但找到了：%s", dumpOpTree(inc))
				}
				return
			}
			if inc == nil {
				t.Fatalf("未建成 NIncDec：\n%s", dumpOpTree(root))
			}
			if inc.Name != tc.op {
				t.Errorf("Name=%q, want %q", inc.Name, tc.op)
			}
			opnd := incDecOperand(inc)
			if opnd == nil || opnd.Kind != tc.operand {
				t.Errorf("操作数 Kind=%v, want %v", nodeKindOf(opnd), tc.operand)
			}
			// 指针解引用须是 (*p)++：操作数整体是 NUnary("*")，而非 NUnary("*", NIncDec(p))。
			if tc.name == "deref-operand" && opnd != nil {
				if opnd.Kind != NUnary || opnd.Name != "*" {
					t.Errorf("*p++ 应为 (*p)++，操作数是 NUnary(\"*\")，got %s", dumpOpTree(opnd))
				}
				for _, c := range opnd.Children {
					if c.Kind == NIncDec {
						t.Errorf("*p++ 被误建成 *(p++)：NUnary 内出现 NIncDec")
					}
				}
			}
		})
	}
}

// TestIncDecEmitterParity 确认 Emitter 直接消费 NIncDec，不重复、不遗漏（第七轮 P2）：
// sig 变量/字段的 ++/-- 降级为 x(x() ± 1)，不再靠扫描相邻语句；普通变量与
// ForPost 保持原样输出，且 ++/-- 只出现一次。
func TestIncDecEmitterParity(t *testing.T) {
	cases := []struct {
		name    string
		src     string
		want    []string
		notWant []string
	}{
		{
			name:    "sig-ident-inc",
			src:     "package p\nsig count = 0\nfunc f(){ count++ }\n",
			want:    []string{"count(count() + 1)"},
			notWant: []string{"count()++", "count++"},
		},
		{
			name:    "sig-ident-dec-space",
			src:     "package p\nsig count = 0\nfunc f(){ count -- }\n",
			want:    []string{"count(count() - 1)"},
			notWant: []string{"count()--", "count --"},
		},
		{
			name:    "sig-ident-comment",
			src:     "package p\nsig count = 0\nfunc f(){ count /* c */ ++ }\n",
			want:    []string{"count(count() + 1)"},
			notWant: []string{"count()++"},
		},
		{
			name:    "sig-field-inc",
			src:     "package p\ntype S struct{ sig n int }\nfunc f(s S){ s.n++ }\n",
			want:    []string{"s.n(s.n() + 1)"},
			notWant: []string{"s.n()++"},
		},
		{
			name:    "plain-ident",
			src:     "package p\nfunc f(){ i++ }\n",
			want:    []string{"i++"},
			notWant: []string{"i()++", "count"},
		},
		{
			name: "forpost-inc",
			src:  "package p\nfunc f(){ for i := 0; i < 10; i++ {} }\n",
			want: []string{"i < 10; i++ {}"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := Parse(tc.src)
			if got := Print(root); got != tc.src {
				t.Fatalf("round-trip 有损：\ngot  %q\nwant %q", got, tc.src)
			}
			got := GenerateGoFromTree(root)
			for _, w := range tc.want {
				if !strings.Contains(normWS(got), normWS(w)) {
					t.Errorf("生成结果不含 %q:\n%s", w, got)
				}
			}
			for _, nw := range tc.notWant {
				if strings.Contains(normWS(got), normWS(nw)) {
					t.Errorf("生成结果不应含 %q:\n%s", nw, got)
				}
			}
			// ++/-- 恰好一次：sig 场景降级后无裸运算符，普通/ForPost 场景各一次。
			sig := tc.name == "sig-ident-inc" || tc.name == "sig-ident-dec-space" ||
				tc.name == "sig-ident-comment" || tc.name == "sig-field-inc"
			op := "++"
			if tc.name == "sig-ident-dec-space" {
				op = "--"
			}
			count := strings.Count(got, op)
			if sig && count != 0 {
				t.Errorf("sig 降级后不应残留裸 %q，实际 %d 次：\n%s", op, count, got)
			}
			if !sig && count != 1 {
				t.Errorf("普通/ForPost 场景 %q 应恰好 1 次，实际 %d 次：\n%s", op, count, got)
			}
		})
	}
}

// TestIncDecContextValidity 是 ++/--「表达式上下文合法性」专项验证（第十六轮遗留项）。
//
// 核心结论：++ / -- 在 gox 中与 Go 一致，是【语句】而非表达式，只能出现在
// 语句上下文。本测试分两层锁定：
//
//  1. 合法语句上下文（独立语句 / for-post / 块体 lambda / selector / index /
//     解引用 / sig）：NIncDec 父必为 NExprStmt，且产物是合法 Go。
//  2. 表达式上下文（赋值 RHS / 实参 / 二元运算 / return / 表达式体 lambda）
//     中的 ++/-- 在 Go 语法里本就非法（go/parser 拒绝同样形态的 Go 源）。
//     gox 对此类非法输入不承诺产物；只守护 parser 不 panic、round-trip 无损。
//
// 注：sig 变量在非法表达式上下文会得到 `count()++`（leafEmitted 的通用 sig-read
// 降级把写目标误当读）——这是非法输入上的已知边界，输入本身非法、下游编译器
// 拒绝，不属于合法输入正确性契约，故此处仅记录、不改 emitter。
func TestIncDecContextValidity(t *testing.T) {
	// ---- 1. 合法语句上下文：产物必须是合法 Go，NIncDec 父为 NExprStmt ----
	legal := []struct{ name, src string }{
		{"stmt", "package p\nfunc f(){ i++ }\n"},
		{"for-post", "package p\nfunc f(){ for i:=0; i<3; i++ {} }\n"},
		{"selector", "package p\ntype S struct{ n int }\nfunc f(s S){ s.n++ }\n"},
		{"index", "package p\nfunc f(a []int){ a[0]++ }\n"},
		{"deref", "package p\nfunc f(){ *p++ }\n"},
		{"lambda-block", "package p\nfunc f(){ g := x => { x++ }\n _ = g }\n"},
		{"sig-stmt", "package p\nsig count = 0\nfunc f(){ count++ }\n"},
		{"sig-lambda-block", "package p\nsig count = 0\nfunc f(){ g := x => { count++ }\n _ = g }\n"},
	}
	for _, c := range legal {
		t.Run("legal/"+c.name, func(t *testing.T) {
			root := Parse(c.src)
			if got := Print(root); got != c.src {
				t.Fatalf("round-trip 有损：\ngot  %q\nwant %q", got, c.src)
			}
			incs := allIncDec(root)
			if len(incs) == 0 {
				t.Fatalf("合法语句未建成 NIncDec：\n%s", dumpOpTree(root))
			}
			for _, inc := range incs {
				if inc.Parent == nil || inc.Parent.Kind != NExprStmt {
					t.Errorf("合法 ++/-- 的 NIncDec 父节点 Kind=%v, want NExprStmt",
						nodeKindOf(inc.Parent))
				}
			}
			emit := GenerateGoFromTree(root)
			if _, err := goparser.ParseFile(token.NewFileSet(), "x.go", emit, goparser.AllErrors); err != nil {
				t.Errorf("合法语句产物不是合法 Go：%v\n%s", err, emit)
			}
		})
	}

	// ---- 2. 非法表达式上下文：++/-- 不是表达式，输入本身非 Go 语法 ----
	// 用普通变量形态证明「这些 Go 源码形态」确实被 go/parser 拒绝，从而说明
	// gox 遇到对应输入时产物非法是输入非法所致，不是 gox 对合法语义的破坏。
	illegalGo := []string{
		"package p\nfunc f(){ x := i++\n _ = x }\n",
		"package p\nfunc g(int){}\nfunc f(){ g(i++) }\n",
		"package p\nfunc f(){ x := i++ + 1\n _ = x }\n",
		"package p\nfunc f() int { return i++ }\n",
		"package p\nfunc f(){ x := (i++)\n _ = x }\n",
		"package p\nfunc f(){ x := -i++\n _ = x }\n",
	}
	for i, goSrc := range illegalGo {
		if _, err := goparser.ParseFile(token.NewFileSet(), "x.go", goSrc, goparser.AllErrors); err == nil {
			t.Errorf("用例 %d 本应是非法的 Go（++/-- 不是表达式），但 go/parser 接受了：\n%s", i, goSrc)
		}
	}
	// gox 侧对这些非法输入只守护健壮性：不 panic、round-trip 无损。
	illegalGox := []string{
		"package p\nfunc f(){ x := i++\n _ = x }\n",
		"package p\nfunc g(int){}\nfunc f(){ g(i++) }\n",
		"package p\nfunc f() int { return i++ }\n",
		"package p\nfunc f(){ g := x => x++\n _ = g }\n",
	}
	for i, src := range illegalGox {
		root := Parse(src)
		if got := Print(root); got != src {
			t.Errorf("非法输入 %d round-trip 有损：\ngot  %q\nwant %q", i, got, src)
		}
	}
}

// allIncDec 返回树中所有 NIncDec 节点。
func allIncDec(root *Node) []*Node {
	var out []*Node
	walk(root, func(n *Node) bool {
		if n.Kind == NIncDec {
			out = append(out, n)
		}
		return true
	})
	return out
}
