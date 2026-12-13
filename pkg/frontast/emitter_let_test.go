package frontast

import (
	goparser "go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/robertpanvip/gox-core/pkg/syntax"
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// compileGo 调用生产编译器转译，作为降级对拍基准。
func compileGo(t *testing.T, src string) string {
	t.Helper()
	r, err := syntax.Compile("in.gx", src)
	if err != nil {
		t.Fatalf("syntax.Compile 失败: %v", err)
	}
	return r.GoSource
}

// normWS 折叠连续空白为单空格、去首尾，用于片段存在性检查。
func normWS(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// normGo 按 compiler 词法把源码 token 化，丢弃空白/换行/注释后比较 token 文本序列。
// 这是用户口径「空格的那种就可以不管」的严谨实现：彻底忽略排版，但保留所有
// 标识符/关键字/标点/字面量，避免 strings.Fields 对 `n(1 )` vs `n(1)` 误判。
func normGo(t *testing.T, src string) string {
	t.Helper()
	toks := syntaxapi.New(src).AllTokens()
	var b strings.Builder
	for _, tok := range toks {
		switch tok.Kind {
		case syntaxapi.Space, syntaxapi.Newline, syntaxapi.Comment, syntaxapi.EOF:
			continue
		}
		b.WriteString(tok.Text)
		b.WriteByte('\x00') // token 边界，避免 `var n` 与 `varn` 混淆
	}
	return b.String()
}

// assertGoParity 断言 emitter 产物与 compiler 产物在忽略空白/注释后 token 等价。
func assertGoParity(t *testing.T, src string) {
	t.Helper()
	want := compileGo(t, src)
	got := GenerateGoFromTree(Parse(src))
	if normGo(t, got) != normGo(t, want) {
		t.Errorf("降级不对拍\n src=%q\n compiler=%q\n emitter =%q\n wantTok=%q\n gotTok =%q",
			src, want, got, normGo(t, want), normGo(t, got))
	}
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
		assertGoParity(t, src)
	}
}
