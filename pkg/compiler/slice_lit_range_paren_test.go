package compiler

import (
	"strings"
	"testing"
)

// TestSliceCompositeLitInRange 回归：当文件含普通 Go 方法 .find() 时，
// 旧版 detectCollections 仅凭方法名字面匹配就全局开启集合降级，把 []T{} 变成
// list.List[T]{}，在 range 头部的泛型复合字面量与循环体 '{' 产生歧义。
// 修复后：只有 receiver 确实是切片变量的 chain 方法才开启降级，普通 d.find()
// 不触发；因此 range []string{} 保持原样且合法（cmd/link dwarf.go / os signal.go）。
func TestSliceCompositeLitInRange(t *testing.T) {
	src := "package p\n" +
		"type D struct{}\n" +
		"func (d *D) find(name string) int { return 0 }\n" +
		"func (d *D) f() {\n" +
		"\td.find(\"x\")\n" +
		"\tfor _, typ := range []string{\"a\", \"b\"} {\n" +
		"\t\t_ = typ\n" +
		"\t}\n" +
		"}\n"
	root := Parse(src)
	if got := Print(root); got != src {
		t.Fatalf("Print(Parse(src)) != src:\ngot  %q\nwant %q", got, src)
	}
	res := GenerateGoResult(root)
	if err := res.Validate(); err != nil {
		t.Fatalf("生成 Go 非法: %v\n生成源码:\n%s", err, res.GoSource)
	}
	// 普通 find() 不应被降级成集合链式调用。
	if strings.Contains(res.GoSource, "list.Of") || strings.Contains(res.GoSource, ".Find(") {
		t.Fatalf("普通方法 find() 被误判为集合链式调用:\n%s", res.GoSource)
	}
	// []string{} 不应被降级成 list.List[string]{}。
	if strings.Contains(res.GoSource, "list.List[string]") {
		t.Fatalf("切片字面量被误降级:\n%s", res.GoSource)
	}
}
