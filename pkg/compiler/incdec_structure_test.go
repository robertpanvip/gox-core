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

// TestIncDecContextValidity 验证 ++/-- 上下文合法性（第十六轮遗留项）：++/-- 与 Go
// 一致是语句不是表达式。合法语句上下文（含 sig/块体 lambda）断言 NIncDec 父为
// NExprStmt 且产物合法 Go；表达式上下文的 ++/-- 在 Go 里本就非法（用 go/parser
// 佐证），gox 只守护不 panic、round-trip 无损。已知边界：sig 在非法上下文产出
// count()++（写目标被误当读降级），仅限非法输入，详见进度文档第十六轮。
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

// TestIncDecContextDiagnostic 验证 ++/-- 表达式上下文的语法诊断（本轮评审 P1）。
//
// 语法契约：++/-- 是语句而非表达式（GX 沿用 Go）。过去非法输入（x := i++ 等）
// 只靠下游 go/parser 的 InvalidGo 兜底，compiler 自身 Diagnose 为空。本测试锁定：
//   - 合法语句上下文（独立语句/for-post/for-init/if-init/switch-init/块体 lambda/sig）
//     不产生 incdec-not-statement；
//   - 非法表达式上下文产生带坐标的 incdec-not-statement，且经编译入口的
//     res.Diags 与 res.Analysis.Diagnostics() 两个通道都可见；
//   - Parser 错误恢复能力不变：非法输入仍建成 NIncDec 且 round-trip 无损。
func TestIncDecContextDiagnostic(t *testing.T) {
	legal := []struct{ name, src string }{
		{"stmt", "package p\nfunc f(){ i++ }\n"},
		{"for-post", "package p\nfunc f(){ for i:=0; i<3; i++ {} }\n"},
		{"for-init", "package p\nfunc f(){ for i++; i<3; i++ {} }\n"},
		{"if-init", "package p\nfunc f(){ if i++; i<3 {} }\n"},
		{"switch-init", "package p\nfunc f(){ switch i++; {} }\n"},
		{"selector", "package p\ntype S struct{ n int }\nfunc f(s S){ s.n++ }\n"},
		{"block-lambda", "package p\nfunc f(){ g := x => { x++ }\n _ = g }\n"},
		{"sig-stmt", "package p\nsig count = 0\nfunc f(){ count++ }\n"},
	}
	for _, c := range legal {
		t.Run("legal/"+c.name, func(t *testing.T) {
			res, err := Compile("t.gx", c.src)
			if err != nil {
				t.Fatalf("Compile 失败: %v", err)
			}
			if got := countDiagCode(res.Diags, "incdec-not-statement"); got != 0 {
				t.Errorf("合法语句不应报 incdec-not-statement，实际 %d 条: %v", got, res.Diags)
			}
			if got := countAnalDiagCode(res.Analysis, "incdec-not-statement"); got != 0 {
				t.Errorf("Analysis 对合法语句报 incdec-not-statement %d 条", got)
			}
		})
	}

	illegal := []struct {
		name, src  string
		structured bool // Parser 是否把它建成 NIncDec（括号表达式 (i++) 走散叶，不建）
	}{
		{"assign-rhs", "package p\nfunc f(){ x := i++\n _ = x }\n", true},
		{"call-arg", "package p\nfunc g(int){}\nfunc f(){ g(i++) }\n", true},
		{"return-value", "package p\nfunc f() int { return i++ }\n", true},
		{"binary-operand", "package p\nfunc f(){ x := i++ + 1\n _ = x }\n", true},
		{"paren", "package p\nfunc f(){ x := (i++)\n _ = x }\n", false},
		{"expr-lambda", "package p\nfunc f(){ g := x => x++\n _ = g }\n", true},
	}
	for _, c := range illegal {
		t.Run("illegal/"+c.name, func(t *testing.T) {
			root := Parse(c.src)
			// 错误恢复：结构化场景仍建成 NIncDec；所有场景 round-trip 无损、不 panic。
			if c.structured {
				if incs := allIncDec(root); len(incs) == 0 {
					t.Errorf("非法输入未建成 NIncDec（错误恢复缺失）:\n%s", dumpOpTree(root))
				}
			}
			if got := Print(root); got != c.src {
				t.Errorf("非法输入 round-trip 有损:\ngot  %q\nwant %q", got, c.src)
			}
			// 编译入口两个诊断通道都必须可见。
			res, err := Compile("t.gx", c.src)
			if err != nil {
				t.Fatalf("Compile 失败: %v", err)
			}
			if got := countDiagCode(res.Diags, "incdec-not-statement"); got == 0 {
				t.Errorf("res.Diags 未报 incdec-not-statement: %v", res.Diags)
			}
			if got := countAnalDiagCode(res.Analysis, "incdec-not-statement"); got == 0 {
				t.Errorf("Analysis.Diagnostics() 未报 incdec-not-statement")
			}
			// 诊断必须带源码坐标（行号 > 0）。
			for _, d := range res.Diags {
				if d.Code == "incdec-not-statement" && d.Pos.Line <= 0 {
					t.Errorf("incdec-not-statement 缺少源码坐标: %+v", d.Pos)
				}
			}
		})
	}
}

func countDiagCode(ds []Diag, code string) int {
	n := 0
	for _, d := range ds {
		if d.Code == code {
			n++
		}
	}
	return n
}

func countAnalDiagCode(a interface {
	Diagnostics() []syntaxapi.GXDiagnostic
}, code string) int {
	n := 0
	for _, d := range a.Diagnostics() {
		if d.Code == code {
			n++
		}
	}
	return n
}
