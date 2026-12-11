package compiler

// pubonly 语义测试（默认开启）：
//   - 无 pub 大写声明 → 加 p_ 前缀保留大小写（Foo → p_Foo）
//   - 无 pub 小写声明 → 原样（foo → foo）
//   - pub 声明 → 大写导出（foo → Foo）
//
// 关键守门用例：外部 Go 包符号（fmt.Println / http.StatusOK）绝不改写——
// 这是设计文档 §8 风险 2 点名的头号破坏点，一旦越界整个项目编译失败。

import (
	"strings"
	"testing"
)

const pubOnlyTag = "// gx:pubonly\n"

func compilePubOnly(t *testing.T, body string) string {
	t.Helper()
	res, err := Compile("pubonly.gx", pubOnlyTag+body)
	if err != nil {
		t.Fatalf("转译失败: %v\n源码:\n%s", err, body)
	}
	return res.GoSource
}

func assertHas(t *testing.T, g, want, label string) {
	t.Helper()
	if !strings.Contains(g, want) {
		t.Errorf("%s：产物应包含 %q\n--- 产物 ---\n%s", label, want, g)
	}
}

func assertNotHas(t *testing.T, g, bad, label string) {
	t.Helper()
	if strings.Contains(g, bad) {
		t.Errorf("%s：产物不应包含 %q\n--- 产物 ---\n%s", label, bad, g)
	}
}

// 守门测试 1：外部 Go 包符号的大小写必须由 Go 真实拼写决定，pubonly 绝不触碰。
func TestPubOnly_ExternalSymbolsUntouched(t *testing.T) {
	g := compilePubOnly(t, `package main
import "fmt"
import "net/http"
func main() {
	fmt.println("lower written")
	fmt.Println("upper written")
	_ = http.StatusOK
}
`)
	assertHas(t, g, "fmt.Println(\"lower written\")", "小写书写的外部函数")
	assertHas(t, g, "fmt.Println(\"upper written\")", "大写书写的外部函数")
	assertHas(t, g, "http.StatusOK", "全大写缩写常量")
	assertNotHas(t, g, "fmt.println", "外部函数不得被降级")
	assertNotHas(t, g, "http.statusOK", "外部常量不得被降级")
}

// 守门测试 2：pub 声明维持现状（大写导出）。
func TestPubOnly_PubDeclsUnchanged(t *testing.T) {
	g := compilePubOnly(t, `package main
pub func greet() {}
pub var url = "x"
func main() { greet(); _ = url }
`)
	assertHas(t, g, "func Greet()", "pub 函数仍大写")
	assertHas(t, g, "Greet()", "pub 函数引用还原为大写")
	assertNotHas(t, g, "func greet()", "pub 函数不得加前缀")
}

// 核心：大写无 pub 函数声明 → p_ 前缀，同文件调用点同步。
func TestPubOnly_UpperFuncLoweredWithRefs(t *testing.T) {
	g := compilePubOnly(t, `package main
func Foo() {}
func helper() { Foo() }
func main() { Foo(); helper() }
`)
	assertHas(t, g, "func p_Foo()", "大写无 pub 函数加 p_ 前缀")
	assertNotHas(t, g, "func Foo()", "不得保留大写声明")
	assertHas(t, g, "p_Foo()", "调用点加 p_ 前缀")
	// 用非 p_ 前缀边界确认无裸 Foo() 调用（assertNotHas "Foo()" 会被 p_Foo() 子串误伤）。
	if n := strings.Count(g, "Foo()"); n != strings.Count(g, "p_Foo()") {
		t.Errorf("存在未加前缀的裸 Foo() 调用：Foo() 出现 %d 次、p_Foo() 出现 %d 次\n%s",
			n, strings.Count(g, "p_Foo()"), g)
	}
}

// 类型：大写无 pub type → p_ 前缀，构造/引用同步。
func TestPubOnly_UpperTypeLowered(t *testing.T) {
	g := compilePubOnly(t, `package main
type Widget struct { x int }
func main() { w := Widget{x: 1}; _ = w }
`)
	assertHas(t, g, "type p_Widget struct", "大写无 pub 类型加 p_ 前缀")
	assertNotHas(t, g, "type Widget struct", "不得保留大写类型声明")
	assertHas(t, g, "p_Widget{", "类型引用同步改写")
}

// var/const：大写无 pub → p_ 前缀，引用同步。
func TestPubOnly_UpperVarConstLowered(t *testing.T) {
	g := compilePubOnly(t, `package main
const Max = 10
var Total = 0
func main() { Total = Max }
`)
	assertHas(t, g, "const p_Max = 10", "大写 const 加 p_ 前缀")
	assertHas(t, g, "var p_Total = 0", "大写 var 加 p_ 前缀")
	assertHas(t, g, "p_Total = p_Max", "var/const 引用同步改写")
}

// 全大写缩写：作为自己的无 pub 声明时加 p_ 前缀，作为外部符号引用时保持原样。
func TestPubOnly_AllCapsDeclLowered(t *testing.T) {
	g := compilePubOnly(t, `package main
const URL = "http://x"
func main() { _ = URL }
`)
	assertHas(t, g, "const p_URL =", "全大写缩写声明加 p_ 前缀")
	assertNotHas(t, g, "const URL =", "不得保留全大写声明")
	assertHas(t, g, "_ = p_URL", "全大写缩写引用同步改写")
}

// 方法名：大写无 pub 方法 → p_ 前缀，调用点同步。
func TestPubOnly_UpperMethodLowered(t *testing.T) {
	g := compilePubOnly(t, `package main
type box struct{}
func (b *box) Open() {}
func main() { b := box{}; b.Open() }
`)
	assertHas(t, g, "func (b *box) p_Open()", "大写无 pub 方法加 p_ 前缀")
	assertNotHas(t, g, "func (b *box) Open()", "不得保留大写方法声明")
	assertHas(t, g, "b.p_Open()", "方法调用点同步改写")
	assertNotHas(t, g, "b.Open()", "方法调用点不得保留大写")
}

// 字符串/注释里的大写名字不受影响（词法层天然隔离）。
func TestPubOnly_StringLiteralUntouched(t *testing.T) {
	g := compilePubOnly(t, `package main
func Foo() {}
func main() { _ = "Foo Bar URL" }
`)
	assertHas(t, g, `"Foo Bar URL"`, "字符串字面量内容不得改变")
}

// 端到端：struct 字段的 selector 引用、复合字面量字段名必须同步改写，
// 否则生成 Go 编译失败（unknown field p_X）。
func TestPubOnly_FieldRefsE2E(t *testing.T) {
	g := compilePubOnly(t, `package main
type Point struct { X int; Y int }
func (p *Point) Sum() int { return p.X + p.Y }
func main() { p := Point{X: 1, Y: 2}; _ = p.Sum() }
`)
	assertHas(t, g, "func (p *p_Point) p_Sum()", "指针接收者方法与类型加前缀")
	assertHas(t, g, "return p.p_X + p.p_Y", "方法体内字段 selector 改写")
	assertHas(t, g, "p_Point{p_X: 1, p_Y: 2}", "复合字面量字段名同步改写")
	assertNotHas(t, g, "p.X", "字段 selector 不得残留大写")
	assertNotHas(t, g, "{X:", "复合字面量首字段不得残留大写")
}

// selector 左侧是 import 包时绝不改写（http.StatusOK 是外部符号）。
func TestPubOnly_ImportSelectorUntouched(t *testing.T) {
	g := compilePubOnly(t, `package main
import "net/http"
func main() { _ = http.StatusOK }
`)
	assertHas(t, g, "http.StatusOK", "import 包的 selector 右侧保持原样")
	assertNotHas(t, g, "http.statusOK", "不得改写外部包符号")
}

// 默认开启的定点断言：无 pragma 时大写声明同样加前缀（新语义是默认行为）。
func TestPubOnly_DefaultOn(t *testing.T) {
	res, err := Compile("plain.gx", `package main
func Foo() {}
func main() { Foo() }
`)
	if err != nil {
		t.Fatal(err)
	}
	assertHas(t, res.GoSource, "func p_Foo()", "默认开启：大写声明加 p_ 前缀")
	assertNotHas(t, res.GoSource, "func Foo()", "默认开启：不得保留大写声明")
}

// enum 纳入 pubonly：无 pub 大写 enum 全链加前缀（类型名 p_Status / 常量
// p_StatusActive / parseStatus / 裸引用 / 成员引用）。
func TestPubOnly_UpperEnumLowered(t *testing.T) {
	g := compilePubOnly(t, `package main
enum Status { Active, Inactive }
pub enum Mode { Fast }
func check(s Status) bool { return s == Status.Active }
func main() { var s Status = Status.Active; _ = check(s); _ = Mode.Fast }
`)
	assertHas(t, g, "type p_Status int", "无 pub 大写 enum 类型加 p_ 前缀")
	assertHas(t, g, "p_StatusActive", "enum 成员常量加 p_ 前缀")
	assertHas(t, g, "func parseStatus", "enum parse 函数（小写开头）保持")
	assertHas(t, g, "func check(s p_Status)", "enum 裸类型引用加前缀")
	assertNotHas(t, g, "type Status", "不得保留大写 enum 类型")
	// pub enum 保持全大写导出
	assertHas(t, g, "type Mode int", "pub enum 类型保持大写")
	assertHas(t, g, "ModeFast", "pub enum 成员保持大写")
	assertHas(t, g, "func ParseMode", "pub enum parse 保持大写")
}

// enum 裸成员引用：源码可直接写拼接常量名 StatusActive。这类裸引用也要改成
// p_StatusActive，否则声明是 p_StatusActive 而引用仍是 StatusActive → undefined。
func TestPubOnly_UpperEnumBareMemberLowered(t *testing.T) {
	g := compilePubOnly(t, `package main
enum Status { Active, Inactive }
func main() { var s Status = StatusActive; _ = s }
`)
	assertHas(t, g, "var s p_Status = p_StatusActive", "裸拼接成员引用加 p_ 前缀")
	// 用 p_ 前缀边界确认无裸 StatusActive（直接 assertNotHas 会被 p_StatusActive 子串误伤）。
	if n := strings.Count(g, "StatusActive"); n != strings.Count(g, "p_StatusActive") {
		t.Errorf("存在未加前缀的裸 StatusActive：出现 %d 次、p_StatusActive %d 次\n%s",
			n, strings.Count(g, "p_StatusActive"), g)
	}
}

// enum 小写书写：无 pub 的小写 enum 行为不变。
func TestPubOnly_LowerEnumUnchanged(t *testing.T) {
	g := compilePubOnly(t, `package main
enum code { ok }
func main() { _ = code.Ok }
`)
	assertHas(t, g, "type code int", "小写 enum 类型保持小写")
	assertHas(t, g, "codeOk", "小写 enum 成员常量保持")
	assertHas(t, g, "func parseCode", "小写 enum parse 保持")
}

// 绑定驱动守门：pub 小写在提升为大写后，即使文件里另有同名无 pub 大写声明，
// pub 提升的大写也不得被 emit 二次改写。
func TestPubOnly_PubRaisedNotLoweredEvenWithSameName(t *testing.T) {
	g := compilePubOnly(t, `package main
func Foo() int { return 1 }
pub func foo() int { return 2 }
func main() { println(Foo(), foo()) }
`)
	assertHas(t, g, "func p_Foo() int { return 1 }", "无 pub 大写 Foo 加 p_ 前缀")
	assertHas(t, g, "func Foo() int { return 2 }", "pub foo 提升为大写 Foo，不改写")
	assertHas(t, g, "println(p_Foo(), Foo())", "调用点：无 pub 加前缀、pub 保持大写")
}

// 大小写共存守门：GX 允许 Foo 与 foo 两个不同声明共存。新规则下大写 Foo→p_Foo、
// 小写 foo→foo，天然不撞名，无需任何特殊消歧。
func TestPubOnly_CaseCoexistence(t *testing.T) {
	g := compilePubOnly(t, `package main
func Foo() int { return 1 }
func foo() int { return 2 }
func main() { println(foo(), Foo()) }
`)
	assertHas(t, g, "func p_Foo() int { return 1 }", "大写声明加前缀")
	assertHas(t, g, "func foo() int { return 2 }", "小写声明原样")
	assertHas(t, g, "println(foo(), p_Foo())", "调用点同步：小写原样、大写加前缀")
}

// 作用域守门：包级大写 Foo 与函数内局部 foo 不冲突（后者原样）。
func TestPubOnly_NoCollisionAcrossScopes(t *testing.T) {
	g := compilePubOnly(t, `package main
func Foo() int { return 1 }
func main() { foo := 2; println(Foo(), foo) }
`)
	assertHas(t, g, "func p_Foo() int { return 1 }", "包级 Foo 加前缀")
	assertHas(t, g, "foo := 2", "函数内局部 foo 原样保留")
}
