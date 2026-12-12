package frontast

import (
	"testing"
)

var templateParityCases = []struct {
	name string
	src  string
}{
	{"basic", "package main\nfunc main() {\n    name := \"gx\"\n    msg := `hello ${name}`\n    println(msg)\n}\n"},
	{"multi", "package main\nfunc main() {\n    a := 1\n    msg := `a=${a} b=${a} done`\n    println(msg)\n}\n"},
	{"only", "package main\nfunc main() {\n    x := 42\n    msg := `${x}`\n    println(msg)\n}\n"},
	{"int-var", "package main\nfunc main() {\n    x := 1\n    msg := `n=${x}`\n    println(msg)\n}\n"},
	{"escapes", "package main\nfunc main() {\n    x := 1\n    msg := `say \"hi\" ${x}`\n    println(msg)\n}\n"},
	{"reuse-fmt", "package main\nimport \"fmt\"\nfunc main() {\n    x := \"gx\"\n    msg := `v=${x}`\n    fmt.Println(msg)\n}\n"},
	{"expr", "package main\nfunc main() {\n    a := 1\n    b := 2\n    msg := `sum=${a+b}`\n    println(msg)\n}\n"},
	{"mixed", "package main\nfunc main() {\n    name := \"gx\"\n    n := 1\n    msg := `${name}:${n}`\n    println(msg)\n}\n"},
	{"two-tpls", "package main\nfunc main() {\n    a := \"x\"\n    b := 1\n    s1 := `hi ${a}`\n    s2 := `n=${b}`\n    println(s1, s2)\n}\n"},
	{"nested", "package main\nfunc main() {\n    x := 1\n    inner := `v${x}`\n    s := `outer ${inner}`\n    println(s)\n}\n"},
	{"tpl-call", "package main\nfunc f() string { return \"z\" }\nfunc main() {\n    s := `r=${f()}`\n    println(s)\n}\n"},
	{"tpl-pub", "package main\npub func F() {\n    name := \"gx\"\n    s := `hi ${name}`\n    println(s)\n}\n"},
	{"tpl-selector", "package main\ntype P struct { pub Name string }\nfunc f(p P) {\n    s := `hi ${p.name}`\n    println(s)\n}\n"},
	{"tpl-int-lit", "package main\nfunc main() {\n    s := `n=${42}`\n    println(s)\n}\n"},
	{"tpl-comment", "package main\nfunc main() {\n    x := \"a\"\n    s := `v=${x}` // note\n    println(s)\n}\n"},
}

func TestTemplateRoundTrip(t *testing.T) {
	for _, c := range templateParityCases {
		t.Run(c.name, func(t *testing.T) {
			got := Print(Parse(c.src))
			if got != c.src {
				t.Errorf("round-trip 有损\n got=%q\nwant=%q", got, c.src)
			}
		})
	}
}

// TestTemplateSplitParts 验证 ${...} 分割（静态段/表达式段，含花括号嵌套与引号跳过）。
func TestTemplateSplitParts(t *testing.T) {
	parts := splitTemplateParts("a=${x} b=${y+z} end")
	if len(parts) != 5 {
		t.Fatalf("期望 5 段，实际 %d: %+v", len(parts), parts)
	}
	if parts[0].text != "a=" || parts[0].isExpr {
		t.Errorf("parts[0]=%+v", parts[0])
	}
	if parts[1].text != "x" || !parts[1].isExpr {
		t.Errorf("parts[1]=%+v", parts[1])
	}
	if parts[2].text != " b=" {
		t.Errorf("parts[2]=%+v", parts[2])
	}
	if parts[3].text != "y+z" || !parts[3].isExpr {
		t.Errorf("parts[3]=%+v", parts[3])
	}
	if parts[4].text != " end" || parts[4].isExpr {
		t.Errorf("parts[4]=%+v", parts[4])
	}
}
