package compiler

// external_type_test.go —— 建树阶段外部包真实类型查询（go/types 注入点）守护。
//
// 验证三件事（均不改既有测试）：
//  1. 注入磁盘查询器后，handle.render(..., {cfg}) 的裸对象字面量旁挂真实 app.WindowConfig；
//  2. 磁盘查询器对 use→Handle→Render 第1参数确实走 go/types 拿到 WindowConfig（非文本猜）；
//  3. 注入 nil / 空 Lookup（模拟 wasm embedstd 未就绪）时自动回退文本法，行为与旧路径一致。

import (
	"testing"

	"github.com/robertpanvip/gox-core/internal/typecheck"
)

const objectLitExpectSrc = "package main\nimport (\n  scene \"github.com/robertpanvip/gox-core/runtime/scene\"\n  app \"github.com/robertpanvip/gox-core/runtime/app\"\n)\nfunc f(){ handle := app.use(app.HeadlessBackend()); handle.render(() => <div/>, {title: \"x\", width: 2, height: 2}) }\n"

// anonLitAt 取树中第一个匿名对象字面量节点。
func anonLitAt(root *Node) *Node {
	var found *Node
	walk(root, func(n *Node) bool {
		if found == nil && isAnonObjectLit(n) {
			found = n
		}
		return true
	})
	return found
}

// TestExternalTypeQueryRealType 注入磁盘查询器：旁挂类型必须是 app.WindowConfig。
func TestExternalTypeQueryRealType(t *testing.T) {
	lk := diskLookup()
	if lk == nil {
		t.Skip("disk lookup unavailable (no GOROOT/module root)")
	}
	defer restoreExtTypeQuery()()
	SetExternalTypeQuery(NewExternalTypeQuery(lk))

	root := Parse(objectLitExpectSrc)
	lit := anonLitAt(root)
	if lit == nil {
		t.Fatal("no anonymous object literal in tree")
	}
	if !lit.HasInferredType {
		t.Fatal("anonymous object literal has no inferred type")
	}
	if got := lit.InferredType.String(); got != "app.WindowConfig" {
		t.Fatalf("inferred type = %q, want app.WindowConfig", got)
	}
	// 建树只读：旁挂类型不改变无损打印。
	if Print(root) != objectLitExpectSrc {
		t.Fatal("Print(Parse(src)) != src after external type injection")
	}
}

// TestExternalTypeQueryEmitsValidWindowConfig 验证真实类型查询路径不仅旁挂类型，
// 最终生成的 Go 也必须通过语法闸门。
func TestExternalTypeQueryEmitsValidWindowConfig(t *testing.T) {
	lk := diskLookup()
	if lk == nil {
		t.Skip("disk lookup unavailable (no GOROOT/module root)")
	}
	defer restoreExtTypeQuery()()
	SetExternalTypeQuery(NewExternalTypeQuery(lk))

	res, err := Compile("window.gx", objectLitExpectSrc)
	if err != nil {
		t.Fatal(err)
	}
	if res.InvalidGo {
		t.Fatalf("外部类型查询路径生成了非法 Go:\n%s", res.GoSource)
	}
}

// TestExternalTypeQueryGoTypesSource 直接验证 go/types 底座拿到的是 WindowConfig，
// 且大小写容错（Go 方法名 Render / GX 小写 render）都命中。
func TestExternalTypeQueryGoTypesSource(t *testing.T) {
	imp := typecheck.NewImporter(diskLookupOrEmpty())
	const appPath = "github.com/robertpanvip/gox-core/runtime/app"
	for _, method := range []string{"render", "Render"} {
		text, decided := imp.MethodParamTypeByPath(appPath, "use", method, 1)
		if !decided || text != "WindowConfig" {
			t.Fatalf("MethodParamTypeByPath(use,%s,1) = (%q,%v), want (WindowConfig,true)", method, text, decided)
		}
	}
	// 不存在的构造函数 → 不可信，交给回退。
	if _, decided := imp.MethodParamTypeByPath(appPath, "no_such_ctor", "render", 1); decided {
		t.Fatal("nonexistent ctor must be undecided")
	}
}

// TestExternalTypeQueryFallback 未注入 / 空 Lookup 时回退文本法：旁挂类型仍是 app.WindowConfig，
// 与注入真实查询器时的产物一致（验证 wasm embedstd 未就绪场景零回归）。
func TestExternalTypeQueryFallback(t *testing.T) {
	defer restoreExtTypeQuery()()

	// 空 Lookup（等价 embedstd 数据未生成）→ 查询器关闭 → 回退文本法。
	SetExternalTypeQuery(NewExternalTypeQuery(func(string) ([]typecheck.File, bool) { return nil, false }))
	root := Parse(objectLitExpectSrc)
	lit := anonLitAt(root)
	if lit == nil || !lit.HasInferredType {
		t.Fatal("fallback path lost inferred type")
	}
	if got := lit.InferredType.String(); got != "app.WindowConfig" {
		t.Fatalf("fallback inferred type = %q, want app.WindowConfig", got)
	}

	// 完全未注入（nil）：同样回退文本法。
	SetExternalTypeQuery(nil)
	root2 := Parse(objectLitExpectSrc)
	lit2 := anonLitAt(root2)
	if lit2 == nil || !lit2.HasInferredType || lit2.InferredType.String() != "app.WindowConfig" {
		t.Fatal("nil external type query must fall back to text signature path")
	}
}

// restoreExtTypeQuery 保存当前注入器，返回恢复闭包（配 defer 使用，并发安全）。
func restoreExtTypeQuery() func() {
	old := currentExternalTypeQuery()
	return func() { SetExternalTypeQuery(old) }
}

// diskLookupOrEmpty 供直接底座测试：磁盘不可用时给一个空 Lookup（查询必然 false）。
func diskLookupOrEmpty() typecheck.Lookup {
	if lk := diskLookup(); lk != nil {
		return lk
	}
	return func(string) ([]typecheck.File, bool) { return nil, false }
}

// TestResetExternalTypeQueryKeepsResult 重建查询器（丢弃持久类型图）后，
// 期望类型推断结果不变——证明失效入口不破坏行为，仅换掉缓存。
func TestResetExternalTypeQueryKeepsResult(t *testing.T) {
	if diskLookup() == nil {
		t.Skip("disk lookup unavailable")
	}
	defer restoreExtTypeQuery()()

	ResetExternalTypeQuery()
	root := Parse(objectLitExpectSrc)
	lit := anonLitAt(root)
	if lit == nil || !lit.HasInferredType || lit.InferredType.String() != "app.WindowConfig" {
		t.Fatal("inference changed after ResetExternalTypeQuery")
	}
}

// TestInvalidateExternalTypeCache 统一失效入口（文本法 + go/types 两侧）后
// 结果仍一致；importPath 定向与空串全量两种入参都覆盖。
func TestInvalidateExternalTypeCache(t *testing.T) {
	if diskLookup() == nil {
		t.Skip("disk lookup unavailable")
	}
	defer restoreExtTypeQuery()()

	const appPath = "github.com/robertpanvip/gox-core/runtime/app"
	for _, ip := range []string{appPath, ""} {
		InvalidateExternalTypeCache(ip)
		root := Parse(objectLitExpectSrc)
		lit := anonLitAt(root)
		if lit == nil || !lit.HasInferredType || lit.InferredType.String() != "app.WindowConfig" {
			t.Fatalf("inference changed after InvalidateExternalTypeCache(%q)", ip)
		}
	}
}
