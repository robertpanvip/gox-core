package syntaxapi

import "testing"

// TestTokenPrimsAuthority 锁定底层 token 原语的精确边界。这些原语被 Compiler 委托，
// 行为漂移会直接影响编译产物，故必须显式锁定。
func TestTokenPrimsAuthority(t *testing.T) {
	// IsTrivia：仅 Space/Newline/Comment，不含 EOF / Ident 等。
	trivia := []Kind{Space, Newline, Comment}
	nonTrivia := []Kind{Ident, Number, String, Operator, JSX, EOF}
	for _, k := range trivia {
		if !IsTrivia(Token{Kind: k}) {
			t.Errorf("IsTrivia(%v)=false, want true", k)
		}
	}
	for _, k := range nonTrivia {
		if IsTrivia(Token{Kind: k}) {
			t.Errorf("IsTrivia(%v)=true, want false", k)
		}
	}

	// MatchDelim：嵌套配对、无配对、边界。
	cases := []struct {
		toks []string
		open int
		l, r string
		want int
	}{
		{[]string{"(", "a", ")"}, 0, "(", ")", 2},
		{[]string{"(", "(", ")", ")"}, 0, "(", ")", 3}, // 嵌套：配对外层
		{[]string{"(", "[", "]", ")"}, 0, "(", ")", 3},
		{[]string{"(", "a"}, 0, "(", ")", -1}, // 无配对
		{[]string{"[", "a", "]"}, 0, "[", "]", 2},
	}
	for _, c := range cases {
		toks := make([]Token, len(c.toks))
		for i, s := range c.toks {
			toks[i] = Token{Text: s}
		}
		if got := MatchDelim(toks, c.open, c.l, c.r); got != c.want {
			t.Errorf("MatchDelim(%v,%d,%q,%q)=%d, want %d", c.toks, c.open, c.l, c.r, got, c.want)
		}
	}
}
