package compiler

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

func TestCompileStaticJSXComponentWithoutProps(t *testing.T) {
	src := `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
func Counter() *scene.Instance {
  sig count = 0
  return <button onClick={() => count = count + 1}>点击 {count} 次</button>
}
func App() *scene.Instance { return <Counter/> }
`
	res, err := Compile("static.gx", src)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.GoSource, "Counter(scene.Props") {
		t.Fatalf("无参数组件被错误降级为 scene.Props:\n%s", res.GoSource)
	}
	if !strings.Contains(nows(res.GoSource), "p_Counter()") {
		t.Fatalf("缺少无参数组件调用 p_Counter():\n%s", res.GoSource)
	}
}

func TestCompileBareWindowConfigLiteral(t *testing.T) {
	// 强制走文本签名回退，确保消费者项目不依赖编译器仓库的磁盘类型查询。
	old := currentExternalTypeQuery()
	SetExternalTypeQuery(nil)
	defer SetExternalTypeQuery(old)

	src := `package main
import (
  scene "github.com/robertpanvip/gox-core/runtime/scene"
  app "github.com/robertpanvip/gox-core/runtime/app"
)
func Counter() *scene.Instance { return <div/> }
func main() {
  handle := app.use(app.HeadlessBackend())
  handle.render(() => <Counter/>, {title: "Gox", width: 800, height: 600})
}
`
	res, err := Compile("window.gx", src)
	if err != nil {
		t.Fatal(err)
	}
	if res.InvalidGo {
		t.Fatalf("窗口配置生成了非法 Go:\n%s", res.GoSource)
	}
	want := `app.WindowConfig{Title:"Gox",Width:800,Height:600}`
	if !strings.Contains(nows(res.GoSource), want) {
		t.Fatalf("窗口配置未补全类型或导出字段，缺少 %q:\n%s", want, res.GoSource)
	}
}

func TestCompileSameFileJSXCompletesSigDefaults(t *testing.T) {
	// 同文件组件契约必须带 Order/Defaults：JSX 调用补全缺失的 sig 字段，
	// 否则生成的 nil Signal 在组件内 props.X() 时 panic。
	src := `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
pub type LabelProps struct {
  pub sig Text string = ""
  pub sig Tone string = ""
}
pub func Label(props LabelProps) *scene.Instance {
  return <div>{props.Text}</div>
}
pub func App() *scene.Instance {
  return <Label text="hi"/>
}
`
	res, err := Compile("samefile.gx", src)
	if err != nil {
		t.Fatal(err)
	}
	if res.InvalidGo {
		t.Fatalf("生成非法 Go:\n%s", res.GoSource)
	}
	got := nows(res.GoSource)
	if !strings.Contains(got, "Label(LabelProps{Text:Signal.New(\"hi\"),Tone:Signal.New(\"\"),})") {
		t.Fatalf("缺失的 sig 默认值未补全:\n%s", res.GoSource)
	}
}

func TestCompileCrossFilePubFieldLowercaseJSX(t *testing.T) {
	// 跨文件契约（同包 .gx 兄弟文件）里 pub 字段按规范写小写开头，
	// JSX 调用生成的字面量字段名必须是 Go 导出名（upperFirst），
	// 且私有字段仍保持书写名。
	siblings := map[string]string{
		"label.gx": `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
pub type LabelProps struct {
	pub sig text string = ""
	pub sig tone string = ""
	priv string
}
pub func Label(props LabelProps) *scene.Instance { return <div>{props.text}</div> }
`,
	}
	src := `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
pub func App() *scene.Instance { return <Label text="hi"/> }
`
	snap := ScanPackageContracts(siblings)
	res, err := CompileWithContracts("app.gx", src, syntaxapi.DefaultModule, snap)
	if err != nil {
		t.Fatal(err)
	}
	got := nows(res.GoSource)
	for _, anchor := range []string{"Label(LabelProps{Text:Signal.New(\"hi\")", "Tone:Signal.New(\"\")"} {
		if !strings.Contains(got, anchor) {
			t.Fatalf("跨文件 pub 字段小写未映射为导出字段名，缺少 %q:\n%s", anchor, res.GoSource)
		}
	}
}
