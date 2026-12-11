package compiler

// funcreturninfer_test.go — 函数返回类型推断（第一档）行为锁定。
//
// 设计契约：
//   - 省略返回类型时从 return 语句推断并补全（Go 不允许省略函数返回类型）。
//   - 递归/自引用函数必须显式写类型（诊断 infer-recursive）。
//   - 多分支类型不一致 → infer-return-mismatch；裸 return 与带值混用 → infer-return-mixed。
//   - 推断不出 → infer-return-failed，绝不静默降级 any。
//   - 补全后同步回填签名表，? 错误传播等下游能拿到正确签名。

import (
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"
)

// friTypeCheck 用 go/types 校验产物类型合法（能抓到 too-many-return-values 等
// go/parser 语法检查抓不到的问题——正是本特性要保证的核心）。
func friTypeCheck(t *testing.T, src string) error {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "fri.go", src, 0)
	if err != nil {
		return err
	}
	conf := types.Config{Importer: importer.Default(), Error: nil}
	_, err = conf.Check("fri", fset, []*ast.File{f}, nil)
	return err
}

func friCompileOK(t *testing.T, name, src string) string {
	t.Helper()
	got := compileOK(t, name, src)
	if err := friTypeCheck(t, got); err != nil {
		t.Fatalf("生成 Go 类型不合法: %v\n---\n%s\n---", err, got)
	}
	return got
}

func friDiagCodes(res *Result) []string {
	var codes []string
	if res.Analysis == nil {
		return codes
	}
	for _, d := range res.Analysis.Diagnostics() {
		codes = append(codes, d.Code)
	}
	return codes
}

func hasCode(codes []string, want string) bool {
	for _, c := range codes {
		if c == want {
			return true
		}
	}
	return false
}

// ------ 成功推断 ------

func TestFuncReturnInferArithmetic(t *testing.T) {
	got := friCompileOK(t, "fri_arith.gx", `package main
func add(x int, y int) { return x + y }
func main() { _ = add(1, 2) }
`)
	containsAll(t, got, "func add(x int, y int) int {")
}

func TestFuncReturnInferString(t *testing.T) {
	got := friCompileOK(t, "fri_str.gx", `package main
func greet(name string) { return "hi " + name }
func main() { _ = greet("a") }
`)
	containsAll(t, got, "func greet(name string) string {")
}

func TestFuncReturnInferBoolCompare(t *testing.T) {
	got := friCompileOK(t, "fri_bool.gx", `package main
func gt(x, y int) { return x > y }
func main() { _ = gt(1, 2) }
`)
	containsAll(t, got, "func gt(x, y int) bool {")
}

func TestFuncReturnInferMultiBranchConsistent(t *testing.T) {
	got := friCompileOK(t, "fri_branch.gx", `package main
func pick(x int) { if x > 0 { return 1 }; return 2 }
func main() { _ = pick(3) }
`)
	containsAll(t, got, "func pick(x int) int {")
}

func TestFuncReturnInferMultipleValues(t *testing.T) {
	got := friCompileOK(t, "fri_multi.gx", `package main
func pair() { return 1, "a" }
func main() { _, _ = pair() }
`)
	containsAll(t, got, "func pair() (int, string) {")
}

func TestFuncReturnInferMultiBranchMultipleValues(t *testing.T) {
	got := friCompileOK(t, "fri_multibranch.gx", `package main
func pair(x bool) { if x { return 1, "a" }; return 2, "b" }
func main() { _, _ = pair(true) }
`)
	containsAll(t, got, "func pair(x bool) (int, string) {")
}

func TestFuncReturnInferMethodField(t *testing.T) {
	got := friCompileOK(t, "fri_method.gx", `package main
type P struct{ v int }
func (p P) get() { return p.v }
func main() { _ = P{1}.get() }
`)
	containsAll(t, got, "func (p p_P) get() int {")
}

func TestFuncReturnInferMethodCallSameNameNotRecursive(t *testing.T) {
	// 包装函数与接收者方法同名：es.SetCharWidth(w) 是方法调用，
	// 不是对顶层 SetCharWidth 的递归。回归：不得报 infer-recursive。
	// pubonly 默认开启后，无 pub 的 EditorState→editorState、SetCharWidth→setCharWidth；
	// 变量名改用 es，避免与降级后的类型名 editorState 撞名导致非法 Go。
	got := friCompileOK(t, "fri_methodsame.gx", `package main
type EditorState struct{}
func (s *EditorState) SetCharWidth(w float64) {}
func SetCharWidth(w float64) { es.SetCharWidth(w) }
var es *EditorState
func main() { SetCharWidth(7.2) }
`)
	containsAll(t, got, "func p_SetCharWidth(w float64) {")
}

func TestFuncReturnInferCallsKnownFunc(t *testing.T) {
	got := friCompileOK(t, "fri_call.gx", `package main
func base() int { return 1 }
func wrapper() { return base() }
func main() { _ = wrapper() }
`)
	containsAll(t, got, "func wrapper() int {")
}

func TestFuncReturnInferChainedInference(t *testing.T) {
	// 两个都省略类型的函数链式推断：a 先推断，b 调用 a 再推断。
	got := friCompileOK(t, "fri_chain.gx", `package main
func a(x int) { return x + 1 }
func b(x int) { return a(x) }
func main() { _ = b(1) }
`)
	containsAll(t, got, "func a(x int) int {", "func b(x int) int {")
}

// ------ void 语义 ------

func TestFuncReturnInferBareReturnIsVoid(t *testing.T) {
	got := friCompileOK(t, "fri_void.gx", `package main
func noop() { return }
func main() { noop() }
`)
	if strings.Contains(got, "func noop() int") || strings.Contains(got, "func noop() any") {
		t.Fatalf("裸 return 应保持 void:\n%s", got)
	}
	containsAll(t, got, "func noop() {")
}

func TestFuncReturnInferNoReturnIsVoid(t *testing.T) {
	got := friCompileOK(t, "fri_noret.gx", `package main
func noop() { x := 1; _ = x }
func main() { noop() }
`)
	containsAll(t, got, "func noop() {")
}

// ------ 诊断场景 ------

func TestFuncReturnInferRecursiveRequiresExplicit(t *testing.T) {
	res, err := Compile("fri_rec.gx", `package main
func fib(n int) { if n < 2 { return n }; return fib(n-1) + fib(n-2) }
func main() { _ = fib(3) }
`)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if !hasCode(friDiagCodes(res), "infer-recursive") {
		t.Fatalf("递归函数应报 infer-recursive 诊断, got %v", friDiagCodes(res))
	}
}

func TestFuncReturnInferMutualRecursionRequiresExplicit(t *testing.T) {
	res, err := Compile("fri_mutrec.gx", `package main
func isEven(n int) { if n == 0 { return true }; return isOdd(n - 1) }
func isOdd(n int) { if n == 0 { return false }; return isEven(n - 1) }
func main() { _, _ = isEven(2), isOdd(2) }
`)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	codes := friDiagCodes(res)
	if !hasCode(codes, "infer-recursive") {
		t.Fatalf("互递归函数应报 infer-recursive 诊断, got %v", codes)
	}
}

func TestFuncReturnInferMixedBareAndValue(t *testing.T) {
	res, err := Compile("fri_mixed.gx", `package main
func bad(x bool) { if x { return 1 }; return }
func main() { bad(true) }
`)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if !hasCode(friDiagCodes(res), "infer-return-mixed") {
		t.Fatalf("裸 return 与带值混用应报 infer-return-mixed, got %v", friDiagCodes(res))
	}
}

func TestFuncReturnInferMismatch(t *testing.T) {
	res, err := Compile("fri_mismatch.gx", `package main
func bad(x bool) { if x { return 1 }; return "a" }
func main() { _ = bad(true) }
`)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if !hasCode(friDiagCodes(res), "infer-return-mismatch") {
		t.Fatalf("多分支类型不一致应报 infer-return-mismatch, got %v", friDiagCodes(res))
	}
}

func TestFuncReturnInferFailedRequiresExplicit(t *testing.T) {
	// nil 无法静态推断具体类型 → 报 infer-return-failed，不降级 any。
	res, err := Compile("fri_failed.gx", `package main
func mk() { return nil }
func main() { _ = mk() }
`)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if !hasCode(friDiagCodes(res), "infer-return-failed") {
		t.Fatalf("无法推断的类型应报 infer-return-failed, got %v", friDiagCodes(res))
	}
}

// ------ 边界 ------

func TestFuncReturnInferNestedFuncReturnExcluded(t *testing.T) {
	// 嵌套 func 字面量内的 return 属于内层函数，不应被外层误算。
	// 外层无 return → void；内层显式 int 不受影响。
	got := friCompileOK(t, "fri_nested.gx", `package main
func outer() { f := func() int { return 1 }; _ = f }
func main() { outer() }
`)
	containsAll(t, got, "func outer() {", "func() int { return 1 }")
	if strings.Contains(got, "func outer() int") {
		t.Fatalf("内层 func 的 return 不应被外层推断:\n%s", got)
	}
}

func TestFuncReturnInferExplicitUnchanged(t *testing.T) {
	got := friCompileOK(t, "fri_explicit.gx", `package main
func add(x int, y int) int { return x + y }
func main() { _ = add(1, 2) }
`)
	containsAll(t, got, "func add(x int, y int) int { return x + y }")
}

func TestFuncReturnInferLambdaUnchanged(t *testing.T) {
	// 箭头 lambda 不参与本变换，仍按 lambda 推断路径工作。
	got := friCompileOK(t, "fri_lambda.gx", `package main
func main() {
	f := (x int) => x + 1
	_ = f
}
`)
	containsAll(t, got, "func(x int) int")
}

// ------ 返回 lambda：推断的是函数类型，不是 body 结果类型 ------

func TestFuncReturnInferReturnLambdaGetter(t *testing.T) {
	// 用户的原始场景：sig n + return () => n。lambda body 返回 n 的值(int)，
	// 但被 return 的是 lambda 这个函数值，外层应推断为 func() int。
	// 含 Signal import，friTypeCheck 的 importer 解析不了 GX 模块路径，
	// 用 compileOK 做语法校验即可（类型合法性由 go build 端到端覆盖）。
	got := compileOK(t, "fri_lamgetter.gx", `package main
func makeGetter() {
	sig n = 5
	return () => n
}
func main() { _ = makeGetter() }
`)
	containsAll(t, got, "func makeGetter() func() int {")
}

func TestFuncReturnInferReturnLambdaWithParam(t *testing.T) {
	// 回归：曾错误地把 lambda body 的 int 当成整个函数返回类型，
	// 生成 `func makeInc() int { return func(x int) int {...} }` 非法 Go。
	got := friCompileOK(t, "fri_lamparam.gx", `package main
func makeInc() { return (x int) => x + 1 }
func main() { _ = makeInc() }
`)
	containsAll(t, got, "func makeInc() func(x int) int {")
}

func TestFuncReturnInferReturnFuncLiteral(t *testing.T) {
	got := friCompileOK(t, "fri_funclit.gx", `package main
func makeInc() { return func(x int) int { return x + 1 } }
func main() { _ = makeInc() }
`)
	containsAll(t, got, "func makeInc() func(x int) int {")
}

func TestFuncReturnInferReturnLambdaBool(t *testing.T) {
	got := friCompileOK(t, "fri_lambool.gx", `package main
func mk() { return () => 1 > 2 }
func main() { _ = mk() }
`)
	containsAll(t, got, "func mk() func() bool {")
}

func TestFuncReturnInferMultiBranchLambda(t *testing.T) {
	got := friCompileOK(t, "fri_lambranch.gx", `package main
func mk(b bool) { if b { return () => 1 }; return () => 2 }
func main() { _ = mk(true) }
`)
	containsAll(t, got, "func mk(b bool) func() int {")
}

func TestFuncReturnInferDirectSigValue(t *testing.T) {
	// 对照：直接返回 sig 值（非 lambda）仍推断为值类型 int。
	got := compileOK(t, "fri_directsig.gx", `package main
func getN() { sig n = 5; return n }
func main() { _ = getN() }
`)
	containsAll(t, got, "func getN() int {")
}

// ------ 跨函数推断图：链式/前向引用/多返回值/菱形依赖 ------
// 用户强调这是核心语言能力，必须扎实：被调函数自身也省略返回类型时，
// 调用者仍要能拿到推断出的签名（拓扑序回填），且与源码定义顺序无关。

func TestFuncReturnInferCrossFunctionGraph(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want []string
	}{
		{
			"前向引用:被调函数定义在后面",
			`package main
func b() { return a() }
func a() { return 42 }
func main() { _ = b() }
`,
			[]string{"func b() int {", "func a() int {"},
		},
		{
			"逆源码序三层链:c->b->a",
			`package main
func c() { return b() }
func b() { return a() }
func a() { return "hi" }
func main() { _ = c() }
`,
			[]string{"func c() string {", "func b() string {", "func a() string {"},
		},
		{
			"多返回值链式",
			`package main
func inner() { return 1, "x" }
func outer() { return inner() }
func main() { _, _ = outer() }
`,
			[]string{"func inner() (int, string) {", "func outer() (int, string) {"},
		},
		{
			"被调函数多分支一致",
			`package main
func inner(flag bool) { if flag { return 1 }; return 2 }
func outer() { return inner(true) }
func main() { _ = outer() }
`,
			[]string{"func inner(flag bool) int {", "func outer() int {"},
		},
		{
			"调用结果参与算术运算",
			`package main
func inner() { return 3 }
func outer() { return inner() + 1 }
func main() { _ = outer() }
`,
			[]string{"func inner() int {", "func outer() int {"},
		},
		{
			"调用结果参与字符串拼接",
			`package main
func inner() { return "a" }
func outer() { return "v=" + inner() }
func main() { _ = outer() }
`,
			[]string{"func inner() string {", "func outer() string {"},
		},
		{
			"菱形依赖:d调用b和c,b/c都调用a",
			`package main
func d() { return b() + c() }
func b() { return a() }
func c() { return a() }
func a() { return 2 }
func main() { _ = d() }
`,
			[]string{"func d() int {", "func b() int {", "func c() int {", "func a() int {"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := friCompileOK(t, "fri_graph.gx", c.src)
			containsAll(t, got, c.want...)
		})
	}
}

func TestFuncReturnInferChainFailurePropagates(t *testing.T) {
	// 被调函数推断不出（return nil）时，调用者 return 其结果也必须报诊断，
	// 不能静默降级 any / void 而把错误推迟到 Go 编译期。
	res, err := Compile("fri_chainfail.gx", `package main
func a() { return nil }
func b() { return a() }
func main() { _ = b() }
`)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	codes := friDiagCodes(res)
	if !hasCode(codes, "infer-return-failed") {
		t.Fatalf("期望 infer-return-failed 诊断，实际: %v", codes)
	}
	// a 与 b 都应有诊断（b 因依赖 a 的空签名而无法推断）。
	n := 0
	for _, c := range codes {
		if c == "infer-return-failed" {
			n++
		}
	}
	if n < 2 {
		t.Fatalf("期望 a 和 b 都有推断失败诊断，实际 infer-return-failed 数量=%d, codes=%v", n, codes)
	}
}

func TestFuncReturnInferChainWithRecursiveCallee(t *testing.T) {
	// 链中夹一个递归函数：递归者报 infer-recursive（须显式），
	// 调用者因拿不到其签名报 infer-return-failed。
	res, err := Compile("fri_chainrec.gx", `package main
func a(n int) { if n <= 1 { return 1 }; return n * a(n-1) }
func b() { return a(3) }
func main() { _ = b() }
`)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	codes := friDiagCodes(res)
	if !hasCode(codes, "infer-recursive") || !hasCode(codes, "infer-return-failed") {
		t.Fatalf("期望 infer-recursive + infer-return-failed 诊断，实际: %v", codes)
	}
}

// ------ 含数字的函数名：调用图识别不能漏掉 f1/foo2 这类标识符 ------
// 曾因 isExportedGoIdent 拒绝数字字符，导致调用边丢失、链式推断失败
// （多轮重试掩盖了该缺陷）。拓扑序优化后必须靠准确的调用图。

func TestFuncReturnInferNamesWithDigits(t *testing.T) {
	got := friCompileOK(t, "fri_digits.gx", `package main
func f0() { return f1() }
func f1() { return f2() }
func f2() { return 42 }
func main() { _ = f0() }
`)
	containsAll(t, got, "func f0() int {", "func f1() int {", "func f2() int {")
}

func TestFuncReturnInferRecursiveNameWithDigits(t *testing.T) {
	// 数字名递归也必须被环检测识别。
	res, err := Compile("fri_digitsrec.gx", `package main
func fib2(n int) { if n < 2 { return n }; return fib2(n-1) + fib2(n-2) }
func main() { _ = fib2(3) }
`)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if !hasCode(friDiagCodes(res), "infer-recursive") {
		t.Fatalf("数字名递归应报 infer-recursive, got %v", friDiagCodes(res))
	}
}

// ------ 压力/防退化：大规模逆序链 ------
// 拓扑序单轮推断应为 O(N+E)；旧的多轮重试是 O(N^2)。
// 用 400 个逆序定义的函数锁定不会死循环、不会慢到不可用、且全部推断成功。

func TestFuncReturnInferLargeReverseChain(t *testing.T) {
	const n = 400
	var sb strings.Builder
	sb.WriteString("package main\n")
	for i := 0; i < n-1; i++ {
		fmt.Fprintf(&sb, "func f%d() { return f%d() }\n", i, i+1)
	}
	fmt.Fprintf(&sb, "func f%d() { return 42 }\nfunc main() { _ = f0() }\n", n-1)
	got := friCompileOK(t, "fri_large.gx", sb.String())
	// 抽样确认首尾都补全了 int（而非静默留空）。
	containsAll(t, got, "func f0() int {", fmt.Sprintf("func f%d() int {", n-1))
}
