package compiler

import (
	"strings"
	"testing"
)

// TestTypeGuardLeadingAnd 守卫位于 && 链非首位：comma-ok 前置，lead 条件原样
// 保留（其中的 recv 读不替换为收窄变量），then 块仍按单标识符注入 shadow。
func TestTypeGuardLeadingAnd(t *testing.T) {
	src := `package main
func main() {
	var x any = 1
	flag := true
	if flag && x is int {
		println(x + 1)
	}
}
`
	got := tgStage(t, src)
	containsAll(t, got,
		"x.(int)",
		"flag && __gx_ok_",
		"x := __gx_v_",
	)
	assertNo(t, got, " is ", "守卫已消费")
}

// TestTypeGuardLeadingAndUsesRecv 前置条件也引用 recv 时不得收窄替换：
// `x != nil && x is int` 的 x != nil 必须保持 using 擦除后的 any（int 不能与 nil 比较）。
func TestTypeGuardLeadingAndUsesRecv(t *testing.T) {
	src := `package main
func main() {
	var x any = 1
	if x != nil && x is int {
		println(x)
	}
}
`
	got := tgStage(t, src)
	containsAll(t, got, "x.(int)", "x != nil && __gx_ok_")
	assertNotContains(t, got, "__gx_v_ != nil", "前置条件里的 recv 不应替换为收窄变量")
}

// TestTypeGuardLeadingAndTail 前置条件与尾部 && 条件共存：
// `flag && x is int && x > 0` → `; flag && ok && __gx_v > 0 {`。
func TestTypeGuardLeadingAndTail(t *testing.T) {
	src := `package main
func main() {
	var x any = 1
	flag := true
	if flag && x is int && x > 0 {
		println(x)
	}
}
`
	got := tgStage(t, src)
	containsAll(t, got,
		"flag && __gx_ok_",
		"&& __gx_v_",
		"> 0",
	)
	assertNo(t, got, " is ", "守卫已消费")
}

// TestTypeGuardNegated `if !(x is T)` 生成 `; !ok {`，且不做收窄（then 分支内
// recv 必不是 T，无法收窄到具体类型）。
func TestTypeGuardNegated(t *testing.T) {
	src := `package main
func main() {
	var x any = 1
	if !(x is int) {
		println("not int")
	}
}
`
	got := tgStage(t, src)
	containsAll(t, got, "x.(int)", "; !__gx_ok_")
	assertNotContains(t, got, "x := __gx_v_", "取反守卫不应注入收窄 shadow")
	assertNo(t, got, " is ", "守卫已消费")
}

// TestTypeGuardIsVariableInLeadingAnd `is` 作普通变量名时，&& 链扫描不得把它
// 误判为守卫关键字。
func TestTypeGuardIsVariableInLeadingAnd(t *testing.T) {
	src := `package main
func main() {
	is := true
	var x any = 1
	if is && x is int {
		println(x)
	}
}
`
	got := tgStage(t, src)
	containsAll(t, got, "is && __gx_ok_", "x.(int)")
}

// TestTypeGuardUnionTargetDiagnostic 联合目标（裸写与带括号）都给出明确诊断，
// 不静默产出非法的 `x.(int|string)` / `x.((int|string))`。
func TestTypeGuardUnionTargetDiagnostic(t *testing.T) {
	for _, typ := range []string{"int|string", "(int|string)"} {
		src := "package main\nfunc main() {\n\tvar x any = 1\n\tif x is " + typ + " { println(x) }\n}\n"
		if _, err := Compile("uniontarget.gx", src); err == nil {
			t.Fatalf("联合目标 %s 应报错", typ)
		} else if !strings.Contains(err.Error(), "暂不支持联合目标类型") {
			t.Errorf("联合目标 %s 应给出明确诊断, got %v", typ, err)
		}
	}
}

// TestTypeGuardNegatedEndToEnd 取反守卫端到端可编译（含联合擦除后的 any）。
func TestTypeGuardNegatedEndToEnd(t *testing.T) {
	src := `package main
func main() {
	var v int | string = 42
	if !(v is int) {
		println("not int")
	}
}
`
	got := compileOK(t, "negated.gx", src)
	containsAll(t, got, "v.(int)", "; !__gx_ok_")
	assertNo(t, got, " is ", "守卫已消费")
}
