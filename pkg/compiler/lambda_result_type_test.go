package compiler

import (
	"strings"
	"testing"
)

// 这些场景 body 本可静态推断出具体类型，此前 inferExprType 不认识
// 「本文件函数调用」「struct 字段访问」「已声明变量」而降级 any，导致
// lambda 结果类型失真。回归：确保推断出精确类型而不是 any。

func TestLambdaResultCallsLocalFunc(t *testing.T) {
	src := `package main
func double(x int) int { return x * 2 }
func main() {
	f := (x int) => double(x)
	_ = f
}
`
	got := compileOK(t, "lamlocalfunc.gx", src)
	containsAll(t, got, `func(x int) int {return double(x)}`)
	assertNotContains(t, got, `func(x int) any {return double(x)}`, "本文件函数调用不应降级 any")
}

func TestLambdaResultStructField(t *testing.T) {
	src := `package main
type Person struct {
	Age int
	Name string
}
func main() {
	age := (p Person) => p.Age
	name := (p Person) => p.Name
	_, _ = age, name
}
`
	got := compileOK(t, "lamfield.gx", src)
	containsAll(t, got,
		`func(p p_Person) int {return p.p_Age}`,
		`func(p p_Person) string {return p.p_Name}`,
	)
	assertNotContains(t, got, `func(p p_Person) any`, "struct 字段访问不应降级 any")
}

func TestLambdaResultDeclaredVar(t *testing.T) {
	src := `package main
func main() {
	sig base = 10
	f := () => base
	_ = f
}
`
	got := compileOK(t, "lamvar.gx", src)
	containsAll(t, got, `func() int {return base()}`)
	if strings.Contains(got, `func() any`) {
		t.Fatalf("已声明变量读取不应降级 any:\n%s", got)
	}
}

// 遗留缺陷回归：`() => users[0].name` 的返回类型曾被"第一个字面量兜底"误判成
// 下标 `0` 的 int——字面量兜底扫描不追踪括号深度，括号内的 token 被当成表达式类型。
func TestLambdaResultIndexChainField(t *testing.T) {
	src := `package main

pub type User struct {
	pub name string
	pub age int
}

func main() {
	users := []User{User{name: "a", age: 1}}
	f4 := () => users[0].name
	f5 := () => users[0]
	_, _ = f4, f5
}
`
	got := compileOK(t, "lamidx.gx", src)
	containsAll(t, got, `func() string {return users[0].Name}`, `func() User {return users[0]}`)
	assertNotContains(t, got, `func() int {return users[0]`, "下标 0 不得误判为返回类型")
}

// 索引链 + 多级字段链：users[0] 的元素类型沿链传播。
func TestLambdaResultSliceElemChain(t *testing.T) {
	src := `package main

pub type Inner struct {
	pub n int
}

pub type Outer struct {
	pub inner Inner
}

func main() {
	outers := []Outer{}
	g := () => outers[0].inner.n
	_ = g
}
`
	got := compileOK(t, "lamchain.gx", src)
	containsAll(t, got, `func() int {return outers[0].Inner.N}`)
}

// 一元逻辑非 !expr 的返回类型应为 bool，此前 inferExprType 不认一元运算符，
// 也不把 ! 当作比较运算符，导致降级 any。
func TestLambdaResultUnaryNot(t *testing.T) {
	src := `package main
func main() {
	f := (x bool) => !x
	_ = f
}
`
	got := compileOK(t, "lamnot.gx", src)
	containsAll(t, got, `func(x bool) bool {return !x}`)
	assertNotContains(t, got, `func(x bool) any`, "一元 ! 应推断 bool，不应降级 any")
}

// 方法调用 recv.Method() 的返回类型应从方法签名推断。此前只支持本文件
// 具名函数调用 calledFuncResult 与字段访问，方法调用降级 any。
func TestLambdaResultMethodCall(t *testing.T) {
	src := `package main
type P struct{ v int }
func (p P) Val() int { return p.v }
func (p P) Label() string { return "p" }
func main() {
	f := (p P) => p.Val()
	g := (p P) => p.Label()
	_, _ = f, g
}
`
	got := compileOK(t, "lammethod.gx", src)
	containsAll(t, got,
		`func(p p_P) int {return p.p_Val()}`,
		`func(p p_P) string {return p.p_Label()}`,
	)
	assertNotContains(t, got, `func(p p) any`, "方法调用应按方法签名推断返回类型，不应降级 any")
}
