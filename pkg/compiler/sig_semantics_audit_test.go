package compiler

// sig_semantics_audit_test.go — 编译器 sig 语义正确性专项审计回归测试。
// 覆盖 JSX 显式 sig 调用、JSX Lambda 局部遮蔽两类高风险路径。

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

const auditMod = "github.com/robertpanvip/gox-core"

func auditCompile(t *testing.T, name, src string, snap *syntaxapi.ContractSnapshot) string {
	t.Helper()
	var res *CompileResult
	var err error
	if snap == nil {
		res, err = Compile(name, src)
	} else {
		res, err = CompileWithProjectContracts(name, src, auditMod, nil, snap)
	}
	if err != nil {
		t.Fatalf("compile %s: %v", name, err)
	}
	if res == nil {
		t.Fatalf("nil result %s", name)
	}
	return res.GoSource
}

// 场景一：JSX 插值里显式写 sig 调用，不应再补一次 ()。
func TestAudit_JsxExplicitSigCall(t *testing.T) {
	cases := []struct {
		name, expr string
	}{
		{"bare", "{count}"},
		{"call", "{count()}"},
		{"add", "{count + 1}"},
		{"calladd", "{count() + 1}"},
	}
	for _, tc := range cases {
		t.Run("local_"+tc.name, func(t *testing.T) {
			src := `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
sig count = 10
func View() *scene.Instance {
    return <div>` + tc.expr + `</div>
}
`
			goSrc := auditCompile(t, "main.gx", src, nil)
			if strings.Contains(goSrc, "count()()") {
				t.Errorf("重复生成调用 count()()：\n%s", goSrc)
			}
		})
		t.Run("cross_"+tc.name, func(t *testing.T) {
			srcA := `package main
sig count = 10
func main() {}
`
			srcB := `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
func View() *scene.Instance {
    return <div>` + tc.expr + `</div>
}
`
			snap := ScanPackageContracts(map[string]string{"a.gx": srcA, "b.gx": srcB})
			goSrc := auditCompile(t, "b.gx", srcB, snap)
			if strings.Contains(goSrc, "count()()") {
				t.Errorf("跨文件重复生成调用 count()()：\n%s", goSrc)
			}
		})
	}
}

// 场景二：JSX Lambda 参数遮蔽包级 sig，不应把局部引用绑定到外层 sig。
func TestAudit_JsxLambdaShadowCrossFileSig(t *testing.T) {
	srcA := `package main
sig count = 10
func main() {}
`
	srcB := `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
func View() *scene.Instance {
    return <button onClick={(count) => { println(count) }}/>
}
`
	snap := ScanPackageContracts(map[string]string{"a.gx": srcA, "b.gx": srcB})
	goSrc := auditCompile(t, "b.gx", srcB, snap)
	if strings.Contains(goSrc, "count()") {
		t.Errorf("lambda 参数遮蔽 sig 被错误调用化：\n%s", goSrc)
	}
}
