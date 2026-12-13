package compiler

import (
	"strings"
	"testing"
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

// TestDotImportTree 锁定点导入 `import . "path"` 必须建成单一 NImport 节点：
// 含 NIdent(".") 别名叶与 NLit 路径叶。此前 `.` 是 Operator，被兜底成独立
// punct 叶、路径另起 NImport，导致 facade 无法从单节点取到别名+路径。
func TestDotImportTree(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"single", "package app\nimport . \"mod.com/foo\"\n"},
		{"grouped", "package app\nimport (\n  . \"mod.com/foo\"\n  myfoo \"mod.com/bar\"\n)\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Print(Parse(c.src)); got != c.src {
				t.Fatalf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
			root := Parse(c.src)
			var dotEntries int
			walk(root, func(n *Node) bool {
				if n.Kind != NImport {
					return true
				}
				var hasDot, hasPath bool
				for _, ch := range n.Children {
					if ch.Kind == NIdent && ch.Name == "." {
						hasDot = true
					}
					if ch.Kind == NLit && strings.HasPrefix(ch.Text(), "\"") {
						hasPath = true
					}
				}
				if hasDot && hasPath {
					dotEntries++
				}
				return true
			})
			if dotEntries != 1 {
				t.Fatalf("点导入应建成 1 个含别名+路径的 NImport，得到 %d", dotEntries)
			}
		})
	}
}
