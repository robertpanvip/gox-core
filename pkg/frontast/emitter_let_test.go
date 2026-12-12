package frontast

import (
	goparser "go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// compileGo 调用生产编译器转译，作为降级对拍基准。
func compileGo(t *testing.T, src string) string {
	t.Helper()
	r, err := compiler.Compile("in.gx", src)
	if err != nil {
		t.Fatalf("compiler.Compile 失败: %v", err)
	}
	return r.GoSource
}

// normWS 折叠连续空白为单空格、去首尾，用于忽略纯空白差异的对拍（用户口径：
// 「空格的那种就可以不管」）。
func normWS(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// TestEmitterLetDecl 验证 let 声明降级：无类型 → :=，有类型 → var。
// 既检查关键片段、又用 go/parser 确认产物是合法 Go（不再是 GX 语法），
// 并确认输入树只读不变。
func TestEmitterLetDecl(t *testing.T) {
	cases := []struct {
		name, src string
		want      []string
		skipParse bool // 产物本身非合法 Go（与 compiler 一致的语法边界），跳过 go/parser 校验
	}{
		{
			name: "无类型短声明",
			src:  "package p\nfunc f(){ let n = 1; _ = n }\n",
			want: []string{"n := 1"},
		},
		{
			name: "有类型var声明",
			src:  "package p\nfunc f(){ let s string = \"a\"; _ = s }\n",
			want: []string{"var s string = \"a\""},
		},
		{
			name: "两条混合",
			src:  "package p\nfunc f(){ let n = 1; let s string = \"a\" }\n",
			want: []string{"n := 1", "var s string = \"a\""},
		},
		{
			name:      "顶层let",
			src:       "package p\nlet x = 42\n",
			want:      []string{"x := 42"},
			skipParse: true, // 顶层无类型 let → := 与 compiler 一致（GX 语法边界）
		},
		{
			name:      "let初始化含sig读",
			src:       "package p\nsig n = 0\nfunc f(){ let x = n + 1; _ = x }\n",
			want:      []string{"x := n() + 1"},
			skipParse: true, // 含 sig 声明，sig 声明降级由 sig pass 负责
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := Parse(tc.src)
			before := Print(root)
			got := GenerateGoFromTree(root)
			for _, w := range tc.want {
				if !strings.Contains(normWS(got), normWS(w)) {
					t.Errorf("生成结果不含 %q:\n%s", w, got)
				}
			}
			if strings.Contains(got, "let ") {
				t.Errorf("生成结果仍残留 let 关键字:\n%s", got)
			}
			// 生成产物必须是合法 Go（与 compiler 一致的语法边界用例除外）。
			if !tc.skipParse {
				if _, err := goparser.ParseFile(token.NewFileSet(), "out.go", got, goparser.AllErrors); err != nil {
					t.Errorf("生成产物不是合法 Go: %v\n%s", err, got)
				}
			}
			if Print(root) != before || before != tc.src {
				t.Errorf("输入树被改写: %q", Print(root))
			}
		})
	}
}

// TestEmitterLetDeclParity 对照 compiler 产物（忽略纯空白），确认 let 降级字节语义一致。
func TestEmitterLetDeclParity(t *testing.T) {
	cases := []string{
		"package p\nfunc f(){ let n = 1; let s string = \"a\" }\n",
		"package p\nlet x = 42\n",
		"package p\nfunc f(){ let n = 1 + 2; _ = n }\n",
	}
	for _, src := range cases {
		want := compileGo(t, src)
		got := GenerateGoFromTree(Parse(src))
		if normWS(got) != normWS(want) {
			t.Errorf("let 降级不对拍\n src=%q\n compiler=%q\n emitter =%q", src, want, got)
		}
	}
}
