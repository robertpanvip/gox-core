package gxcore

import (
	"strings"
	"testing"
)

// 评审第 6 轮 P1-2：Workspace 的类型引用/别名解析委托 Project，且按【文件级】
// import 作用域。同包两文件用相同 alias m 指向不同包，各自类型的字段/方法跳转
// 必须落到正确的包——旧 Workspace 逻辑用拼接 binding 的 importPath，做不到隔离。
func TestWorkspaceDelegateFileScopedAlias(t *testing.T) {
	docs := []WSDoc{
		{URI: "file:///models.gx", Src: "package models\npub type User struct { FromModels string }\npub func (u User) M1() {}\n", ImportPath: "app/models"},
		{URI: "file:///third.gx", Src: "package models\npub type User struct { FromThird string }\npub func (u User) M2() {}\n", ImportPath: "thirdparty/models"},
		{URI: "file:///a.gx", Src: "package app\nimport m \"app/models\"\nfunc a() { var x m.User; _ = x }\n", ImportPath: "app"},
		{URI: "file:///b.gx", Src: "package app\nimport m \"thirdparty/models\"\nfunc b() { var y m.User; _ = y }\n", ImportPath: "app"},
	}
	w := NewWorkspace(docs)
	gA := w.groupFor("file:///a.gx")
	gB := w.groupFor("file:///b.gx")
	if gA == nil || gB == nil {
		t.Fatal("应有 app 组的两个文件")
	}

	// 用 globalOffset 精确定位各 URI 里 m.User 的偏移（拼接源码按 docs 顺序）。
	srcA := "package app\nimport m \"app/models\"\nfunc a() { var x m.User; _ = x }\n"
	srcB := "package app\nimport m \"thirdparty/models\"\nfunc b() { var y m.User; _ = y }\n"
	lineA, colA := 2, indexOfLine(srcA, 2, "m.User")
	lineB, colB := 2, indexOfLine(srcB, 2, "m.User")
	offA, _ := gA.globalOffset("file:///a.gx", lineA, colA)
	offB, _ := gB.globalOffset("file:///b.gx", lineB, colB)
	ka := w.resolveTypeRef(gA, "m.User", offA)
	kb := w.resolveTypeRef(gB, "m.User", offB)
	if ka == nil || ka.pkg != "app/models" || ka.name != "User" {
		t.Fatalf("a.gx m.User 应解析到 app/models.User, got %+v", ka)
	}
	if kb == nil || kb.pkg != "thirdparty/models" || kb.name != "User" {
		t.Fatalf("b.gx m.User 应解析到 thirdparty/models.User, got %+v", kb)
	}
}

// indexOfLine 返回子串在指定源码行的字节列（测试辅助）。
func indexOfLine(src string, line int, sub string) int {
	lines := strings.Split(src, "\n")
	if line < 0 || line >= len(lines) {
		return 0
	}
	return strings.Index(lines[line], sub)
}
