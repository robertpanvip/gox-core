package frontast

import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/syntax"
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// GX 跨模块导出表对拍：外部 GX 包（ImportGX）的符号与复合字面量字段名严格按
// 被导入方 pub 导出表还原（不 upperFirst 猜测），与 syntax.CompileWithProject
// 产物字节一致。导出表用 syntax.ScanExports 从被导入方源码生成，贴近项目模式。
var gxImportsParityCases = []struct {
	name     string
	src      string
	depSrc   string // 被导入方 .gx 源码，经 ScanExports 生成导出表
	wantSubs []string
}{
	{
		"selector-strict",
		"package main\nimport \"example.com/proj/util\"\nfunc main() { _ = util.add(1) }\n",
		"package util\npub func add(a int) int { return a }\n",
		[]string{"util.Add(1)"},
	},
	{
		"composite-strict",
		"package main\nimport \"example.com/proj/util\"\nfunc main() { _ = util.box{value: 9} }\n",
		"package util\npub type box struct { pub value int }\n",
		[]string{"util.Box{Value: 9}"},
	},
	{
		"composite-multi-field",
		"package main\nimport \"example.com/proj/util\"\nfunc main() { _ = util.box{value: 9, label: \"x\"} }\n",
		"package util\npub type box struct { pub value int; pub label string }\n",
		[]string{"util.Box{Value: 9, Label: \"x\"}"},
	},
	{
		"hidden-field-kept",
		// 被导入方字段未 pub：导出表无该字段，书写方小写原样保留（compiler 不猜 upperFirst）。
		"package main\nimport \"example.com/proj/util\"\nfunc main() { _ = util.box{hidden: 9} }\n",
		"package util\npub type box struct { pub value int }\n",
		[]string{"util.Box{hidden: 9}"},
	},
	{
		"wrong-case-kept",
		"package main\nimport \"example.com/proj/util\"\nfunc main() { _ = util.box{VALUE: 9} }\n",
		"package util\npub type box struct { pub value int }\n",
		[]string{"util.Box{VALUE: 9}"},
	},
	{
		"alias-import",
		// 别名 u 指向 GX 包：包名/别名覆盖，导出表按路径命中。
		"package main\nimport u \"example.com/proj/util\"\nfunc main() { _ = u.box{value: 1}; _ = u.add(2) }\n",
		"package util\npub type box struct { pub value int }\npub func add(a int) int { return a }\n",
		[]string{"u.Box{Value: 1}", "u.Add(2)"},
	},
	{
		"nested-composite",
		// 嵌套复合字面量：外层 GX 包字段补大写，内层同包类型单独处理。
		"package main\nimport \"example.com/proj/util\"\nfunc main() { _ = util.box{value: util.inner{n: 1}} }\n",
		"package util\npub type box struct { pub value int }\npub type inner struct { pub n int }\n",
		[]string{"util.Box{Value: util.Inner{N: 1}}"},
	},
	{
		"selector-chain",
		"package main\nimport \"example.com/proj/util\"\nfunc main() { _ = util.defaultBox().value }\n",
		"package util\npub type box struct { pub value int }\npub func defaultBox() box { return box{} }\n",
		[]string{"util.DefaultBox().Value"},
	},
}

func gxImportsFor(depSrc string) map[string]syntaxapi.ImportInfo {
	return map[string]syntaxapi.ImportInfo{
		"example.com/proj/util": {
			Path:    "example.com/proj/util",
			Origin:  syntaxapi.ImportGX,
			Exports: syntax.ScanExports(depSrc),
		},
	}
}

func TestGXImportsRoundTrip(t *testing.T) {
	for _, c := range gxImportsParityCases {
		t.Run(c.name, func(t *testing.T) {
			if got := Print(Parse(c.src)); got != c.src {
				t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
		})
	}
}
