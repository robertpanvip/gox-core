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

// TestFindTopLevelToken 验证通用"找顶层分隔符位置"能力：返回 [start,end) 内
// 括号深度为 0 处首次出现 target 的下标，无则 -1。用于收敛 parseCompositeElement
// 等处的手写冒号/分隔符扫描。
func TestFindTopLevelToken(t *testing.T) {
	cases := []struct {
		name      string
		src       string
		target    string
		wantFound bool
		wantText  string // 命中 token 的文本（wantFound 时校验）
	}{
		{"顶层冒号", "Name: getName()", ":", true, ":"},
		{"嵌套冒号不算", "(lo:hi)", ":", false, ""},
		{"花括号内冒号不算", "{a:1}", ":", false, ""},
		{"顶层冒号在嵌套之后", "[x]:hi", ":", true, ":"},
		{"无目标", "lo", ":", false, ""},
		{"顶层箭头", "x => y", "=>", true, "=>"},
		{"嵌套箭头不算", "(x => y)", "=>", false, ""},
		{"顶层分号", "i:=0; i<3", ";", true, ";"},
		{"花括号内分号不算", "for { a; b }", ";", false, ""},
		{"空区间", "", ":", false, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			toks := syntaxapi.New(c.src).AllTokens()
			end := len(toks)
			if end > 0 && toks[end-1].Kind == syntaxapi.EOF {
				end--
			}
			got := findTopLevelToken(toks, 0, end, c.target)
			if !c.wantFound {
				if got != -1 {
					t.Fatalf("findTopLevelToken(%q, %q) = %d, want -1", c.src, c.target, got)
				}
				return
			}
			if got < 0 || got >= end {
				t.Fatalf("findTopLevelToken(%q, %q) = %d, 越界", c.src, c.target, got)
			}
			if toks[got].Text != c.wantText {
				t.Fatalf("findTopLevelToken(%q, %q) 命中 %q, want %q", c.src, c.target, toks[got].Text, c.wantText)
			}
			// hasTopLevelToken 必须与 findTopLevelToken>=0 完全一致（单一定义）。
			if hasTopLevelToken(toks, 0, end, c.target) != true {
				t.Fatalf("hasTopLevelToken 与 findTopLevelToken 语义不一致: %q", c.src)
			}
		})
	}
}

// TestFindAllTopLevelTokens 验证"收集所有顶层分隔符位置"能力：返回 [start,end)
// 内每个 depth==0 的 target 下标（升序），嵌套内的不算，无则空切片。
// 用于收敛 parseCaseExprRange/buildForHeader 等处的多分隔符扫描。
func TestFindAllTopLevelTokens(t *testing.T) {
	cases := []struct {
		name      string
		src       string
		target    string
		wantTexts []string // 命中 token 的文本序列（用文本验证顺序与位置）
	}{
		{"多个顶层逗号", "a, b, c", ",", []string{",", ","}},
		{"嵌套逗号不算", "f(a, b), c", ",", []string{","}},
		{"花括号内逗号不算", "{a:1, b:2}, x", ",", []string{","}},
		{"三段式分号", "i := 0; i < 3; i++", ";", []string{";", ";"}},
		{"分号在括号内不算", "f(a; b); c", ";", []string{";"}},
		{"无目标", "abc", ",", nil},
		{"空区间", "", ",", nil},
		{"连续分隔符", "a,,b", ",", []string{",", ","}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			toks := syntaxapi.New(c.src).AllTokens()
			end := len(toks)
			if end > 0 && toks[end-1].Kind == syntaxapi.EOF {
				end--
			}
			got := findAllTopLevelTokens(toks, 0, end, c.target)
			if len(got) != len(c.wantTexts) {
				t.Fatalf("findAllTopLevelTokens(%q, %q) 命中 %d 处, want %d: %v", c.src, c.target, len(got), len(c.wantTexts), got)
			}
			for i, idx := range got {
				if toks[idx].Text != c.wantTexts[i] {
					t.Fatalf("第 %d 处命中 %q, want %q", i, toks[idx].Text, c.wantTexts[i])
				}
			}
		})
	}
}

// TestMatchDelimAtCacheEquivalence 验证匹配位置缓存：同一 (open,l,r) 多次调用
// 结果稳定且与纯函数 matchDelim 一致；不同括号对间不串缓存。
func TestMatchDelimAtCacheEquivalence(t *testing.T) {
	src := "T{A:{b:g(1)}, B:[x, y]}"
	toks := syntaxapi.New(src).AllTokens()
	p := &parser{toks: toks}
	// 首次调用填充缓存，再次调用必须命中缓存且结果一致。
	for _, pair := range []struct{ l, r string }{{"{", "}"}, {"(", ")"}, {"[", "]"}} {
		for open := 0; open < len(toks); open++ {
			first := p.matchDelimAt(open, pair.l, pair.r)
			second := p.matchDelimAt(open, pair.l, pair.r)
			if first != second {
				t.Fatalf("缓存不稳定: open=%d (%s,%s) first=%d second=%d", open, pair.l, pair.r, first, second)
			}
			if want := matchDelim(toks, open, pair.l, pair.r); first != want {
				t.Fatalf("缓存与纯函数不一致: open=%d (%s,%s) got=%d want=%d", open, pair.l, pair.r, first, want)
			}
		}
	}
}

// TestFindTopLevelTokenNoAlloc 是 P2-1 的先红测试：
// findTopLevelToken/hasTopLevelToken 只需首个/存在性，不应像
// findAllTopLevelTokens 那样收集全部命中并分配切片。
func TestFindTopLevelTokenNoAlloc(t *testing.T) {
	// 构造一个较长、命中靠前的 token 区间：若实现收集全部，会产生切片分配。
	src := "a; b; c; d; e; f; g; h; i; j"
	toks := syntaxapi.New(src).AllTokens()
	end := len(toks)
	if end > 0 && toks[end-1].Kind == syntaxapi.EOF {
		end--
	}
	// 语义先行：首个分号位置正确。
	if got, want := findTopLevelToken(toks, 0, end, ";"), 1; got != want {
		t.Fatalf("findTopLevelToken got %d want %d", got, want)
	}
	if allocs := testing.AllocsPerRun(100, func() {
		_ = findTopLevelToken(toks, 0, end, ";")
	}); allocs > 0 {
		t.Errorf("findTopLevelToken 不应分配，got %.1f allocs/op", allocs)
	}
	if allocs := testing.AllocsPerRun(100, func() {
		_ = hasTopLevelToken(toks, 0, end, ";")
	}); allocs > 0 {
		t.Errorf("hasTopLevelToken 不应分配，got %.1f allocs/op", allocs)
	}
}
