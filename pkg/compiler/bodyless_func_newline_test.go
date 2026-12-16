package compiler

import "testing"

// TestBodylessFuncThenFuncDecl 锁定无体函数声明（Go 里由汇编/外部实现）后紧跟
// 另一函数声明的解析。
//
// 回归 bug：parseFunc 在处理 `func signalWaitUntilIdle()` 无体声明时，eatTrivia
// 吃掉了其后的换行，随后把下一行 `func process(sig os.Signal)` 的关键字 func
// （Ident kind）误判为返回类型，建成 resultlist(func)，导致 process 的整个签名
// 散成非法叶子，生成 `func process(var os any.Signal)`。根源是忽略 Go 的
// 「')' 结尾换行插入分号」规则——与 parseExpr 的换行分号修复同类。
func TestBodylessFuncThenFuncDecl(t *testing.T) {
	src := `package p

import "os"

func signalWaitUntilIdle()

func process(sig os.Signal) bool {
	return sig != nil
}

// 普通的 sig 参数函数（对照）
func want(sig int) bool {
	return sig > 0
}
`
	root := Parse(src)
	if got := Print(root); got != src {
		t.Errorf("round-trip 有损:\ngot  %q\nwant %q", got, src)
	}
	res, err := Compile("t.gx", src)
	if err != nil {
		t.Fatalf("Compile 失败: %v", err)
	}
	if err := res.Validate(); err != nil {
		t.Errorf("生成 Go 非法: %v\nAST:\n%s", err, dumpOpTree(root))
	}
}

// TestBodylessFuncNoResultLeak 确认无体声明不吞掉下一行 token 作为返回类型：
// 两个函数都建成独立 NFunc，且都保留正确名字。
func TestBodylessFuncNoResultLeak(t *testing.T) {
	src := `package p
func first()
func second(x int) int { return x }
`
	root := Parse(src)
	var names []string
	walk(root, func(n *Node) bool {
		if n.Kind == NFunc {
			names = append(names, n.Name)
		}
		return true
	})
	if len(names) != 2 || names[0] != "first" || names[1] != "second" {
		t.Errorf("期望两个独立函数 [first second]，got %v\nAST:\n%s", names, dumpOpTree(root))
	}
}
