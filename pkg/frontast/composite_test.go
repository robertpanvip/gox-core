package frontast

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// 复合字段提升字节对拍（对应 compiler.transformCompositeFields 的 Go 来源档）：
// `pkg.Type{field: v}` 的顶层字段名首字母大写（value→Value、url→Url，全大写 URL 原样）。
// external pass 只处理 selector 右侧，这里补复合字面量字段名。只识别 import 包名的
// selector 复合字面量，本包类型/map/匿名结构不碰。
// 已知边界：import (...) 块（parser 只支持单行 import）、外部 GX 模块按导出表还原、
// 泛型实例化 Type[T]{...}。
var compositeFieldCases = []struct {
	name string
	src  string
}{
	{"json", "package main\nimport \"encoding/json\"\nfunc f() { _ = json.RawMessage{value: 1} }\n"},
	{"http", "package main\nimport \"net/http\"\nfunc f() { _ = http.Client{timeout: 1, transport: nil} }\n"},
	{"scene", "package main\nimport scene \"github.com/robertpanvip/gox-core/runtime/scene\"\nfunc f() { _ = scene.Props{width: \"1\"} }\n"},
	{"uppercase", "package main\nimport \"x/y\"\nfunc f() { _ = y.Box{url: \"a\", URL: \"b\"} }\n"},
	{"nested", "package main\nimport \"x/y\"\nfunc f() { _ = y.Box{inner: y.Inner{x: 1}, width: 2} }\n"},
	{"no-import", "package main\ntype Box struct{ value int }\nfunc f() { _ = Box{value: 1} }\n"},
	{"selector-expr", "package main\nimport \"x/y\"\nfunc f() { _ = y.Box{value: 1}; z := y.Z; _ = z }\n"},
	{"alias", "package main\nimport e \"encoding/json\"\nfunc f() { _ = e.RawMessage{value: 1} }\n"},
	{"value-selector", "package main\nimport \"x/y\"\nfunc f() { _ = y.Box{value: z.q, other: 2} }\n"},
	{"map-lit", "package main\nimport \"x/y\"\nfunc f() { m := map[string]int{\"a\": 1}; _ = m; _ = y.Box{value: 1} }\n"},
	{"func-arg", "package main\nimport \"x/y\"\nfunc g(b y.Box) {}\nfunc f() { g(y.Box{value: 1}) }\n"},
	{"nested-value", "package main\nimport \"x/y\"\nfunc f() { _ = y.Box{a: y.Inner{x: 1, y: 2}, b: 3} }\n"},
	{"two-level", "package main\nimport \"x/y\"\nfunc f() { _ = y.A{x: y.B{y: y.C{z: 1}}} }\n"},
	{"all-caps", "package main\nimport \"x/y\"\nfunc f() { _ = y.Box{URL: \"a\", ID: 1, value: 2} }\n"},
	{"blank-field", "package main\nimport \"x/y\"\nfunc f() { _ = y.Box{value: 1, } }\n"},
	{"no-fields", "package main\nimport \"x/y\"\nfunc f() { _ = y.Box{} }\n"},
}

func TestCompositeFieldRoundTrip(t *testing.T) {
	for _, c := range compositeFieldCases {
		t.Run(c.name, func(t *testing.T) {
			if got := Print(Parse(c.src)); got != c.src {
				t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
		})
	}
}

func TestCompositeFieldLowerParity(t *testing.T) {
	for _, c := range compositeFieldCases {
		t.Run(c.name, func(t *testing.T) {
			res, err := compiler.Compile(c.name+".gx", c.src)
			if err != nil {
				t.Fatalf("compiler.Compile 失败: %v", err)
			}
			got := Print(Lower(Parse(c.src)))
			if got != res.GoSource {
				t.Errorf("字节对拍不一致\n got=%q\nwant=%q", got, res.GoSource)
			}
		})
	}
}

// TestCompositeFieldPromotes 断言字段名提升、本包类型不碰。
func TestCompositeFieldPromotes(t *testing.T) {
	src := "package main\nimport \"net/http\"\nfunc f() { _ = http.Client{timeout: 1} }\n"
	out := Print(Lower(Parse(src)))
	if !strings.Contains(out, "{Timeout: 1}") {
		t.Errorf("期望字段名提升为 Timeout，实际: %q", out)
	}
	src2 := "package main\ntype Box struct{ value int }\nfunc f() { _ = Box{value: 1} }\n"
	out2 := Print(Lower(Parse(src2)))
	if !strings.Contains(out2, "{value: 1}") {
		t.Errorf("本包类型字段名不应提升，实际: %q", out2)
	}
}
