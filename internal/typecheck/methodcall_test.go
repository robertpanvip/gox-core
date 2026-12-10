package typecheck

// methodcall_test.go —— code review P2：语义判定必须区分方法调用与函数字段调用。

import (
	"strings"
	"testing"
)

const methodCallSrc = "package foo\n" +
	"type Config struct { Handler func() }\n" +
	"type Thing int\n" +
	"func (Thing) DoWork() {}\n" +
	"func run() {\n" +
	"    var c Config\n" +
	"    var t Thing\n" +
	"    c.Handler()\n" +
	"    t.DoWork()\n" +
	"}\n"

// offsetAt 返回子串 sub 第 n 次出现处的字节偏移。
func offsetAt(t *testing.T, src, sub string, nth int) int {
	t.Helper()
	off := 0
	for i := 0; i <= nth; i++ {
		idx := strings.Index(src[off:], sub)
		if idx < 0 {
			t.Fatalf("找不到 %q 第 %d 次出现", sub, nth)
		}
		off += idx
		if i < nth {
			off += len(sub) // 跳过本次命中，下一次从其后继续
		}
	}
	return off
}

func TestIsMethodCallAt(t *testing.T) {
	lookup := func(string) ([]File, bool) { return nil, false }
	in := NewImporter(lookup)

	// 方法调用 t.DoWork()：光标落在 DoWork 内 → true。
	methodOff := offsetAt(t, methodCallSrc, "DoWork", 1) // 第 0 次是声明，第 1 次是调用
	if !in.IsMethodCallAt(methodCallSrc, methodOff+1) {
		t.Fatal("方法调用应判定为 true")
	}
	// 函数类型字段调用 c.Handler()：形态相同但语义是 FieldVal → false。
	fieldOff := offsetAt(t, methodCallSrc, "Handler", 1) // 第 0 次是字段声明，第 1 次是调用
	if in.IsMethodCallAt(methodCallSrc, fieldOff+1) {
		t.Fatal("函数类型字段调用应判定为 false（不能冒充方法签名）")
	}
}
