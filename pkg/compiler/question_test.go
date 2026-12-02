package compiler

// question_test.go — 错误传播运算符 f()? 的行为锁定。
//
// 设计契约：
//   - ? 独占给错误传播；从 (T, error) 二元元组取 T，有 err 就提前 return。
//   - 只作用于函数调用；变量 x? / 三元 a ? b : c 报错。
//   - 当前函数最后一个返回值必须是 error。
//   - 纯编译期 desugar，零运行时依赖。
//   - 产用 go/types 校验生成 Go 的类型合法性（不只是语法）。

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"
)

// qTypeCheck 用 go/types 校验产物类型合法（能抓到 assignment mismatch 等语法检查抓不到的问题）。
func qTypeCheck(t *testing.T, src string) error {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "question.go", src, 0)
	if err != nil {
		return err
	}
	conf := types.Config{Importer: importer.Default()}
	_, err = conf.Check("question", fset, []*ast.File{f}, nil)
	return err
}

// qCompile 转译并返回产物，失败时 t.Fatal。
func qCompile(t *testing.T, src string) *Result {
	t.Helper()
	r, err := CompileSource(src)
	if err != nil {
		t.Fatalf("CompileSource 失败: %v", err)
	}
	return r
}

// 核心：赋值形式 data := f()? 取 T，有错 return 当前函数零值+err。
func TestQuestionAssignTuple(t *testing.T) {
	src := `package main
func fetch(s string) (string, error) { return s, nil }
func handle(s string) (string, error) {
    data := fetch(s)?
    return data, nil
}
`
	r := qCompile(t, src)
	out := r.GoSource
	for _, want := range []string{
		"data , __gx_err_",
		":= fetch(s)",
		"if __gx_err_",
		"!= nil",
		"return \"\", __gx_err_",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("产物缺少 %q，实际:\n%s", want, out)
		}
	}
	if err := qTypeCheck(t, out); err != nil {
		t.Fatalf("产物类型非法: %v\n%s", err, out)
	}
}

// 取 int 数据时零值是 0。
func TestQuestionZeroValueInt(t *testing.T) {
	src := `package main
func parse(s string) (int, error) { return 0, nil }
func handle(s string) (int, error) {
    n := parse(s)?
    return n, nil
}
`
	r := qCompile(t, src)
	if !strings.Contains(r.GoSource, "return 0, __gx_err_") {
		t.Fatalf("int 零值应为 0，实际:\n%s", r.GoSource)
	}
	if err := qTypeCheck(t, r.GoSource); err != nil {
		t.Fatalf("产物类型非法: %v\n%s", err, r.GoSource)
	}
}

// 当前函数返回 (int, string, error) 时，零值要按每个返回位生成。
func TestQuestionMultipleResults(t *testing.T) {
	src := `package main
func f() (int, error) { return 1, nil }
func handle() (int, string, error) {
    n := f()?
    return n, "ok", nil
}
`
	r := qCompile(t, src)
	for _, want := range []string{"return 0, \"\", __gx_err_"} {
		if !strings.Contains(r.GoSource, want) {
			t.Fatalf("产物缺少 %q，实际:\n%s", want, r.GoSource)
		}
	}
	if err := qTypeCheck(t, r.GoSource); err != nil {
		t.Fatalf("产物类型非法: %v\n%s", err, r.GoSource)
	}
}

// 语句形式丢弃值：f()? → _, e := f()。
func TestQuestionStmtTupleDiscardsValue(t *testing.T) {
	src := `package main
func save() (int, error) { return 0, nil }
func handle() error {
    save()?
    return nil
}
`
	r := qCompile(t, src)
	for _, want := range []string{"_, __gx_err_", ":= save()"} {
		if !strings.Contains(r.GoSource, want) {
			t.Fatalf("产物缺少 %q，实际:\n%s", want, r.GoSource)
		}
	}
	if err := qTypeCheck(t, r.GoSource); err != nil {
		t.Fatalf("产物类型非法: %v\n%s", err, r.GoSource)
	}
}

// 本文件定义的单 error 函数：语句形式 e := f()，不产生 assignment mismatch。
func TestQuestionStmtSingleError(t *testing.T) {
	src := `package main
func save() error { return nil }
func handle() error {
    save()?
    return nil
}
`
	r := qCompile(t, src)
	out := r.GoSource
	// 单 error 语句形式：e := save()，不应出现 `_, e :=`（那会 assignment mismatch）。
	if !strings.Contains(out, ":= save()") {
		t.Fatalf("产物缺少 := save()，实际:\n%s", out)
	}
	if strings.Contains(out, "_, __gx_err_") {
		t.Fatalf("单 error 不应生成双变量接收，实际:\n%s", out)
	}
	if err := qTypeCheck(t, out); err != nil {
		t.Fatalf("产物类型非法: %v\n%s", err, out)
	}
}

// 外部函数（签名未知）用语句形式 → 报错，不静默生成可能非法的 Go。
func TestQuestionRejectStmtUnknownCallee(t *testing.T) {
	src := `package main
import "os"
func handle() error {
    os.Remove("/tmp/x")?
    return nil
}
`
	_, err := CompileSource(src)
	if err == nil {
		t.Fatal("外部函数语句形式 ? 应报错，但成功了")
	}
	if !strings.Contains(err.Error(), "无法判定") {
		t.Fatalf("错误应提示无法判定返回形态，实际: %v", err)
	}
	if !strings.Contains(err.Error(), "if err :=") {
		t.Fatalf("错误应给出显式 if 指引，实际: %v", err)
	}
}

// 外部函数用赋值形式（二元元组）→ 宽松放行，交给 go/types 兜底。
func TestQuestionExternalAssign(t *testing.T) {
	src := `package main
import "strconv"
func handle(s string) (int, error) {
    n := strconv.Atoi(s)?
    return n, nil
}
`
	r := qCompile(t, src)
	if !strings.Contains(r.GoSource, "n , __gx_err_") {
		t.Fatalf("外部函数赋值形式应宽松放行，实际:\n%s", r.GoSource)
	}
	if err := qTypeCheck(t, r.GoSource); err != nil {
		t.Fatalf("产物类型非法: %v\n%s", err, r.GoSource)
	}
}

// 当前函数最后一个返回值不是 error → 报错。
func TestQuestionRejectNonErrorReturn(t *testing.T) {
	src := `package main
func f() (int, error) { return 0, nil }
func handle() int {
    n := f()?
    return n
}
`
	_, err := CompileSource(src)
	if err == nil {
		t.Fatal("当前函数返回 int 应报错，但成功了")
	}
	if !strings.Contains(err.Error(), "error") {
		t.Fatalf("错误应提示需要 error 返回，实际: %v", err)
	}
}

// 变量后加 ? → 报错。
func TestQuestionRejectVariable(t *testing.T) {
	src := `package main
func handle() error {
    x := 1
    x?
    return nil
}
`
	_, err := CompileSource(src)
	if err == nil {
		t.Fatal("变量 x? 应报错，但成功了")
	}
}

// 三元 ?: → 报错（? 独占给错误传播）。
func TestQuestionRejectTernary(t *testing.T) {
	src := `package main
func handle() int {
    x := 1 > 0 ? 1 : 2
    return x
}
`
	_, err := CompileSource(src)
	if err == nil {
		t.Fatal("三元 ?: 应报错，但成功了")
	}
}

// 单 error 函数用赋值形式 → 报错（没有数据可取）。
func TestQuestionRejectSingleErrorAssign(t *testing.T) {
	src := `package main
func save() error { return nil }
func handle() error {
    x := save()?
    _ = x
    return nil
}
`
	_, err := CompileSource(src)
	if err == nil {
		t.Fatal("单 error 函数用 x := f()? 应报错，但成功了")
	}
}

// 一条语句出现多个 ?：语句级 desugar 会把两条语句的替换区间错切，生成残留
// `!= nil` 的非法 Go（Compile 成功但 InvalidGo=true，属静默错误）。应报清晰诊断。
func TestQuestionRejectMultipleInOneStmt(t *testing.T) {
	src := `package main
func a() (int, error) { return 1, nil }
func b() (int, error) { return 2, nil }
func handle() (int, error) {
    x := a()? + b()?
    return x, nil
}
`
	_, err := CompileSource(src)
	if err == nil {
		t.Fatal("一条语句多个 ? 应报错，但成功了（会生成非法 Go）")
	}
	if !strings.Contains(err.Error(), "?") {
		t.Fatalf("错误应提示 ?，实际: %v", err)
	}
}

// ? 嵌在另一调用的实参中（use(a()?)）：desugar 会吃掉 use( 的闭括号，生成
// 括号不闭合的非法 Go。应报清晰诊断引导先拆临时变量。
func TestQuestionRejectNestedInCallArg(t *testing.T) {
	src := `package main
func a() (int, error) { return 1, nil }
func use(x int) int { return x }
func handle() (int, error) {
    y := use(a()?)
    return y, nil
}
`
	_, err := CompileSource(src)
	if err == nil {
		t.Fatal("嵌套在调用实参中的 ? 应报错，但成功了（会生成非法 Go）")
	}
	if !strings.Contains(err.Error(), "?") {
		t.Fatalf("错误应提示 ?，实际: %v", err)
	}
}
