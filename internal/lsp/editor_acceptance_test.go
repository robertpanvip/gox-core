package lsp

// 编辑器侧自动化验收套件：把用户日常在 IDE 里感知到的三件事固化成回归测试，
// 避免每次改完都要人工在 WebStorm 里敲一遍：
//   1. 补全：fmt. / fmt.P / fmt.p 都要给出 Println；
//   2. 诊断：规范写法零误报，未闭合字面量只给精确词法诊断；
//   3. 协议：initialize 能力必须是 lsp4j / JetBrains 可反序列化的规范形状。
// 用例来源：docs/language-spec.md（书写约定、§4 外部 Go 符号、§6 模板字符串、
// §2 enum、§14 错误传播）与 docs/STYLE.md。

import (
	"encoding/json"
	"io"
	"runtime"
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/internal/buildcheck"
	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// TestEditorAcceptance_Completion 点号补全的三种真实编辑中间态。
// 依赖本机 GOROOT 源码（桌面 LSP 天然可用），无 GOROOT 的环境跳过。
func TestEditorAcceptance_Completion(t *testing.T) {
	if runtime.GOROOT() == "" {
		t.Skip("无 GOROOT")
	}
	cases := []struct {
		name string
		line string
		col  int
	}{
		{"dot-then-empty", "\tfmt.", 5},
		{"dot-then-upper-prefix", "\tfmt.P", 6},
		{"dot-then-lower-prefix", "\tfmt.p", 6},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			items := typedCompletionScenario(t, tc.line, tc.col)
			if !hasLabel(items, "Println") {
				t.Fatalf("%q 应含 Println，实际 %d 个候选", tc.line, len(items))
			}
		})
	}
}

// TestEditorAcceptance_LowercaseExternalSymbols 规范「书写约定」：
// 外部 Go 包的小写写法机械 upperFirst 还原，大小写两种写法都合法。
func TestEditorAcceptance_LowercaseExternalSymbols(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
		none string
	}{
		{
			name: "lower println",
			src:  "package main\nimport \"fmt\"\nfunc main() { fmt.println(\"hello\") }\n",
			want: "fmt.Println(\"hello\")",
			none: "fmt.println",
		},
		{
			name: "upper Println",
			src:  "package main\nimport \"fmt\"\nfunc main() { fmt.Println(\"hello\") }\n",
			want: "fmt.Println(\"hello\")",
		},
		{
			name: "lower printf",
			src:  "package main\nimport \"fmt\"\nfunc main() { fmt.printf(\"%d\", 1) }\n",
			want: "fmt.Printf",
			none: "fmt.printf",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := compiler.Compile(tc.name+".gx", tc.src)
			if err != nil {
				t.Fatalf("转译失败: %v", err)
			}
			if !strings.Contains(res.GoSource, tc.want) {
				t.Fatalf("转译结果应含 %q:\n%s", tc.want, res.GoSource)
			}
			if tc.none != "" && strings.Contains(res.GoSource, tc.none) {
				t.Fatalf("转译结果不应含 %q:\n%s", tc.none, res.GoSource)
			}
		})
	}
}

// TestEditorAcceptance_CleanDiagnostics 规范写法必须零诊断；
// 编辑器里「合法代码也飘红」比缺功能更恼人，这类误报必须被自动拦截。
func TestEditorAcceptance_CleanDiagnostics(t *testing.T) {
	checker := buildcheck.New(8)
	checker.SetToolchain("go", "GOTOOLCHAIN=go1.27.4")
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "fmt lower call",
			src:  "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.println(\"hello\")\n}\n",
		},
		{
			name: "raw string",
			src:  "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(`hello`)\n}\n",
		},
		{
			name: "template string",
			src:  "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tname := \"gox\"\n\tfmt.println(`hi ${name}`)\n}\n",
		},
		{
			name: "pub enum",
			src:  "package main\n\npub enum method string { get = \"GET\", post = \"POST\" }\n\nfunc main() {}\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			diags, _, err := compileAndCheck(tc.src, checker)
			if err != nil && len(diags) == 0 {
				t.Fatalf("检查本身失败: %v", err)
			}
			if len(diags) != 0 {
				t.Fatalf("规范写法应零诊断，实际 %d 条: %+v", len(diags), diags)
			}
		})
	}
}

// TestEditorAcceptance_UnterminatedLiteral 输入反引号中间态只发布一条精确词法诊断，
// 不再叠加 go parser/types 的级联噪声（否则编辑器里一次敲键冒出 8 条错误）。
func TestEditorAcceptance_UnterminatedLiteral(t *testing.T) {
	checker := buildcheck.New(8)
	checker.SetToolchain("go", "GOTOOLCHAIN=go1.27.4")
	src := "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.println(`hello\n}\n"
	diags, _, _ := compileAndCheck(src, checker)
	if len(diags) == 0 {
		t.Fatal("未闭合字面量应产出诊断")
	}
	for _, d := range diags {
		if d.Code == nil || (*d.Code != "unterminated-string" && *d.Code != "unterminated-comment") {
			t.Fatalf("只应发布精确词法诊断，混入: %s", d.Message)
		}
	}
}

// TestEditorAcceptance_InitializePayload 防止 lsp4j 严格反序列化再次把 IDE 卡在
// “初始化中”：FileOperationFilter.pattern 必须是对象而非裸字符串，
// semanticTokensProvider / 补全触发字符也必须声明。
func TestEditorAcceptance_InitializePayload(t *testing.T) {
	s := NewServer(strings.NewReader(""), io.Discard, nil)
	res, rpcErr := s.dispatch(&RequestMessage{Method: "initialize"}, []byte(`{}`))
	if rpcErr != nil {
		t.Fatalf("initialize 失败: %s", rpcErr.Message)
	}
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	caps, ok := payload["capabilities"].(map[string]any)
	if !ok {
		t.Fatalf("capabilities 形状错误: %s", raw)
	}

	comp, ok := caps["completionProvider"].(map[string]any)
	if !ok {
		t.Fatalf("completionProvider 缺失: %s", raw)
	}
	triggers, ok := comp["triggerCharacters"].([]any)
	if !ok || len(triggers) == 0 || triggers[0] != "." {
		t.Fatalf("补全触发字符应含 \".\": %v", comp)
	}

	sem, ok := caps["semanticTokensProvider"].(map[string]any)
	if !ok {
		t.Fatalf("semanticTokensProvider 缺失: %s", raw)
	}
	legend, ok := sem["legend"].(map[string]any)
	if !ok || len(legend["tokenTypes"].([]any)) == 0 {
		t.Fatalf("semantic token legend 为空: %v", sem)
	}

	ws, ok := caps["workspace"].(map[string]any)
	if !ok {
		t.Fatalf("workspace 能力缺失: %s", raw)
	}
	ops, ok := ws["fileOperations"].(map[string]any)
	if !ok {
		t.Fatalf("fileOperations 能力缺失: %s", raw)
	}
	for _, name := range []string{"willRename", "didRename"} {
		reg, ok := ops[name].(map[string]any)
		if !ok {
			t.Fatalf("%s 缺失: %s", name, raw)
		}
		filters, ok := reg["filters"].([]any)
		if !ok || len(filters) == 0 {
			t.Fatalf("%s.filters 为空: %s", name, raw)
		}
		filter, ok := filters[0].(map[string]any)
		if !ok {
			t.Fatalf("%s.filter 形状错误: %v", name, filters[0])
		}
		pattern, ok := filter["pattern"].(map[string]any)
		if !ok {
			t.Fatalf("%s.pattern 必须是对象（lsp4j 严格类型）: %v", name, filter["pattern"])
		}
		if pattern["glob"] != "**/*.gx" {
			t.Fatalf("%s.pattern.glob 错误: %v", name, pattern)
		}
	}
}
