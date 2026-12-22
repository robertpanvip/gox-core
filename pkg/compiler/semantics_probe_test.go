package compiler

// semantics_probe_test.go — 针对审查中「待验证」区域的探针测试：
// 跨文件 sig 的复合赋值/自增/闭包捕获、JSX Fragment 嵌套、显式 lambda 表达式体。
// 这些是探针，先观察生成代码，再决定断言口径。

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

func probeCompile(t *testing.T, name, src string, snap *syntaxapi.ContractSnapshot) string {
	t.Helper()
	res, err := CompileWithProjectContracts(name, src, auditMod, nil, snap)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	return res.GoSource
}

// 跨文件 sig 的复合赋值、自增、闭包捕获是否都正确调用化。
func TestProbe_CrossFileSigWrites(t *testing.T) {
	srcA := `package main
sig count = 10
func main() {}
`
	srcB := `package main
func bump() {
    count += 3
    count++
    f := func() int { return count }
    println(f(), count)
}
`
	snap := ScanPackageContracts(map[string]string{"a.gx": srcA, "b.gx": srcB})
	goSrc := probeCompile(t, "b.gx", srcB, snap)
	// count += 3 应为 count(count() + 3)；count++ 应为 count(count() + 1)。
	if strings.Contains(goSrc, "count += 3") || strings.Contains(goSrc, "count++") {
		t.Errorf("跨文件 sig 复合写/自增未降级:\n%s", goSrc)
	}
}

// 普通函数字面量 func(count){} 的参数也应遮蔽外层跨文件 sig。
func TestProbe_JsxFuncLitShadowsCrossFileSig(t *testing.T) {
	srcA := `package main
sig count = 10
func main() {}
`
	srcB := `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
func View() *scene.Instance {
    return <button onClick={func(count) { println(count) }}/>
}
`
	snap := ScanPackageContracts(map[string]string{"a.gx": srcA, "b.gx": srcB})
	goSrc := probeCompile(t, "b.gx", srcB, snap)
	if strings.Contains(goSrc, "count())") || strings.Contains(goSrc, "println(count())") {
		t.Errorf("函数字面量参数遮蔽 sig 被错误调用化:\n%s", goSrc)
	}
}

// JSX 多层 Fragment + 条件分支组合。
func TestProbe_JsxNestedFragments(t *testing.T) {
	src := `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
sig name = "x"
func View() *scene.Instance {
    return <div>
        <>
            {name}
            {name ? <><span>{name}</span><span>{name}</span></> : <b>{name}</b>}
        </>
    </div>
}
`
	goSrc := probeCompile(t, "main.gx", src, nil)
	if strings.Contains(goSrc, "name()()") {
		t.Errorf("嵌套 Fragment 出现重复调用:\n%s", goSrc)
	}
	if strings.Contains(goSrc, "name +") || strings.Contains(goSrc, "return name}") {
		t.Errorf("嵌套 Fragment 中 sig 读疑似未调用化:\n%s", goSrc)
	}
}
