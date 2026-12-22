package compiler

// jsx_scope_audit_test.go — JSX fragment 词法作用域专项回归。
// 覆盖：同一插值 fragment 内的局部声明不得反向污染外层同名包级 sig 引用。

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// TestAudit_JsxFragmentScopeNoCrossPollution 验证：fragment 内某嵌套作用域声明的
// 局部 count，不得遮蔽 fragment 中另一处对包级 sig count 的引用（后者应补 ()）。
func TestAudit_JsxFragmentScopeNoCrossPollution(t *testing.T) {
	src := `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
sig count = 10
func View() *scene.Instance {
    return <div>{ func() int { var count int; return count }() + count }</div>
}
`
	goSrc := auditCompile(t, "main.gx", src, nil)
	// 局部 var count 声明名不得被补 ()（生成 var count() int 是非法 Go）；
	// 函数体内局部读保持裸 count；末尾包级 sig count 必须变 count()。
	if strings.Contains(goSrc, "var count()") {
		t.Errorf("局部 var 声明名被错误补 ()：\n%s", goSrc)
	}
	if !strings.Contains(goSrc, "+ count()") {
		t.Errorf("外层包级 sig count 被局部声明污染，漏掉 ()：\n%s", goSrc)
	}
}

// TestAudit_JsxFragmentScopeCrossFile 验证：跨文件包级 sig 同样不被 fragment 内局部声明污染。
func TestAudit_JsxFragmentScopeCrossFile(t *testing.T) {
	srcA := `package main
sig count = 10
func main() {}
`
	srcB := `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
func View() *scene.Instance {
    return <div>{ func() int { var count int; return count }() + count }</div>
}
`
	snap := ScanPackageContracts(map[string]string{"a.gx": srcA, "b.gx": srcB})
	goSrc := auditCompile(t, "b.gx", srcB, snap)
	if strings.Contains(goSrc, "var count()") {
		t.Errorf("局部 var 声明名被错误补 ()：\n%s", goSrc)
	}
	if !strings.Contains(goSrc, "+ count()") {
		t.Errorf("跨文件包级 sig count 被局部声明污染，漏掉 ()：\n%s", goSrc)
	}
}

// TestAudit_JsxFragmentTwoScopesSameName 验证：两个兄弟 lambda 各自声明同名参数时，
// 不应互相污染；且两者都不应遮蔽 fragment 外的包级 sig（若有外层引用）。
func TestAudit_JsxFragmentTwoScopesSameName(t *testing.T) {
	src := `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
sig count = 10
func View() *scene.Instance {
    return <div onClick={(count) => { println(count) }}>{(x) => x + (count => count)(0)}</div>
}
`
	goSrc := auditCompile(t, "main.gx", src, nil)
	// 三处 count 都是局部参数/局部 var，均不得出现 count()（调用化）。
	if strings.Contains(goSrc, "count()") {
		t.Errorf("兄弟 lambda 的同名参数被错误调用化：\n%s", goSrc)
	}
	_ = syntaxapi.ContractSnapshot{} // 保持 import，便于后续扩展跨文件用例
}
