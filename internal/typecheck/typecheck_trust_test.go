package typecheck

// typecheck_trust_test.go —— code review P1 守门：
//   P1-1 持久 Importer 跨查询复用同一类型图（依赖包只会被 lookup 一次）；
//   P1-2 目标签名含未解析依赖时 decided=false，不把不可信 false 当权威。

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"testing"
)

// TestImporterReusesTypeGraph 持有同一个 Importer 做多次 implements/methodsig 查询，
// 依赖包 mod.com/lib 的源码应只被 lookup 一次（类型图命中缓存），而每次新建
// Importer 的旧实现会重复 lookup。这是 P1-1"Importer 提升到会话级复用"的证据。
func TestImporterReusesTypeGraph(t *testing.T) {
	appSrc := "package app\n\nimport f \"mod.com/lib\"\n" +
		"type Worker interface { work(x f.Alias) bool }\n" +
		"type Impl int\nfunc (i Impl) work(x int) bool { return true }\n"
	libSrc := "package lib\n\ntype Alias = int\n"

	lookupCount := 0
	lookup := func(path string) ([]File, bool) {
		switch path {
		case "mod.com/app":
			return []File{{Name: "app.go", Src: appSrc}}, true
		case "mod.com/lib":
			lookupCount++
			return []File{{Name: "lib.go", Src: libSrc}}, true
		}
		return nil, false
	}

	in := NewImporter(lookup)
	for i := 0; i < 5; i++ {
		ok, decided := in.ImplementsByPath("mod.com/app", "Worker", "mod.com/app", "Impl")
		if !decided || !ok {
			t.Fatalf("第 %d 次查询 = %v,%v, want true,true", i, ok, decided)
		}
	}
	if lookupCount != 1 {
		t.Fatalf("依赖包 mod.com/lib 被 lookup %d 次, want 1（类型图应跨查询复用）", lookupCount)
	}
}

// TestImplementsUndecidedOnUnresolvedDep：接口的签名参数引用了虚拟 FS 中不存在
// 的包，go/types 会把它记为 invalid。此时即便候选类型"看起来不实现"，也必须
// decided=false 让调用方回退，而不是给出假的权威 false（P1-2 核心诉求）。
func TestImplementsUndecidedOnUnresolvedDep(t *testing.T) {
	pkgs := map[string]string{
		"foo": "package foo\n\nimport \"example.com/missing\"\n" +
			"type Worker interface { work(x missing.Data) bool }\n" +
			"type Impl int\nfunc (i Impl) work(x int) bool { return true }\n",
	}
	ok, decided := ImplementsByPath(byPathLookup(pkgs), "foo", "Worker", "foo", "Impl")
	if decided {
		t.Fatalf("接口依赖无法解析时应 decided=false, 得到 ok=%v decided=%v", ok, decided)
	}
}

// TestMethodSigUndecidedOnUnresolvedDep：方法参数含未解析依赖时签名不可信，
// decided=false，调用方回退原文，不展示残缺/误导的签名。
func TestMethodSigUndecidedOnUnresolvedDep(t *testing.T) {
	pkgs := map[string]string{
		"foo": "package foo\n\nimport \"example.com/missing\"\n" +
			"type Thing int\nfunc (Thing) Do(x missing.Data) bool { return true }\n",
	}
	sig, decided := MethodSignatureByPath(byPathLookup(pkgs), "foo", "Thing", "Do")
	if decided {
		t.Fatalf("方法签名依赖无法解析时应 decided=false, 得到 sig=%q decided=%v", sig, decided)
	}
}

// ---- 以下辅助确保 completeness 判定基于真实 go/types invalid 类型，而非猜测 ----

// assertInvalidSeen 验证 go/types 确实把未解析依赖记为 types.Invalid（前置假设）。
func TestUnresolvedDepIsInvalidType(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go",
		"package foo\nimport \"example.com/missing\"\ntype I interface { work(x missing.Data) bool }\n", 0)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	conf := types.Config{Importer: NewImporter(func(string) ([]File, bool) { return nil, false }).im, Error: func(error) {}}
	pkg, _ := conf.Check("foo", fset, []*ast.File{f}, nil)
	if pkg == nil {
		t.Fatal("check 返回 nil package")
	}
	obj := pkg.Scope().Lookup("I")
	if obj == nil {
		t.Fatal("未找到接口 I")
	}
	if !interfaceComplete(obj.Type()) {
		return // 符合预期：含 invalid，判定不可信
	}
	t.Fatal("期望接口签名被判定为不可信（含未解析依赖），但 interfaceComplete 返回 true")
}
