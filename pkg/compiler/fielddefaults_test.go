package compiler

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
)

// struct 字段默认值：可选字段缺失时按声明补全；sig 字段的默认值包 Signal.New。
func TestStructFieldDefaults(t *testing.T) {
	res, err := CompileScene("fielddef.gx", `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
type CardProps struct {
	sig title string
	width string = "200"
	sig padding string = "16"
}
func Card(props CardProps) *scene.Instance { return nil }
func main() {
	_ = <Card title="Hi"/>
}
`)
	if err != nil {
		t.Fatal(err)
	}
	out := res.GoSource
	// 普通默认字段只有 1 个（<=5 阈值），回退调用点内联，不生成函数。
	if !strings.Contains(out, `p_Card(p_CardProps{title:Signal.New("Hi"),width:"200",padding:Signal.New("16"),})`) {
		t.Fatalf("缺失字段应在调用点内联默认值，got:\n%s", out)
	}
	if strings.Contains(out, "genDCardProps") {
		t.Errorf("字段数 <=5 不应生成 applyDefaults 函数, got:\n%s", out)
	}
	// sig 字段默认值：保持内联包 Signal.New（不进 applyDefaults、不占 mask）。
	if !strings.Contains(out, `padding:Signal.New`) || !strings.Contains(out, `New("16")`) {
		t.Errorf("缺失的 sig 字段应内联 Signal.New(\"16\"), got:\n%s", out)
	}
}

// 显式提供的字段不被默认值覆盖。
func TestStructFieldDefaultsExplicitWins(t *testing.T) {
	res, err := CompileScene("fielddef2.gx", `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
type BtnProps struct {
	label string = "OK"
	width string = "100"
}
func Btn(props BtnProps) *scene.Instance { return nil }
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
	// 字段数 2（<=5 阈值）走内联：显式 label 保留，缺失 width 内联默认值。
	if !strings.Contains(out, `p_Btn(p_BtnProps{label:"Go",width:"100",})`) {
		t.Errorf("应内联默认值并保留显式 label, got:\n%s", out)
	}
	if strings.Contains(out, "genDBtnProps") {
		t.Errorf("字段数 <=5 不应生成 applyDefaults 函数, got:\n%s", out)
	}
}

// 必填字段（无默认值）缺失仍报错。
func TestStructFieldRequiredMissing(t *testing.T) {
	_, err := CompileScene("fielddef3.gx", `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
type Props struct {
	title string
	width string = "200"
}
func Card(props Props) *scene.Instance { return nil }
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
import scene "github.com/robertpanvip/gox-core/runtime/scene"
type MenuProps struct {
	menuWidth string
	scrollTop string
}
func Menu(props MenuProps) *scene.Instance { return nil }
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
import scene "github.com/robertpanvip/gox-core/runtime/scene"
type P struct {
	sig title string
	sig count int
	sig flag bool
}
func C(props P) *scene.Instance { return nil }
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
import scene "github.com/robertpanvip/gox-core/runtime/scene"
type P struct {
	sig name string
	a string = "A"
	b string = "B"
	c string = "C"
	d string = "D"
	e string = "E"
	f string = "F"
}
func C(props P) *scene.Instance { return nil }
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
	// 六个普通默认字段（>5 阈值）才生成函数；按序 bit0..5（name 是 sig 不占 mask）；
	// 全缺失 mask=0，仅 b 显式 mask=2，a(空串)+c 显式 mask=1|4=5。
	for _, want := range []string{
		"genDP(p_P{name:Signal.New(\"n\"),},0)",
		"genDP(p_P{name:Signal.New(\"n\"),b:\"X\",},2)",
		"genDP(p_P{name:Signal.New(\"n\"),a:\"\",c:\"Z\",},5)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("应含调用点 %q, got:\n%s", want, out)
		}
	}
	// 函数体：六位判断 + 默认值。
	for _, want := range []string{
		`a.a = "A"`, `a.b = "B"`, `a.c = "C"`,
		`a.d = "D"`, `a.e = "E"`, `a.f = "F"`,
		"uint64(1)<<0", "uint64(1)<<1", "uint64(1)<<2",
		"uint64(1)<<3", "uint64(1)<<4", "uint64(1)<<5",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("applyDefaults 函数应含 %q, got:\n%s", want, out)
		}
	}
}

// applyDefaults：函数名与已有声明重名时报错（不静默改名）。
func TestApplyDefaultsNameConflict(t *testing.T) {
	_, err := CompileScene("adconflict.gx", `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
type P struct {
	a string = "A"
	b string = "B"
	c string = "C"
	d string = "D"
	e string = "E"
	f string = "F"
}
func genDP(a P, mask uint64) P { return a }
func C(props P) *scene.Instance { return nil }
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

// applyDefaults 阈值：普通默认字段 <=5 内联、>5 才生成函数（边界 5/6）。
func TestApplyDefaultsFieldThreshold(t *testing.T) {
	for _, c := range []struct {
		n        int
		wantFunc bool
	}{
		{1, false}, {5, false}, {6, true}, {7, true},
	} {
		var fields strings.Builder
		for i := 0; i < c.n; i++ {
			fmt.Fprintf(&fields, "\tf%d string = \"v%d\"\n", i, i)
		}
		src := "package main\nimport scene \"github.com/robertpanvip/gox-core/runtime/scene\"\n" +
			"type P struct {\n" + fields.String() + "}\n" +
			"func C(props P) *scene.Instance { return nil }\nfunc main() { _ = <C/> }\n"
		res, err := CompileScene("adth.gx", src)
		if err != nil {
			t.Fatalf("n=%d: %v", c.n, err)
		}
		out := res.GoSource
		hasFunc := strings.Contains(out, "func genDP(")
		if hasFunc != c.wantFunc {
			t.Errorf("n=%d: wantFunc=%v got=%v\n%s", c.n, c.wantFunc, hasFunc, out)
		}
		if hasFunc {
			// 函数路径：调用点应是 genDP(P{...},0)，无内联默认值。
			if !strings.Contains(out, "genDP(p_P{},0)") {
				t.Errorf("n=%d: 函数路径调用点应有 mask=0, got:\n%s", c.n, out)
			}
		} else {
			// 内联路径：调用点应内联 f0 默认值，且无函数。
			if !strings.Contains(out, `f0:"v0"`) {
				t.Errorf("n=%d: 内联路径应内联默认值, got:\n%s", c.n, out)
			}
		}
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
	src := "package main\nimport scene \"github.com/robertpanvip/gox-core/runtime/scene\"\n" +
		"type P struct {\n" + fields.String() + "}\n" +
		"func C(props P) *scene.Instance { return nil }\nfunc main() { _ = <C/> }\n"
	_, err := CompileScene("adoverflow.gx", src)
	if err == nil {
		t.Fatal("超过 64 个默认字段应报错")
	}
	if !strings.Contains(err.Error(), "64") {
		t.Errorf("错误应提示 64 上限, got: %v", err)
	}
}

// stripWS 去掉所有空白，让具名字面量断言不受源码空格保留影响。
func stripWS(s string) string { return strings.Join(strings.Fields(s), "") }

// assertValidGo 确认产物是合法 Go（语法闸门在 CompileScene 内部已跑，此处显式断言）。
func assertValidGo(t *testing.T, res *Result) {
	t.Helper()
	if res.InvalidGo {
		t.Fatalf("产物应为合法 Go，但 InvalidGo=true:\n%s", res.GoSource)
	}
}

// 源码手写的具名字面量 Type{...} 也要按调用点显式字段算 mask、包 genD。
// detectObjectLits 只认裸 {...}（'{' 前需是表达式起始前缀），具名字面量的
// '{' 前是类型名，故由 wrapNamedCompositeWithDefaults 单独补齐。
func TestApplyDefaultsNamedCompositeLit(t *testing.T) {
	res, err := CompileScene("adnamed.gx", `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
type Style struct {
	a string = "A"
	b string = "B"
	c string = "C"
	d string = "D"
	e string = "E"
	f string = "F"
}
func C(props Style) *scene.Instance { return nil }
func main() {
	_ = C(Style{a: "1"})
	_ = C(Style{b: "X", d: "Y"})
	_ = C(Style{})
	_ = C({c: "Z"})
}
`)
	if err != nil {
		t.Fatal(err)
	}
	assertValidGo(t, res)
	out := res.GoSource
	compact := stripWS(out)
	// 具名字面量：显式字段按声明顺序置位；空字面量 mask=0；
	// 裸字面量仍走原逻辑，形态一致，不重复包裹。
	for _, want := range []string{
		"genDStyle(p_Style{a:\"1\"},1)",
		"genDStyle(p_Style{b:\"X\",d:\"Y\"},10)", // bit1|bit3 = 2|8 = 10
		"genDStyle(p_Style{},0)",
		"genDStyle(p_Style{c:\"Z\"},4)",
	} {
		if !strings.Contains(compact, want) {
			t.Errorf("应含调用点 %q, got:\n%s", want, out)
		}
	}
	// 每个调用点只包一层 genD（不能出现嵌套）。
	if strings.Contains(out, "genDStyle(genDStyle") {
		t.Errorf("不应重复包裹 genD, got:\n%s", out)
	}
	// 函数只生成一次。
	if n := strings.Count(out, "func genDStyle("); n != 1 {
		t.Errorf("genDStyle 函数应只生成 1 次, got %d:\n%s", n, out)
	}
}

// 非实参位置（如 _ = Style{...}）的具名字面量也应被包裹，覆盖 inferArgExpectType
// 返回空的场景（ptrPrefix 为空，按值包裹）。
func TestApplyDefaultsNamedCompositeInAssign(t *testing.T) {
	res, err := CompileScene("adassign.gx", `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
type Style struct {
	a string = "A"
	b string = "B"
	c string = "C"
	d string = "D"
	e string = "E"
	f string = "F"
}
func C(props Style) *scene.Instance { return nil }
func main() {
	_ = Style{a: "1"}
}
`)
	if err != nil {
		t.Fatal(err)
	}
	assertValidGo(t, res)
	out := res.GoSource
	if !strings.Contains(stripWS(out), "genDStyle(p_Style{a:\"1\"},1)") {
		t.Errorf("赋值位置具名字面量也应包 genD, got:\n%s", out)
	}
}

// selector 形态 pkg.Type{...} 不应被误识别为具名字面量补 genD。
// 直接对 pass 构造 token 流做单元测试：本地定义 Style（有 layout），
// 源码里写 p.Style{...}（selector），断言其不被包裹。
func TestApplyDefaultsNamedCompositeSkipsSelector(t *testing.T) {
	src := `package main
type Style struct {
	a string = "A"
	b string = "B"
	c string = "C"
	d string = "D"
	e string = "E"
	f string = "F"
}
func main() {
	var p = Style{}
	_ = p.Style{a: "1"}
}
`
	defs := collectAndStripFieldDefaults(New(src).AllTokens())
	toks := New(src).AllTokens()
	out := wrapNamedCompositeWithDefaults(toks, nil, nil, defs)
	emitted, _ := emit(out, "sel.gx")
	compact := stripWS(emitted)
	// 正向：本地 Style{} 处于 '=' 之后，不是 selector，应被包裹一次。
	// 注意：此处直接调用底层 emit（非完整管线），不经过 pubonly 的 caseMap，
	// 故产物保留源码书写名 Style，不降级为小写。
	if !strings.Contains(compact, "genDStyle(Style{},0)") {
		t.Errorf("本地 Style{} 应被包裹, got:\n%s", emitted)
	}
	// 反向：p.Style{...} 是 selector（'Style' 前是 '.'），不应被包裹。
	if strings.Contains(compact, "p.genDStyle") {
		t.Errorf("selector p.Style{...} 不应被包裹, got:\n%s", emitted)
	}
}

// 指针期望类型 *T：具名字面量包成 &genDT(T{...}, mask)，取址放最外层。
func TestApplyDefaultsNamedCompositePtr(t *testing.T) {
	res, err := CompileScene("adptr.gx", `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
type Style struct {
	a string = "A"
	b string = "B"
	c string = "C"
	d string = "D"
	e string = "E"
	f string = "F"
}
func C(props *Style) *scene.Instance { return nil }
func main() {
	_ = C(Style{a: "1"})
}
`)
	if err != nil {
		t.Fatal(err)
	}
	assertValidGo(t, res)
	out := res.GoSource
	if !strings.Contains(stripWS(out), "p_C(&genDStyle(p_Style{a:\"1\"},1))") {
		t.Errorf("指针期望类型应包成 &genDStyle(...), got:\n%s", out)
	}
}

// sig 字段与具名字面量共存：sig 字段仍内联 Signal.New，普通默认字段按 mask 补全。
func TestApplyDefaultsNamedCompositeWithSig(t *testing.T) {
	res, err := CompileScene("adsig.gx", `package main
import scene "github.com/robertpanvip/gox-core/runtime/scene"
type Style struct {
	sig name string
	a string = "A"
	b string = "B"
	c string = "C"
	d string = "D"
	e string = "E"
	f string = "F"
}
func C(props Style) *scene.Instance { return nil }
func main() {
	_ = C(Style{name: "n", a: "1"})
}
`)
	if err != nil {
		t.Fatal(err)
	}
	assertValidGo(t, res)
	out := res.GoSource
	compact := stripWS(out)
	// sig 字段 name 不占 mask 位（bit0=a），显式 a 置位 1；name 仍内联 Signal.New。
	if !strings.Contains(compact, `name:Signal.New("n")`) {
		t.Errorf("sig 字段应内联 Signal.New, got:\n%s", out)
	}
	if !strings.Contains(compact, "genDStyle(p_Style{name:Signal.New(\"n\"),a:\"1\"},1)") {
		t.Errorf("具名字面量应按 mask 包 genD（sig 不占 mask 位）, got:\n%s", out)
	}
}
