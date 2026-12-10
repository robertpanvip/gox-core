package typecheck

// completeness_test.go —— code review P1-2：完整性遍历必须覆盖别名、具名底层、
// 接口嵌入、泛型约束与 Union，不能让 invalid 藏在任一分支后面。

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"testing"
)

// checkType 用最小 Config 检查一段 Go 源码，返回指定类型的 types.Type。
// 依赖缺失时 go/types 会把缺失类型标为 invalid，这正是完整性闸门要抓的。
func checkNamedType(t *testing.T, src, name string) types.Type {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", src, 0)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	conf := types.Config{Importer: NewImporter(func(string) ([]File, bool) { return nil, false }).im, Error: func(error) {}}
	pkg, err := conf.Check("foo", fset, []*ast.File{f}, nil)
	if err != nil && pkg == nil {
		t.Fatalf("check: %v", err)
	}
	if pkg == nil {
		t.Fatal("check 返回 nil package")
	}
	obj := pkg.Scope().Lookup(name)
	if obj == nil {
		t.Fatalf("未找到类型 %s", name)
	}
	return obj.Type()
}

// 别名隐藏 invalid：type MissingAlias = missing.Data，接口用它做参数。
func TestTypeCompleteAliasHiddenInvalid(t *testing.T) {
	src := "package foo\nimport \"example.com/missing\"\n" +
		"type MissingAlias = missing.Data\n" +
		"type Worker interface { Run(MissingAlias) }\n"
	tp := checkNamedType(t, src, "Worker")
	if typeComplete(tp, map[types.Type]bool{}) {
		t.Fatal("别名后的 invalid 被漏判：typeComplete 应返回 false")
	}
	if interfaceComplete(tp) {
		t.Fatal("interfaceComplete 应识别别名隐藏的 invalid")
	}
}

// 接口嵌入缺失包：interface { io.Reader }，io 无法加载。
func TestInterfaceCompleteEmbeddedMissing(t *testing.T) {
	src := "package foo\nimport \"example.com/missing\"\n" +
		"type Reader interface { missing.Reader }\n"
	tp := checkNamedType(t, src, "Reader")
	if interfaceComplete(tp) {
		t.Fatal("嵌入类型依赖缺失时 interfaceComplete 应返回 false")
	}
}

// 具名类型底层含 invalid：type MyData missing.Data（虽非别名也应在底层现形）。
func TestTypeCompleteNamedUnderlyingInvalid(t *testing.T) {
	src := "package foo\nimport \"example.com/missing\"\n" +
		"type MySlice []missing.Data\n"
	tp := checkNamedType(t, src, "MySlice")
	if typeComplete(tp, map[types.Type]bool{}) {
		t.Fatal("具名类型底层含 invalid 时 typeComplete 应返回 false")
	}
}

// 泛型约束引用缺失依赖：type Box[T missing.Data] struct{}。
func TestTypeCompleteTypeParamConstraintInvalid(t *testing.T) {
	src := "package foo\nimport \"example.com/missing\"\n" +
		"type Box[T missing.Data] struct{ v T }\n"
	tp := checkNamedType(t, src, "Box")
	if typeComplete(tp, map[types.Type]bool{}) {
		t.Fatal("泛型约束含 invalid 时 typeComplete 应返回 false")
	}
}

// 自引用递归类型不应导致死循环。
func TestTypeCompleteRecursiveStructNoHang(t *testing.T) {
	src := "package foo\n" +
		"type Node struct { next *Node; v int }\n"
	tp := checkNamedType(t, src, "Node")
	if !typeComplete(tp, map[types.Type]bool{}) {
		t.Fatal("良构的递归类型应判定为完整")
	}
}

// code review P1：递归函数类型 type Handler func(Handler) 曾在
// typeComplete→Underlying→signatureComplete→typeComplete 链路里因每次新建 seen
// 而无限递归、栈溢出。统一 seen 后应正确截断并返回完整。
func TestTypeCompleteRecursiveFuncTypeNoOverflow(t *testing.T) {
	src := "package foo\n" +
		"type Handler func(Handler)\n" +
		"type Callback func(Callback) Handler\n" +
		"type Recursive struct { Next *Recursive; Fn Handler }\n"
	for _, name := range []string{"Handler", "Callback", "Recursive"} {
		tp := checkNamedType(t, src, name)
		if !typeComplete(tp, map[types.Type]bool{}) {
			t.Fatalf("良构的递归类型 %s 应判定为完整", name)
		}
		if !methodsComplete(tp) {
			t.Fatalf("良构的递归类型 %s 方法集应完整", name)
		}
	}
}
