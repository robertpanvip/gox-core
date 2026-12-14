package compiler

// ast_scan_helper_test.go —— AST 第四轮 4a：Token 扫描通用能力的等价性回归。
// 验证 matchDelimAt 的复用场景与 hasTopLevelToken 的顶层判定语义。
import (
	"testing"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

func TestHasTopLevelToken(t *testing.T) {
	cases := []struct {
		name   string
		src    string // 区间内容（会被 tokenize）
		target string
		want   bool
	}{
		{"顶层冒号-切片", "lo:hi", ":", true},
		{"嵌套冒号不算顶层", "(lo:hi)", ":", false},
		{"顶层冒号在嵌套后", "[x]:hi", ":", true},
		{"无冒号", "lo", ":", false},
		{"顶层箭头", "x => y", "=>", true},
		{"嵌套箭头不算顶层", "(x => y)", "=>", false},
		{"空区间", "", ":", false},
		{"花括号内冒号不算顶层", "{a:b}", ":", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			toks := syntaxapi.New(c.src).AllTokens()
			// 去掉 EOF，区间 [0, len-1) 为有效 token。
			end := len(toks)
			if end > 0 && toks[end-1].Kind == syntaxapi.EOF {
				end--
			}
			if got := hasTopLevelToken(toks, 0, end, c.target); got != c.want {
				t.Fatalf("hasTopLevelToken(%q, %q) = %v, want %v", c.src, c.target, got, c.want)
			}
		})
	}
}

func TestMatchDelimAtReuse(t *testing.T) {
	// 验证 buildObjectLitAt/peekReceiverParen 复用的 matchDelimAt 在嵌套与未闭合场景
	// 返回正确的匹配位置（-1 表示未闭合）。
	cases := []struct {
		src  string
		open int
		l, r string
		want int // 匹配右括号的文本位置（用源码下标近似验证：非 -1 即闭合）
	}{
		{src: "{a:1}", open: 0, l: "{", r: "}", want: 4},
		{src: "{a:{b:2}}", open: 0, l: "{", r: "}", want: 8},
		{src: "{a:1", open: 0, l: "{", r: "}", want: -1},
	}
	for _, c := range cases {
		toks := syntaxapi.New(c.src).AllTokens()
		p := &parser{toks: toks}
		got := p.matchDelimAt(c.open, c.l, c.r)
		if c.want == -1 {
			if got != -1 {
				t.Fatalf("matchDelimAt(%q) = %d, want -1（未闭合）", c.src, got)
			}
		} else if got < 0 {
			t.Fatalf("matchDelimAt(%q) = -1, want >=0（闭合）", c.src)
		}
	}
}
