package frontast

import (
	"math/rand"
	"testing"
)

// TestFuzzRoundTrip 用随机 token 流模拟「未来任意新语法」，验证前向兼容底线：
// 任意 token 序列喂给 Parse 都不 panic / 不死循环，且 Print 字节无损还原。
// 这是 printer 纯叶子遍历（零语法特辩）+ parser 未知 token 透传的守门测试。
func TestFuzzRoundTrip(t *testing.T) {
	pool := []string{
		"package", "func", "var", "const", "type", "import", "return", "if", "for",
		"switch", "case", "default", "select", "go", "defer", "range", "struct",
		"interface", "map", "chan", "sig", "enum", "pub", "is", "let",
		"x", "y", "f", "T", "int", "string", "nil", "_",
		"1", "\"s\"", "'a'", "`t`",
		"{", "}", "(", ")", "[", "]", ",", ";", ":", ".",
		"=", ":=", "==", "+", "-", "*", "/", "<", ">", "<-", "=>", "...",
		"&", "|", "^", "!", "?", "@", "#", "&&", "||", "<<", ">>", "&^",
		" ", "\n", "\t", "//c\n", "/*c*/",
	}
	r := rand.New(rand.NewSource(20261212))
	const n = 4000
	for ci := 0; ci < n; ci++ {
		count := 3 + r.Intn(30)
		var src string
		for k := 0; k < count; k++ {
			src += pool[r.Intn(len(pool))]
			if r.Intn(3) == 0 {
				src += " "
			}
		}
		root := Parse(src) // 不 panic / 不死循环
		if got := Print(root); got != src {
			t.Fatalf("case %d 有损\n want=%q\n  got=%q", ci+1, src, got)
		}
	}
}
