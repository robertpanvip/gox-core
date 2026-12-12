package frontast

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// 字节对拍用例：runtime import 统一归一化（对应 compiler.ReconcileImports）。
// 各降级 pass 分散注入 import，本 pass 在管线末尾统一按 deps 顺序重建、去除多余空行、
// 复用源码已有别名。此前 enum×sig / template×sig / jsx×sig / collections×sig 因
// 「注入空白 + 顺序逆排」不对拍，这些组合覆盖后全部字节一致。
var importReconcileCases = []struct {
	name string
	src  string
}{
	{"enum-sig", "package main\n\npub enum color { red, green }\nsig count = 1\nfunc main() {\n    _ = color.red\n    _ = count\n}\n"},
	{"tpl-sig", "package main\n\nsig name = \"x\"\nfunc f() string {\n    return `hi ${name}`\n}\n"},
	{"jsx-sig", "package main\n\nsig count = 1\nfunc View() string {\n    return <div>{count}</div>\n}\n"},
	{"coll-sig", "package main\n\nsig xs = []int{1,2,3}\nfunc f() int {\n    return xs.len()\n}\n"},
	{"enum-tpl-sig", "package main\n\npub enum color { red }\nsig n = 1\nfunc f() string {\n    _ = color.red\n    return `v ${n}`\n}\n"},
	{"src-import-sig", "package main\n\nimport \"os\"\n\nsig count = 1\nfunc main() {\n    _ = os.Args\n    _ = count\n}\n"},
	{"src-import-block-tpl", "package main\n\nimport (\n    \"os\"\n)\n\nsig name = \"x\"\nfunc f() string {\n    _ = os.Args\n    return `a ${name}`\n}\n"},
	{"alias-coll", "package main\n\nimport L \"github.com/robertpanvip/gox-core/runtime/list\"\nfunc f() int {\n    xs := []int{1,2,3}\n    return xs.len()\n}\n"},
	{"src-multi-imports-sig", "package main\n\nimport \"os\"\nimport \"fmt\"\n\nsig n = 1\nfunc f() int { _ = os.Args; return n }\n"},
	{"src-import-comment-sig", "package main\n\n// 依赖\nimport \"os\" // inline\n\nsig n = 1\nfunc f() int { _ = os.Args; return n }\n"},
	{"no-import-sig-only", "package main\n\nsig n = 1\nfunc f() int { return n }\n"},
	{"tpl-only", "package main\n\nfunc f() string { return `a ${1}` }\n"},
}

func TestImportReconcileRoundTrip(t *testing.T) {
	for _, c := range importReconcileCases {
		t.Run(c.name, func(t *testing.T) {
			if got := Print(Parse(c.src)); got != c.src {
				t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
		})
	}
}

func TestImportReconcileLowerParity(t *testing.T) {
	for _, c := range importReconcileCases {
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

// TestImportReconcileOrder 断言生成 import 按 compiler deps 顺序排列、彼此无空行。
func TestImportReconcileOrder(t *testing.T) {
	src := "package main\n\npub enum color { red }\nsig n = 1\nfunc f() string {\n    _ = color.red\n    return `v ${n}`\n}\n"
	out := Print(Lower(Parse(src)))
	want := "package main\n\nimport Signal \"github.com/robertpanvip/gox-core/runtime/signal\"\nimport \"strconv\"\nimport \"fmt\"\n\n"
	if !strings.HasPrefix(out, want) {
		t.Errorf("import 顺序/空行不符\n got=%q\nwant prefix=%q", out, want)
	}
}

// TestImportReconcileAlias 断言源码已有别名时被复用，生成引用随之改名（不重复注入）。
func TestImportReconcileAlias(t *testing.T) {
	src := "package main\n\nimport L \"github.com/robertpanvip/gox-core/runtime/list\"\nfunc f() int {\n    xs := []int{1,2,3}\n    return xs.len()\n}\n"
	out := Print(Lower(Parse(src)))
	if strings.Count(out, "github.com/robertpanvip/gox-core/runtime/list") != 1 {
		t.Errorf("list import 被重复注入: %q", out)
	}
	if !strings.Contains(out, "xs := L.List[int]{1,2,3}") {
		t.Errorf("生成引用未随别名改名: %q", out)
	}
}
