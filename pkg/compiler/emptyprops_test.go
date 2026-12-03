package compiler

import (
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

// 空 JSX 属性 <C/> 曾生成裸 C({}) —— 非法 Go，且 sig 零值/默认值全丢。
// 放宽 detectObjectLits 识别表达式起始位置的空 {} 后，应走完整补全流程。

// 全 sig 字段：空 props 补 Signal.New(默认值/零值)。
func TestEmptyPropsSigDefaults(t *testing.T) {
	res, err := CompileScene("ep1.gx", `package main
import gxscene "github.com/robertpanvip/gox-core/runtime/scene"
type CProps struct {
	sig title string = "hi"
	sig count int
}
func C(props CProps) *gxscene.Instance { return nil }
func main() {
	_ = <C/>
}
`)
	if err != nil {
		t.Fatal(err)
	}
	out := res.GoSource
	containsAll(t, out,
		`C(CProps{title:Signal.New("hi"),count:Signal.New(0),})`,
	)
	if strings.Contains(out, "C({})") || strings.Contains(out, ",{})") {
		t.Errorf("不应残留裸空字面量实参：\n%s", out)
	}
	assertParsesGo(t, out)
}

// 全普通默认字段：空 props → mask=0，由 applyDefaults 统一补默认值。
func TestEmptyPropsPlainDefaults(t *testing.T) {
	res, err := CompileScene("ep2.gx", `package main
import gxscene "github.com/robertpanvip/gox-core/runtime/scene"
type CProps struct {
	width string = "200"
	label string = "x"
}
func C(props CProps) *gxscene.Instance { return nil }
func main() {
	_ = <C/>
}
`)
	if err != nil {
		t.Fatal(err)
	}
	out := res.GoSource
	containsAll(t, out,
		`C(gxApplyDefaultsCProps(CProps{},0))`,
		`func gxApplyDefaultsCProps(a CProps, assigned uint64) CProps`,
		`a.width = "200"`,
		`a.label = "x"`,
	)
	if strings.Contains(out, "C({})") {
		t.Errorf("不应残留裸空字面量实参：\n%s", out)
	}
	assertParsesGo(t, out)
}

// 混合：sig 字段内联 Signal.New，普通默认字段走 applyDefaults。
func TestEmptyPropsMixed(t *testing.T) {
	res, err := CompileScene("ep3.gx", `package main
import gxscene "github.com/robertpanvip/gox-core/runtime/scene"
type CProps struct {
	sig title string = "hi"
	width string = "200"
}
func C(props CProps) *gxscene.Instance { return nil }
func main() {
	_ = <C/>
}
`)
	if err != nil {
		t.Fatal(err)
	}
	out := res.GoSource
	containsAll(t, out,
		`C(gxApplyDefaultsCProps(CProps{title:Signal.New("hi"),},0))`,
		`a.width = "200"`,
	)
	// sig 字段不进 applyDefaults、不占 mask 位。
	if strings.Contains(out, `a.title`) {
		t.Errorf("sig 字段不应出现在 applyDefaults 里：\n%s", out)
	}
	assertParsesGo(t, out)
}

// 放宽空 {} 识别不得误伤合法空字面量：T{}、map[K]V{}、gxscene.Props{}、
// &T{}、[]T{} 都必须原样保留类型名。
func TestEmptyObjectLitNoMishit(t *testing.T) {
	src := `package main
import gxscene "github.com/robertpanvip/gox-core/runtime/scene"
type T struct { A int }
func useT(t T) {}
func useMap(m map[string]int) {}
func useProps(p gxscene.Props) {}
func main() {
	useT(T{})
	useMap(map[string]int{})
	useProps(gxscene.Props{})
	_ = &T{}
	_ = []T{}
}
`
	res, err := CompileScene("mishit.gx", src)
	if err != nil {
		t.Fatal(err)
	}
	out := res.GoSource
	// 合法空字面量原样保留；不得被降级成匿名 struct 或裸 {}。
	containsAll(t, out,
		`useT(T{})`,
		`useMap(map[string]int{})`,
		`useProps(gxscene.Props{})`,
		`&T{}`,
		`[]T{}`,
	)
	for _, bad := range []string{`useT(struct{}{})`, `useT({})`, `useMap({})`, `useProps({})`} {
		if strings.Contains(out, bad) {
			t.Errorf("合法空字面量被误伤为 %q：\n%s", bad, out)
		}
	}
	assertParsesGo(t, out)
}

func assertParsesGo(t *testing.T, src string) {
	t.Helper()
	if _, err := parser.ParseFile(token.NewFileSet(), "out.go", src, 0); err != nil {
		t.Errorf("产物非合法 Go: %v\n%s", err, src)
	}
}
