package typecheck

import (
	"strings"
	"testing"
)

// 三件套核心层红测试：Tokens/EncodeTokens/Legend、DocOf、ParamHints。

func TestTokensCategories(t *testing.T) {
	src := "package main\n\nimport \"fmt\"\n\n// hi\nfunc add(a int) int { return a + 12 }\nvar s = \"x\"\n"
	toks, ok := Tokens(src)
	if !ok || len(toks) < 12 {
		t.Fatalf("token 数量异常: n=%d ok=%v", len(toks), ok)
	}
	by := map[string]int{}
	for _, tk := range toks {
		by[tk.Type]++
		if tk.Line < 1 || tk.Col < 1 || tk.Len <= 0 {
			t.Fatalf("token 坐标异常: %+v", tk)
		}
	}
	for _, want := range []string{"keyword", "string", "comment", "function", "number", "variable", "operator", "namespace"} {
		if by[want] == 0 {
			t.Fatalf("缺少类别 %s: %v", want, by)
		}
	}
	enc := EncodeTokens(toks)
	if len(enc) == 0 || len(enc)%5 != 0 {
		t.Fatalf("编码长度 %d 非 5 倍数", len(enc))
	}
	lg := Legend()
	found := false
	for _, n := range lg {
		if n == "keyword" {
			found = true
		}
	}
	if !found {
		t.Fatalf("Legend 缺 keyword: %v", lg)
	}
}

// 回归：go/token 是 1 基字节列，LSP semantic tokens 是 0 基 UTF-16。
// 旧实现直接混用导致整体偏移 +1 行 +1 列，IDE 把 `enum` 切成 e/num、
// `func` 切成 f/unc（用户实测高亮错乱）。这里按 LSP 规则解码回源码逐字校验。
func TestEncodeTokensCoordinates(t *testing.T) {
	src := "// GoX 全特性高亮速览\npackage main\n\n// 中文注释\npub enum color { red }\ntype Status int\nfunc greet() {}\n"
	toks, ok := Tokens(src)
	if !ok {
		t.Fatal("Tokens failed")
	}
	enc := EncodeTokens(toks)
	lines := strings.Split(src, "\n")
	line, col := 0, 0
	for i := 0; i < len(enc); i += 5 {
		dl, ds, ln := enc[i], enc[i+1], enc[i+2]
		line += dl
		if dl != 0 {
			col = 0
		}
		col += ds
		if line < 0 || line >= len(lines) {
			t.Fatalf("token %d 行越界: line=%d (dl=%d)", i/5, line, dl)
		}
		runes := []rune(lines[line])
		if col < 0 || col+ln > len(runes) {
			t.Fatalf("token %d 列越界: L%d C%d len=%d 源=%q", i/5, line+1, col+1, ln, lines[line])
		}
		// 关键字 token 必须精确覆盖整词，不能从第二个字符开始（e/num 切色）。
		got := string(runes[col : col+ln])
		if got == "num" || got == "unc" || got == "ype" || got == "ackage" {
			t.Fatalf("token %d 关键字被切碎: %q (L%d C%d len=%d)", i/5, got, line+1, col+1, ln)
		}
	}
	// 精确断言：enum 关键字 token 必须覆盖完整 "enum"，func 覆盖完整 "func"。
	assertWordToken := func(word string) {
		for i := 0; i < len(enc); i += 5 {
			dl, ds, ln := enc[i], enc[i+1], enc[i+2]
			// 重算该 token 的绝对行列
			l, c := 0, 0
			for j := 0; j <= i; j += 5 {
				l += enc[j]
				if enc[j] != 0 {
					c = 0
				}
				c += enc[j+1]
			}
			_ = dl
			_ = ds
			if l < len(lines) {
				runes := []rune(lines[l])
				if c >= 0 && c+ln <= len(runes) && string(runes[c:c+ln]) == word {
					return
				}
			}
		}
		t.Fatalf("没有找到精确覆盖 %q 的 token（编码错位）", word)
	}
	assertWordToken("enum")
	assertWordToken("func")
	assertWordToken("type")
}

func TestDocOfFake(t *testing.T) {
	doc, file, line, ok := DocOf("fmt", "Sprintf", fmtLookup())
	if !ok {
		t.Fatal("DocOf 应命中")
	}
	if file != "print.go" || line != 4 || !strings.Contains(doc, "formats according") {
		t.Fatalf("doc=%q file=%q line=%d", doc, file, line)
	}
	if _, _, _, ok := DocOf("fmt", "Nope", fmtLookup()); ok {
		t.Fatal("不存在符号应 false")
	}
}

func TestParamHintsRules(t *testing.T) {
	lookup := func(path string) ([]File, bool) {
		switch path {
		case "p":
			return []File{{Name: "p.go", Src: "package p\n\nfunc Add(a int, b string) int { return a }\n"}}, true
		case "q":
			return []File{{Name: "q.go", Src: "package q\n\nfunc F(a int, rest ...string) {}\n"}}, true
		}
		return nil, false
	}
	src := "package main\n\nimport (\n\t\"p\"\n\t\"q\"\n)\n\nfunc main() {\n\tvar a int\n\t_ = p.Add(a, \"s\")\n\tq.F(1, \"r\")\n}\n"
	hints, ok := NewImporter(lookup).ParamHints(src)
	if !ok {
		t.Fatal("ParamHints 应成功")
	}
	got := map[string]int{}
	for _, h := range hints {
		got[h.Label]++
		if h.Line <= 0 || h.Col <= 0 {
			t.Fatalf("hint 坐标异常: %+v", h)
		}
	}
	// 规则：同名标识符实参跳过（a）；字面量补提示（"s"→b:、1→a:）；可变参数不提示。
	if got["b:"] != 1 || got["a:"] != 1 || len(hints) != 2 {
		t.Fatalf("hints=%+v", hints)
	}
}
