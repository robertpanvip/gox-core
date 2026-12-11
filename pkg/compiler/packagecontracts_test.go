package compiler

import (
	"strings"
	"testing"
)

// TestCrossFileStructPropsContract 验证逐文件 build 下的跨文件组件契约注入：
// 文件 A 定义 Popover(PopoverProps)，文件 B 单独编译时使用 A 的契约，
// <Popover/> 应命中 struct props，生成 Popover(PopoverProps{...})。
func TestCrossFileStructPropsContract(t *testing.T) {
	srcA := `package widgets
import scene "github.com/robertpanvip/gox-core/runtime/scene"
type PopoverProps struct {
    sig label string
    width string = "240"
    sig open bool = false
    a string = "A"
    b string = "B"
    c string = "C"
    d string = "D"
    e string = "E"
}
pub func Popover(props PopoverProps) *scene.Instance {
    return <div width={props.width}>{props.label}</div>
}
`
	srcB := `package widgets
import scene "github.com/robertpanvip/gox-core/runtime/scene"
pub func Page() *scene.Instance {
    sig t = "hi"
    return <div><Popover label={t}/></div>
}
`
	contracts := ScanPackageContracts(map[string]string{"a.gx": srcA})
	if contracts.IsEmpty() {
		t.Fatal("ScanPackageContracts 未扫到任何组件契约")
	}
	if _, ok := contracts.comps["Popover"]; !ok {
		t.Fatalf("未扫到 Popover 契约，comps=%v", contracts.comps)
	}
	if _, ok := contracts.structs["PopoverProps"]; !ok {
		t.Fatalf("未扫到 PopoverProps struct，structs=%v", keysOf(contracts.structs))
	}

	// 不注入：跨文件调用退化为 scene.Props map。
	plain, err := CompileWithModule("b.gx", srcB, "")
	if err != nil {
		t.Fatalf("plain compile: %v", err)
	}
	if plain.InvalidGo {
		t.Fatalf("plain compile InvalidGo")
	}
	if strings.Contains(plain.GoSource, "PopoverProps{") {
		t.Errorf("未注入时不应命中 struct props，got:\n%s", plain.GoSource)
	}

	// 注入：跨文件调用命中 struct props，补全默认值。
	got, err := CompileWithContracts("b.gx", srcB, "", contracts)
	if err != nil {
		t.Fatalf("contracts compile: %v", err)
	}
	if got.InvalidGo {
		t.Fatalf("contracts compile InvalidGo, diags=%v", got.Analysis.Diagnostics())
	}
	if err := got.Validate(); err != nil {
		t.Fatalf("生成非法 Go: %v\ngot:\n%s", err, got.GoSource)
	}
	if !strings.Contains(got.GoSource, "PopoverProps{") {
		t.Errorf("注入后应生成 Popover(PopoverProps{...})，got:\n%s", got.GoSource)
	}
	// 调用点用跨文件 applyDefaults 包装：6 个普通默认字段（>5 阈值），
	// 调用方一个都没传 → mask=0。函数定义由 A 文件编译产出，不在此产物中。
	if !strings.Contains(got.GoSource, "genDPopoverProps(") {
		t.Errorf("跨文件调用点应生成 applyDefaults 包装, got:\n%s", got.GoSource)
	}
	if !strings.Contains(got.GoSource, "PopoverProps{label:t,open:") {
		t.Errorf("普通默认字段 width 不应内联到字面量, got:\n%s", got.GoSource)
	}
	// sig 字段 label 应透传 getter t，而非快照。
	if !strings.Contains(got.GoSource, "label: t") && !strings.Contains(got.GoSource, "label:t") {
		t.Errorf("sig 字段 label 应透传 t，got:\n%s", got.GoSource)
	}

	// A 文件（struct 定义所在文件）单独编译时，应生成 applyDefaults 函数定义，
	// 且默认值 "240" 集中在函数里。
	aRes, err := CompileWithModule("a.gx", srcA, "")
	if err != nil {
		t.Fatalf("a.gx compile: %v", err)
	}
	if !strings.Contains(aRes.GoSource, "func genDPopoverProps(a p_PopoverProps, assigned uint64) p_PopoverProps") {
		t.Errorf("定义文件应生成 applyDefaults 函数, got:\n%s", aRes.GoSource)
	}
	if !strings.Contains(aRes.GoSource, `a.width = "240"`) {
		t.Errorf("applyDefaults 函数应集中普通字段默认值 width=\"240\", got:\n%s", aRes.GoSource)
	}
}

func keysOf(m map[string]*structInfo) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// TestPubSigLowerFieldJSXKey 验证 `pub sig title`（小写书写 + pub 提升）的组件，
// JSX 调用 <Card title="hi"/> 生成的对象字面量键名须为提升后的 Title，
// 与 struct 字段定义一致；sig 值仍正确包 Signal.New。
func TestPubSigLowerFieldJSXKey(t *testing.T) {
	src := `package demo
import scene "github.com/robertpanvip/gox-core/runtime/scene"
type CardProps struct {
    pub sig title string
}
pub func Card(props CardProps) *scene.Instance {
    return <div>{props.title}</div>
}
pub func Page() *scene.Instance {
    return <Card title="hi"/>
}
`
	got, err := Compile("demo.gx", src)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if got.InvalidGo {
		t.Fatalf("InvalidGo, diags=%v", got.Analysis.Diagnostics())
	}
	// 键名必须是提升后的 Title，而非书写名 title（否则 Go 编译报未知字段）。
	if !strings.Contains(got.GoSource, "CardProps{Title:") {
		t.Errorf("JSX 键名应为提升后的 Title，got:\n%s", got.GoSource)
	}
	if strings.Contains(got.GoSource, "{title:") {
		t.Errorf("JSX 键名不应为书写名 title，got:\n%s", got.GoSource)
	}
	// sig 字段值仍须正确包装。
	if !strings.Contains(got.GoSource, `Signal.New("hi")`) {
		t.Errorf("sig 字段应包 Signal.New，got:\n%s", got.GoSource)
	}
}

// TestPubSigLowerFieldCrossFileJSXKey 验证跨文件场景：A 文件定义 pub sig 小写
// 字段的组件，B 文件用 PackageContracts 调用时，键名同样须提升到 Title。
func TestPubSigLowerFieldCrossFileJSXKey(t *testing.T) {
	srcA := `package widgets
import scene "github.com/robertpanvip/gox-core/runtime/scene"
type CardProps struct {
    pub sig title string
}
pub func Card(props CardProps) *scene.Instance {
    return <div>{props.title}</div>
}
`
	srcB := `package demo
import scene "github.com/robertpanvip/gox-core/runtime/scene"
pub func Page() *scene.Instance {
    return <Card title="hi"/>
}
`
	contracts := ScanPackageContracts(map[string]string{"card.gx": srcA})
	got, err := CompileWithContracts("page.gx", srcB, "", contracts)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if got.InvalidGo {
		t.Fatalf("InvalidGo, diags=%v", got.Analysis.Diagnostics())
	}
	if !strings.Contains(got.GoSource, "CardProps{Title:") {
		t.Errorf("跨文件 JSX 键名应为提升后的 Title，got:\n%s", got.GoSource)
	}
	if strings.Contains(got.GoSource, "{title:") {
		t.Errorf("跨文件 JSX 键名不应为书写名 title，got:\n%s", got.GoSource)
	}
}
