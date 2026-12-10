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

// code review P2：无 Selection 时只有确认为包成员调用才放行；receiver 无法
// 解析（unknown.Handler()）时保守拒绝，不再把"无法判定"当成"允许补签名"。
func TestIsMethodCallAtConservative(t *testing.T) {
	// 无法解析的 receiver：X 不在 Uses 里 → 拒绝。
	unknown := "package foo\nfunc run() { unknown.Handler() }\n"
	in := NewImporter(func(string) ([]File, bool) { return nil, false })
	off := offsetAt(t, unknown, "Handler", 0)
	if in.IsMethodCallAt(unknown, off+1) {
		t.Fatal("无法解析的 receiver 调用应保守拒绝")
	}

	// 包成员调用：X 是 *types.PkgName → 放行（fmt.Println 等 std hover 不回归）。
	lookup := func(path string) ([]File, bool) {
		if path == "example.com/lib" {
			return []File{{Name: "lib.go", Src: "package lib\nfunc Help() {}\n"}}, true
		}
		return nil, false
	}
	pkgCall := "package foo\nimport \"example.com/lib\"\nfunc run() { lib.Help() }\n"
	in2 := NewImporter(lookup)
	off2 := offsetAt(t, pkgCall, "Help", 0) // Help 声明在 lib.go，src 中只有这一处调用
	if !in2.IsMethodCallAt(pkgCall, off2+1) {
		t.Fatal("包成员调用应放行（避免误伤 std 包函数 hover）")
	}
}
