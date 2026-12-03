package icon

import (
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/runtime/canvas"
)

func TestLookupBuiltinAndAlias(t *testing.T) {
	if _, ok := Lookup("house"); !ok {
		t.Fatal("house 应存在")
	}
	svg, ok := Lookup("home")
	if !ok {
		t.Fatal("home 别名应解析到 house")
	}
	if !strings.Contains(svg, "<svg") {
		t.Fatal("内置图标应为 SVG 文本")
	}
	if _, ok := Lookup("nonexistent-icon"); ok {
		t.Fatal("未知图标不应命中")
	}
}

func TestNamesSortedUnique(t *testing.T) {
	names := Names()
	if len(names) < 20 {
		t.Fatalf("内置图标过少: %d", len(names))
	}
	for i := 1; i < len(names); i++ {
		if names[i] <= names[i-1] {
			t.Fatalf("Names 未排序去重: %q %q", names[i-1], names[i])
		}
	}
}

func TestParseBuiltinIconWithColor(t *testing.T) {
	ops, err := IconOps("plus", "", ParseOptions{Size: 24, Color: "#0a84ff", StrokeWidth: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(ops) == 0 {
		t.Fatal("plus 应产出绘制指令")
	}
	// currentColor 应被替换为注入色。
	found := false
	for _, op := range ops {
		if op.Stroke == "#0a84ff" {
			found = true
		}
	}
	if !found {
		t.Fatalf("currentColor 未替换为注入色: %+v", ops)
	}
}

func TestFileTypeIcons(t *testing.T) {
	// 常见文件类型图标都应能解析成真实绘制指令（SVG 路径合法）。
	names := []string{
		"file-java", "file-md", "file-go", "file-gx", "file-py", "file-js", "file-ts",
		"file-json", "file-html", "file-css", "file-rust", "file-c", "file-shell",
		"file-sh", "file-img", "file-zip", "file-pdf", "file-txt", "file-xml",
		"file-csv", "file-db", "file-folder", "file-vue", "file-php", "file-ruby",
		"file-swift", "file-kt", "file-doc", "file-xls", "file-ppt", "file-audio",
		"file-video", "file-font", "file-binary", "file-yml", "file-git", "file-book",
		"file-design",
	}
	for _, name := range names {
		ops, err := IconOps(name, "", ParseOptions{Size: 16, Color: "#0a84ff", StrokeWidth: 1.6})
		if err != nil {
			t.Errorf("%s 解析失败: %v", name, err)
			continue
		}
		// 彩色卡片图标产出卡片+符号两条指令；官方剪影（simple-icons 单 path）
		// 只产出一条。两者都合法，故只要能解析出绘制指令即可。
		if len(ops) < 1 {
			t.Errorf("%s 应至少产出一条绘制指令，got %d", name, len(ops))
		}
	}
}

func TestFileExtensionAliases(t *testing.T) {
	cases := map[string]string{
		".java": "file-java", ".md": "file-md", ".go": "file-go", ".gx": "file-gx", ".py": "file-py",
		".js": "file-js", ".ts": "file-ts", ".json": "file-json", ".html": "file-html",
		".css": "file-css", ".rs": "file-rust", ".pdf": "file-pdf", ".png": "file-img",
		".zip": "file-zip", ".csv": "file-csv", ".db": "file-db",
		".vue": "file-vue", ".docx": "file-doc", ".mp3": "file-audio", ".mp4": "file-video",
		".yaml": "file-yml", ".gitignore": "file-git", ".fig": "file-design",
	}
	for ext, want := range cases {
		svg, ok := Lookup(ext)
		if !ok {
			t.Errorf("%s 别名应命中", ext)
			continue
		}
		canonical, _ := Lookup(want)
		if svg != canonical {
			t.Errorf("%s 应解析到 %s 的 SVG", ext, want)
		}
	}
}

func TestParseViewBoxScale(t *testing.T) {
	// 12x12 viewBox 的内容放大到 24：坐标应翻倍。
	svg := `<svg viewBox="0 0 12 12"><path d="M1 1 L10 10" fill="none" stroke="currentColor" stroke-width="1"/></svg>`
	ops, err := Parse(svg, ParseOptions{Size: 24, Color: "#fff"})
	if err != nil {
		t.Fatal(err)
	}
	if len(ops) != 1 {
		t.Fatalf("期望 1 条 path，got %d", len(ops))
	}
	if !strings.HasPrefix(ops[0].D, "M2 2") {
		t.Fatalf("viewBox 缩放错误（1,1 应→2,2）: %q", ops[0].D)
	}
	if !strings.Contains(ops[0].D, "L20 20") {
		t.Fatalf("viewBox 缩放终点错误（10,10 应→20,20）: %q", ops[0].D)
	}
}

func TestParseAllShapes(t *testing.T) {
	svg := `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor">` +
		`<path d="M2 2 L6 2"/>` +
		`<circle cx="12" cy="12" r="5"/>` +
		`<rect x="16" y="2" width="6" height="6" rx="1"/>` +
		`<line x1="2" y1="20" x2="8" y2="20"/>` +
		`<polygon points="12,16 16,22 8,22"/>` +
		`</svg>`
	ops, err := Parse(svg, ParseOptions{Size: 24, Color: "#fff"})
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[canvas.OpKind]int{}
	for _, op := range ops {
		kinds[op.Kind]++
	}
	if kinds[canvas.OpPath] < 2 || kinds[canvas.OpCircle] != 1 ||
		kinds[canvas.OpRect] != 1 || kinds[canvas.OpLine] != 1 {
		t.Fatalf("图元覆盖不全: %+v (ops=%+v)", kinds, ops)
	}
}

func TestParseDataURI(t *testing.T) {
	// data:image/svg+xml,<url-encoded>
	svg := `<svg viewBox="0 0 24 24"><path d="M2 2 L22 22" fill="none" stroke="currentColor"/></svg>`
	uri := "data:image/svg+xml," + urlEncode(svg)
	got, err := Resolve("", uri)
	if err != nil {
		t.Fatal(err)
	}
	if got != svg {
		t.Fatalf("data URI 解码不符: %q", got)
	}
}

func TestParseRawSVG(t *testing.T) {
	svg := `<svg viewBox="0 0 24 24"><circle cx="12" cy="12" r="8" fill="currentColor"/></svg>`
	got, err := Resolve("", svg)
	if err != nil {
		t.Fatal(err)
	}
	if got != svg {
		t.Fatal("原始 SVG 应原样返回")
	}
	ops, err := Parse(got, ParseOptions{Size: 30, Color: "#f00"})
	if err != nil || len(ops) != 1 {
		t.Fatalf("解析失败: %v ops=%+v", err, ops)
	}
	// r=8, size=30 → scale=30/24=1.25 → r=10
	if ops[0].R < 9.9 || ops[0].R > 10.1 {
		t.Fatalf("circle 半径缩放错误: %f", ops[0].R)
	}
}

// 简单 URL 编码（仅处理 < > # " 空格等 SVG 常见字符）。
func urlEncode(s string) string {
	r := strings.NewReplacer("%", "%25", "<", "%3C", ">", "%3E", "#", "%23", `"`, "%22", " ", "%20", "\n", "%0A")
	return r.Replace(s)
}
