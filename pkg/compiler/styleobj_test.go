package compiler

import (
	"strings"
	"testing"
)

// compileStyleJSX 编译一个含 style={{...}} 的最小 GX 片段，返回产物与诊断。
func compileStyleJSX(t *testing.T, styleExpr string) *Result {
	t.Helper()
	src := "package main\n" +
		"import gxscene \"github.com/robertpanvip/gox-core/runtime/scene\"\n" +
		"func main() {\n" +
		"    idx := 0\n" +
		"    lineGutterColor := func(i int) string { return \"#fff\" }\n" +
		"    _ = <div " + styleExpr + ">x</div>\n" +
		"}\n"
	res, err := CompileScene("style.gx", src)
	if err != nil {
		t.Fatalf("编译失败: %v\n源码:\n%s", err, src)
	}
	return res
}

func assertNoDiag(t *testing.T, res *Result) {
	t.Helper()
	if res.InvalidGo {
		t.Fatalf("产物被抑制（InvalidGo）")
	}
	if ds := res.Analysis.Diagnostics(); len(ds) > 0 {
		t.Fatalf("不应有诊断，得到: %v", ds)
	}
	if err := res.Validate(); err != nil {
		t.Fatalf("产物不是合法 Go: %v\n%s", err, res.GoSource)
	}
}

func TestStyleObjCamelKeysAndValues(t *testing.T) {
	res := compileStyleJSX(t, `style={{background: lineGutterColor(idx), color: "#858585", width: 42, fontSize: 12, textAlign: "right", padding: 4}}`)
	assertNoDiag(t, res)
	for _, want := range []string{
		`Background:lineGutterColor(idx)`,
		`Color:"#858585"`,
		`Width:"42"`,
		`FontSize:"12"`,
		`TextAlign:"right"`,
		`Padding:"4"`,
		"gxscene.Style{",
	} {
		if !strings.Contains(res.GoSource, want) {
			t.Errorf("产物缺少 %q\n%s", want, res.GoSource)
		}
	}
	// 旧 map 形态的 kebab 字符串 key 不应再出现。
	for _, bad := range []string{`"font-size"`, `"text-align"`, `"background":`} {
		if strings.Contains(res.GoSource, bad) {
			t.Errorf("产物残留 map 形态 %q\n%s", bad, res.GoSource)
		}
	}
}

func TestStyleObjPseudoNested(t *testing.T) {
	// 伪状态用单词 key（hover），值对象递归成 Hover: &gxscene.Style{...}。
	res := compileStyleJSX(t, `style={{hover: {bg: "#eee", fontSize: 14}, bg: "#fff"}}`)
	assertNoDiag(t, res)
	for _, want := range []string{
		`Hover:&gxscene.Style{`,
		`Bg:"#eee"`,
		`FontSize:"14"`,
		`Bg:"#fff"`,
	} {
		if !strings.Contains(res.GoSource, want) {
			t.Errorf("产物缺少 %q\n%s", want, res.GoSource)
		}
	}
}

func TestStyleObjSelectionPseudoElement(t *testing.T) {
	// selection 是伪元素子表（::selection），单词 key 映射到 Selection 字段，
	// 与 hover 伪状态一样递归成 &gxscene.Style{...}，但协议键走双冒号。
	res := compileStyleJSX(t, `style={{selection: {bg: "#b4d5fe", color: "#fff"}, bg: "#fff"}}`)
	assertNoDiag(t, res)
	for _, want := range []string{
		`Selection:&gxscene.Style{`,
		`Bg:"#b4d5fe"`,
		`Color:"#fff"`,
		`Bg:"#fff"`,
	} {
		if !strings.Contains(res.GoSource, want) {
			t.Errorf("产物缺少 %q\n%s", want, res.GoSource)
		}
	}
}

func TestStyleObjEmpty(t *testing.T) {
	res := compileStyleJSX(t, `style={{}}`)
	assertNoDiag(t, res)
	if !strings.Contains(res.GoSource, "gxscene.Style{}") {
		t.Errorf("空对象应生成 gxscene.Style{}\n%s", res.GoSource)
	}
}

func TestStyleObjJSONCompatible(t *testing.T) {
	// 带引号 key 的 JSON 写法同样映射到强类型 struct 字段；伪状态用单词 key。
	res := compileStyleJSX(t, `style={{"bg":"#fff","hover":{"bg":"#eee"}}}`)
	assertNoDiag(t, res)
	for _, want := range []string{`Bg:"#fff"`, `Hover:&gxscene.Style{`, `Bg:"#eee"`} {
		if !strings.Contains(res.GoSource, want) {
			t.Errorf("JSON 写法应映射到字段 %q:\n%s", want, res.GoSource)
		}
	}
}

func TestStyleObjAmpPrefixRejected(t *testing.T) {
	// 第三种写法：源码只认单词 key，写 "&:hover" 报 style-unknown-prop，不做前缀转译。
	src := "package main\nfunc main() {\n _ = <div style={{\"&:hover\":{\"bg\":\"#eee\"}}}>x</div>\n}\n"
	res, err := CompileScene("style.gx", src)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, d := range res.Analysis.Diagnostics() {
		if d.Code == "style-unknown-prop" {
			found = true
		}
	}
	if !found {
		t.Errorf("源码写 & 前缀应报 style-unknown-prop，得到 %v", res.Analysis.Diagnostics())
	}
}

func TestStyleKeyCamelToKebab(t *testing.T) {
	cases := map[string]string{
		"fontSize":     "font-size",
		"textAlign":    "text-align",
		"borderRadius": "border-radius",
		"background":   "background",
		"bg":           "bg",
		"color":        "color",
		"font-size":    "font-size",
		"lineHeight":   "line-height",
		"zIndex":       "z-index",
	}
	for in, want := range cases {
		if got := styleKeyCamelToKebab(in); got != want {
			t.Errorf("styleKeyCamelToKebab(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStyleObjBorderEdgesAndCorners(t *testing.T) {
	// 12 个新样式：8 个单边边框 + 4 个四角圆角，camel key → Pascal 字段。
	res := compileStyleJSX(t, `style={{
		borderColor: "#123",
		borderTopWidth: 1, borderRightWidth: 2, borderBottomWidth: 0.5, borderLeftWidth: 3,
		borderTopColor: "#f00", borderRightColor: "#0f0", borderBottomColor: "#ccc", borderLeftColor: "#00f",
		borderTopLeftRadius: 4, borderTopRightRadius: 8,
		borderBottomLeftRadius: 12, borderBottomRightRadius: 16,
	}}`)
	assertNoDiag(t, res)
	for _, want := range []string{
		`BorderColor:"#123"`,
		`BorderTopWidth:"1"`, `BorderRightWidth:"2"`, `BorderBottomWidth:"0.5"`, `BorderLeftWidth:"3"`,
		`BorderTopColor:"#f00"`, `BorderRightColor:"#0f0"`, `BorderBottomColor:"#ccc"`, `BorderLeftColor:"#00f"`,
		`BorderTopLeftRadius:"4"`, `BorderTopRightRadius:"8"`,
		`BorderBottomLeftRadius:"12"`, `BorderBottomRightRadius:"16"`,
	} {
		if !strings.Contains(res.GoSource, want) {
			t.Errorf("产物缺少 %q\n%s", want, res.GoSource)
		}
	}
}

func TestStyleObjUnknownProp(t *testing.T) {
	// 未知属性应报诊断，不静默生成非法字段。
	src := "package main\nfunc main() {\n _ = <div style={{ colr: \"red\" }}>x</div>\n}\n"
	res, err := CompileScene("style.gx", src)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, d := range res.Analysis.Diagnostics() {
		if d.Code == "style-unknown-prop" {
			found = true
		}
	}
	if !found {
		t.Errorf("未知属性应报 style-unknown-prop，得到 %v", res.Analysis.Diagnostics())
	}
}

func TestStyleObjClassStillRejected(t *testing.T) {
	// class 的对象字面量仍应报错（style 才支持对象字面量）。
	src := "package main\nfunc main() {\n _ = <div class={{ active: true }}>x</div>\n}\n"
	res, err := CompileScene("class.gx", src)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, d := range res.Analysis.Diagnostics() {
		if d.Code == "attr-unsupported" && strings.Contains(d.Message, "class") {
			found = true
		}
	}
	if !found {
		t.Errorf("class 对象字面量应报 attr-unsupported，得到 %v", res.Analysis.Diagnostics())
	}
}

// TestStyleObjPaddingMarginBackgroundKeys 守护此前 Style 已有字段、三端已支持、
// 但编译器 stylePropFields 漏映射的 12 个 key。缺映射会触发 style-unknown-prop
// 诊断并让整块 style 退化为匿名 struct（样式静默失效）。
func TestStyleObjPaddingMarginBackgroundKeys(t *testing.T) {
	res := compileStyleJSX(t, `style={{
		paddingLeft: 1, paddingRight: 2, paddingTop: 3, paddingBottom: 4,
		paddingHorizontal: 5, paddingVertical: 6,
		marginHorizontal: 7, marginVertical: 8,
		backgroundImage: "url(x.png)", backgroundSize: "cover",
		backgroundPosition: "center", backgroundRepeat: "no-repeat",
	}}`)
	assertNoDiag(t, res)
	for _, want := range []string{
		`PaddingLeft:"1"`, `PaddingRight:"2"`, `PaddingTop:"3"`, `PaddingBottom:"4"`,
		`PaddingHorizontal:"5"`, `PaddingVertical:"6"`,
		`MarginHorizontal:"7"`, `MarginVertical:"8"`,
		`BackgroundImage:"url(x.png)"`, `BackgroundSize:"cover"`,
		`BackgroundPosition:"center"`, `BackgroundRepeat:"no-repeat"`,
	} {
		if !strings.Contains(res.GoSource, want) {
			t.Errorf("产物缺少 %q\n%s", want, res.GoSource)
		}
	}
}

// TestStyleObjFlexWeightDecorationKeys 守护三组「后端支持但 GX 侧曾缺」的字段映射：
// flex/flex-basis 布局简写、font-weight（weight 别名）、text-decoration(-line) 删除线。
func TestStyleObjFlexWeightDecorationKeys(t *testing.T) {
	res := compileStyleJSX(t, `style={{
		flex: 1, flexBasis: 100, fontWeight: 700,
		textDecoration: "line-through", textDecorationLine: "underline",
	}}`)
	assertNoDiag(t, res)
	for _, want := range []string{
		`Flex:"1"`, `FlexBasis:"100"`, `Weight:"700"`,
		`TextDecoration:"line-through"`, `TextDecorationLine:"underline"`,
	} {
		if !strings.Contains(res.GoSource, want) {
			t.Errorf("产物缺少 %q\n%s", want, res.GoSource)
		}
	}
}
