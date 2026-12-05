package typecheck

import (
	"runtime"
	"strings"
	"testing"
)

func stdLookup(t *testing.T) Lookup {
	t.Helper()
	gr := runtime.GOROOT()
	if gr == "" || !dirExists(gr+"/src/strings") {
		t.Skip("无 GOROOT/src/strings")
	}
	return DiskLookup(gr+"/src", runtime.GOOS, runtime.GOARCH)
}

func names(cs []Candidate) string {
	out := make([]string, 0, len(cs))
	for _, c := range cs {
		out = append(out, c.Name+":"+c.Kind)
	}
	return strings.Join(out, ",")
}

func TestCompletePackageQualifier(t *testing.T) {
	imp := NewImporter(stdLookup(t))
	src := "package main\n\nimport \"strings\"\n\nfunc f() {\n\tstrings.\n}\n"
	off := strings.Index(src, "strings.") + len("strings.")
	cs := imp.Complete(src, off)
	if !strings.Contains(names(cs), "NewReplacer") {
		t.Fatalf("strings. 应含 NewReplacer, got %s", names(cs))
	}
}

func TestCompleteMethodOnVar(t *testing.T) {
	imp := NewImporter(stdLookup(t))
	src := "package main\n\nimport \"strings\"\n\nfunc f() {\n\tb := strings.NewReplacer()\n\tb.\n\t_ = b\n}\n"
	off := strings.Index(src, "\n\tb.") + len("\n\tb.")
	cs := imp.Complete(src, off)
	n := names(cs)
	if !strings.Contains(n, "Replace") {
		t.Fatalf("b.(Replacer) 应含 Replace, got %s", n)
	}
	if !strings.Contains(n, ":method") {
		t.Fatalf("Replace 应为 method, got %s", n)
	}
}

func TestCompleteNotAfterDot(t *testing.T) {
	imp := NewImporter(stdLookup(t))
	cs := imp.Complete("package main\n\nfunc f() { x := 1 }\n", 20)
	if cs != nil {
		t.Fatalf("非点号上下文应返回 nil: %v", cs)
	}
}

// TestCompleteExcludesUnexportedForeign 跨包场景（b 是 *strings.Replacer）不得
// 出现其它包的未导出字段/方法（once/r/oldnew/build 这类内部实现）。
func TestCompleteExcludesUnexportedForeign(t *testing.T) {
	imp := NewImporter(stdLookup(t))
	src := "package main\n\nimport \"strings\"\n\nfunc f() {\n\tb := strings.NewReplacer()\n\tb.\n\t_ = b\n}\n"
	off := strings.Index(src, "\n\tb.") + len("\n\tb.")
	for _, c := range imp.Complete(src, off) {
		first := c.Name[0]
		if !(first >= 'A' && first <= 'Z') {
			t.Fatalf("跨包补全泄漏未导出成员: %s (%s)", c.Name, c.Kind)
		}
	}
}

// TestCompleteDotFollowedByIdentifier 点号后紧跟已有代码（真实编辑场景：用户在
// `fmt.Println(...)` 的点号后触发补全）。占位符与后文拼接后是 GxCompleteX_Println，
// 此前用等值匹配导致永远失配、返回 0 候选——回归钉死。
func TestCompleteDotFollowedByIdentifier(t *testing.T) {
	imp := NewImporter(stdLookup(t))
	src := "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"hi\")\n}\n"
	off := strings.Index(src, "fmt.") + len("fmt.")
	cs := imp.Complete(src, off)
	if !strings.Contains(names(cs), "Println") {
		t.Fatalf("fmt. 点号后跟 Println 时应含 Println, got %s", names(cs))
	}
}

// TestCompleteTypedPrefix 点号后已敲部分前缀（`fmt.Pr`），同样必须出候选。
func TestCompleteTypedPrefix(t *testing.T) {
	imp := NewImporter(stdLookup(t))
	src := "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"hi\")\n}\n"
	off := strings.Index(src, "fmt.Pr") + len("fmt.Pr")
	cs := imp.Complete(src, off)
	if !strings.Contains(names(cs), "Println") {
		t.Fatalf("fmt.Pr 应含 Println, got %s", names(cs))
	}
}

// TestCompleteEnumMembers GX enum 转译产物（具名类型+同类型常量组）在类型名
// receiver 的点号补全必须列出常量成员——此前只走方法集，`color.` 只能补出
// String()，看不到 red/green/blue（用户报「提示列表是 string」）。
// 候选名剥类型前缀换回 GX 成员拼写（ColorRed -> red）：直接露出 ColorBlue
// 会让用户敲出 color.ColorBlue 这类编译不过的引用（用户踩过）。
func TestCompleteEnumMembers(t *testing.T) {
	imp := NewImporter(stdLookup(t))
	src := "package main\n\ntype Color int\n\nconst (\n\tColorRed Color = iota\n\tColorGreen\n\tColorBlue\n)\n\nfunc (x Color) String() string { return \"\" }\n\nfunc main() {\n\t_ = Color.GxCompleteX_\n}\n"
	off := strings.Index(src, "Color.Gx") + len("Color.")
	cs := imp.Complete(src, off)
	got := names(cs)
	for _, want := range []string{"red", "green", "blue"} {
		if !strings.Contains(got, want) {
			t.Fatalf("枚举成员补全应含 %s, got %s", want, got)
		}
	}
	for _, absent := range []string{"ColorRed", "ColorGreen", "ColorBlue"} {
		if strings.Contains(got, absent) {
			t.Fatalf("补全不应露出 Go 原始常量名 %s（用户会敲出 color.%s 编译不过）, got %s", absent, absent, got)
		}
	}
	if !strings.Contains(got, "String") {
		t.Fatalf("方法集成员 String 不应丢失, got %s", got)
	}
}
