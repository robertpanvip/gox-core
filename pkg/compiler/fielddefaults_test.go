package compiler

import (
	"strconv"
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
	if !strings.Contains(out, "Card(gxApplyDefaultsCardProps(CardProps{") {
		t.Fatalf("应补全为 Card(gxApplyDefaultsCardProps(CardProps{...}, mask)), got:\n%s", out)
	}
	// 普通字段默认值：集中到 applyDefaults 函数，字面量不再内联。
	if !strings.Contains(out, `a.width = "200"`) {
		t.Errorf("缺失的普通字段默认值应集中在 applyDefaults 函数 a.width=\"200\", got:\n%s", out)
	}
	// 生成一次的函数签名 + mask 判断。
	if !strings.Contains(out, "func gxApplyDefaultsCardProps(a CardProps, assigned uint64) CardProps") {
		t.Errorf("应生成一次 applyDefaults 函数, got:\n%s", out)
	}
	// sig 字段默认值：保持内联包 Signal.New（不进 applyDefaults、不占 mask）。
	if !strings.Contains(out, `padding:Signal.New`) || !strings.Contains(out, `New("16")`) {
		t.Errorf("缺失的 sig 字段应内联 Signal.New(\"16\"), got:\n%s", out)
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
	// 显式字段置 mask=1，applyDefaults 跳过、保留 "Go"。
	if !strings.Contains(out, "gxApplyDefaultsBtnProps(BtnProps{label:\"Go\",},1)") {
		t.Errorf("显式 label 应置 mask=1 并保留, got:\n%s", out)
	}
	// 缺失字段 width 的默认值集中在函数里。
	if !strings.Contains(out, `a.width = "100"`) {
		t.Errorf("缺失字段默认值应集中在 applyDefaults a.width=\"100\", got:\n%s", out)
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

// applyDefaults：多个普通默认字段按声明顺序分配 mask 位，显式赋值（含空串）保住。
func TestApplyDefaultsMultiFieldMask(t *testing.T) {
	res, err := CompileScene("admulti.gx", `package main
import gxscene "github.com/robertpanvip/gox-core/runtime/scene"
type P struct {
	sig name string
	a string = "A"
	b string = "B"
	c string = "C"
}
func C(props P) *gxscene.Instance { return nil }
func main() {
	_ = <C name="n"/>
	_ = <C name="n" b="X"/>
	_ = <C name="n" a="" c="Z"/>
}
`)
	if err != nil {
		t.Fatal(err)
	}
	out := res.GoSource
	// 三普通默认字段按序 bit0/1/2（name 是必填 sig，不占 mask）；
	// 全缺失 mask=0，仅 b 显式 mask=2，a(空串)+c 显式 mask=1|4=5。
	for _, want := range []string{
		"gxApplyDefaultsP(P{name:Signal.New(\"n\"),},0)",
		"gxApplyDefaultsP(P{name:Signal.New(\"n\"),b:\"X\",},2)",
		"gxApplyDefaultsP(P{name:Signal.New(\"n\"),a:\"\",c:\"Z\",},5)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("应含调用点 %q, got:\n%s", want, out)
		}
	}
	// 函数体：三位判断 + 默认值。
	for _, want := range []string{
		`a.a = "A"`, `a.b = "B"`, `a.c = "C"`,
		"uint64(1)<<0", "uint64(1)<<1", "uint64(1)<<2",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("applyDefaults 函数应含 %q, got:\n%s", want, out)
		}
	}
}

// applyDefaults：函数名与已有声明重名时报错（不静默改名）。
func TestApplyDefaultsNameConflict(t *testing.T) {
	_, err := CompileScene("adconflict.gx", `package main
import gxscene "github.com/robertpanvip/gox-core/runtime/scene"
type P struct {
	width string = "200"
}
func gxApplyDefaultsP(a P, mask uint64) P { return a }
func C(props P) *gxscene.Instance { return nil }
func main() {
	_ = <C/>
}
`)
	if err == nil {
		t.Fatal("applyDefaults 函数与已有声明重名应报错")
	}
	if !strings.Contains(err.Error(), "重名") {
		t.Errorf("错误应提示重名, got: %v", err)
	}
}

// applyDefaults：普通默认字段超过 64 个时报错（uint64 装不下）。
func TestApplyDefaultsOverflow(t *testing.T) {
	var fields strings.Builder
	for i := 0; i < 65; i++ {
		fields.WriteString("f")
		fields.WriteString(strconv.Itoa(i))
		fields.WriteString(" string = \"v\"\n")
	}
	src := "package main\nimport gxscene \"github.com/robertpanvip/gox-core/runtime/scene\"\n" +
		"type P struct {\n" + fields.String() + "}\n" +
		"func C(props P) *gxscene.Instance { return nil }\nfunc main() { _ = <C/> }\n"
	_, err := CompileScene("adoverflow.gx", src)
	if err == nil {
		t.Fatal("超过 64 个默认字段应报错")
	}
	if !strings.Contains(err.Error(), "64") {
		t.Errorf("错误应提示 64 上限, got: %v", err)
	}
}
