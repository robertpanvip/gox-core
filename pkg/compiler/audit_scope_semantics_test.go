package compiler

import (
	goparser "go/parser"
	"go/token"
	"strings"
	"testing"
)

// 本文件复现全仓库审查第一轮提出的三个编译器语义问题：
//  1. 短变量声明 RHS 错误绑定到新变量，漏掉外层 sig 读取；
//  2. 声明前引用被后续局部声明遮蔽（Resolver 缺少声明位置语义）；
//  4. 顶层 typed sig 生成非法 Go 类型（var n any int = 1）。
//
// 全部先复现（当前应失败），修复后转为回归测试。

// sigReadCount 统计生成代码里 `count()` 出现次数（读调用化标志）。
func sigReadCount(s string) int {
	return strings.Count(s, "count()")
}

func TestAudit_DeclBeforeRef(t *testing.T) {
	src := "package p\nsig count = 10\nfunc View() {\n\tprintln(count)\n\tcount := 20\n\tprintln(count)\n}\n"
	got := GenerateGoFromTree(Parse(src))
	// 第一处 println(count) 在 count:=20 声明之前，应读包级 sig → count()；
	// 第二处读局部变量 → count。合计恰好 1 次 count()。
	if n := sigReadCount(got); n != 1 {
		t.Errorf("声明前引用应读 sig：期望 1 次 count()，实际 %d 次\n%s", n, got)
	}
}

func TestAudit_ShortVarRHS(t *testing.T) {
	cases := []struct{ name, src string }{
		{"colon", "package p\nsig count = 10\nfunc View() {\n\tcount := count + 1\n\t_ = count\n}\n"},
		{"if-init", "package p\nsig count = 10\nfunc View() {\n\tif count := count + 1; count > 0 {}\n}\n"},
		{"switch-init", "package p\nsig count = 10\nfunc View() {\n\tswitch count := count + 1; count {}\n}\n"},
		{"for-init", "package p\nsig count = 10\nfunc View() {\n\tfor count := count + 1; count > 0; {}\n}\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := GenerateGoFromTree(Parse(c.src))
			// RHS 的 count 应读包级 sig → count()；至少 1 次读调用化。
			if n := sigReadCount(got); n < 1 {
				t.Errorf("短声明 RHS 应读外层 sig：期望 >=1 次 count()，实际 %d 次\n%s", n, got)
			}
		})
	}
}

// TestAudit_VarDeclBeforeRef 覆盖普通 var 声明（非 :=）的声明前引用：
// 声明前的 count 应读包级 sig，声明后的读局部变量。
func TestAudit_VarDeclBeforeRef(t *testing.T) {
	src := "package p\nsig count = 10\nfunc View() {\n\tprintln(count)\n\tvar count = 20\n\tprintln(count)\n}\n"
	got := GenerateGoFromTree(Parse(src))
	if n := sigReadCount(got); n != 1 {
		t.Errorf("普通 var 声明前引用应读 sig：期望 1 次 count()，实际 %d 次\n%s", n, got)
	}
}

// TestAudit_ShortVarReuseSameScope 覆盖审查提醒的同作用域复用规则：
// 同一作用域已有局部变量 x 时，`x, y := ...` 中的 x 是复用（非新声明），
// RHS 的 x 应指向本作用域已存在的 x，而非盲目退回父作用域。
// 注：按 Go 短声明作用域语义（声明自 Spec 结束起生效），RHS 的 y 指向外层
// sig y（读调用化 y()），而非本行新声明的 y——整条语句是单个 NAssign 后
// 的正确行为（旧实现把多左值拆成多条语句，y 意外读到局部值）。
func TestAudit_ShortVarReuseSameScope(t *testing.T) {
	src := "package p\nsig x = 1\nsig y = 2\nfunc View() {\n\tx := 10\n\tx, y := x + 1, y + 1\n\t_, _ = x, y\n}\n"
	got := GenerateGoFromTree(Parse(src))
	// 第二行 RHS 的 x 应读局部 x（非 sig，不补 ()）。
	if strings.Contains(got, "x, y := x() + 1") {
		t.Errorf("同作用域复用的 x 不应读调用化（应指向局部 x）:\n%s", got)
	}
	// RHS 的 y 按 Go 声明作用域语义指向外层 sig（读调用化），非本行新声明的 y。
	if !strings.Contains(normWS(got), "x, y := x + 1, y() + 1") {
		t.Errorf("RHS y 应读外层 sig（y()）:\n%s", got)
	}
}

func TestAudit_TypedSigCompiles(t *testing.T) {
	cases := []struct{ name, src string }{
		{"typed-int", "package p\nsig n int = 1\nfunc f() int { return n }\n"},
		{"typed-string", "package p\nsig name string = \"x\"\nfunc f() string { return name }\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := GenerateGoFromTree(Parse(c.src))
			if strings.Contains(got, " any int") || strings.Contains(got, " any string") {
				t.Errorf("typed sig 生成了非法类型:\n%s", got)
			}
			if _, err := goparser.ParseFile(token.NewFileSet(), "gen.go", got, goparser.AllErrors); err != nil {
				t.Errorf("生成产物不是合法 Go: %v\n%s", err, got)
			}
		})
	}
}
