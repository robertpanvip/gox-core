package compiler

import (
	"strings"
	"testing"
)

// struct 字段默认值：可选字段缺失时按声明补全；sig 字段的默认值包 Signal.New。
func TestStructFieldDefaults(t *testing.T) {
	res, err := CompileScene("fielddef.gx", `package main
import gxscene "github.com/robertpanvip/gox-core/runtime/scene"
type CardProps struct {
	sig title string
	width string = "200"
	sig padding string = "16"
}
func Card(props CardProps) *gxscene.Instance { return nil }
func main() {
	_ = <Card title="Hi"/>
}
`)
	if err != nil {
		t.Fatal(err)
	}
	out := res.GoSource
	if !strings.Contains(out, "Card(CardProps{") {
		t.Fatalf("应补全为 Card(CardProps{...}), got:\n%s", out)
	}
	// 普通字段默认值：字面量直填
	if !strings.Contains(out, `width:"200"`) {
		t.Errorf("缺失的普通字段应补默认值 width:\"200\", got:\n%s", out)
	}
	// sig 字段默认值：包 Signal.New（外部符号还原后为大写 Signal）
	if !strings.Contains(out, `padding:Signal.New`) || !strings.Contains(out, `New("16")`) {
		t.Errorf("缺失的 sig 字段应补 Signal.New(\"16\"), got:\n%s", out)
	}
}

// 显式提供的字段不被默认值覆盖。
func TestStructFieldDefaultsExplicitWins(t *testing.T) {
	res, err := CompileScene("fielddef2.gx", `package main
import gxscene "github.com/robertpanvip/gox-core/runtime/scene"
type BtnProps struct {
	label string = "OK"
	width string = "100"
}
func Btn(props BtnProps) *gxscene.Instance { return nil }
func main() {
	_ = <Btn label="Go"/>
}
`)
	if err != nil {
		t.Fatal(err)
	}
	out := res.GoSource
	if !strings.Contains(out, `label:"Go"`) {
		t.Errorf("显式字段应保留 label:\"Go\", got:\n%s", out)
	}
	if strings.Contains(out, `label:"OK"`) {
		t.Errorf("显式字段不应被默认值覆盖, got:\n%s", out)
	}
	if !strings.Contains(out, `width:"100"`) {
		t.Errorf("缺失字段应补默认值 width:\"100\", got:\n%s", out)
	}
}

// 必填字段（无默认值）缺失仍报错。
func TestStructFieldRequiredMissing(t *testing.T) {
	_, err := CompileScene("fielddef3.gx", `package main
import gxscene "github.com/robertpanvip/gox-core/runtime/scene"
type Props struct {
	title string
	width string = "200"
}
func Card(props Props) *gxscene.Instance { return nil }
func main() {
	_ = <Card width="100"/>
}
`)
	if err == nil {
		t.Fatal("必填字段 title 缺失应报错")
	}
	if !strings.Contains(err.Error(), "title") {
		t.Errorf("错误应含缺失字段名 title, got: %v", err)
	}
}

// kebab-case 属性名映射到 struct 的 Go 字段名。
func TestJSXTypedPropsKebabMapping(t *testing.T) {
	res, err := CompileScene("kebab.gx", `package main
import gxscene "github.com/robertpanvip/gox-core/runtime/scene"
type MenuProps struct {
	menuWidth string
	scrollTop string
}
func Menu(props MenuProps) *gxscene.Instance { return nil }
func main() {
	_ = <Menu menu-width="200" scroll-top="30"/>
}
`)
	if err != nil {
		t.Fatal(err)
	}
	out := res.GoSource
	if !strings.Contains(out, `menuWidth:"200"`) {
		t.Errorf("menu-width 应映射到 menuWidth, got:\n%s", out)
	}
	if !strings.Contains(out, `scrollTop:"30"`) {
		t.Errorf("scroll-top 应映射到 scrollTop, got:\n%s", out)
	}
}

// 缺失的 sig 字段（无显式默认值）应补 Signal.New(零值)，避免 nil Signal 读 panic。
func TestMissingSigFieldGetsZeroValue(t *testing.T) {
	res, err := CompileScene("sigzero.gx", `package main
import gxscene "github.com/robertpanvip/gox-core/runtime/scene"
type P struct {
	sig title string
	sig count int
	sig flag bool
}
func C(props P) *gxscene.Instance { return nil }
func main() {
	_ = <C title="Hi"/>
}
`)
	if err != nil {
		t.Fatal(err)
	}
	out := res.GoSource
	if !strings.Contains(out, `count:Signal.New(0)`) && !strings.Contains(out, `count: signal.New(0)`) {
		t.Errorf("缺失的 int sig 字段应补 Signal.New(0), got:\n%s", out)
	}
	if !strings.Contains(out, `flag:Signal.New(false)`) && !strings.Contains(out, `flag: signal.New(false)`) {
		t.Errorf("缺失的 bool sig 字段应补 Signal.New(false), got:\n%s", out)
	}
}
