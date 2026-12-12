package frontast

import (
	"strings"
	"testing"
)

// TestEmitterTemplateParity 对拍 compiler（token 级忽略空白）：模板插值降级产物一致。
func TestEmitterTemplateParity(t *testing.T) {
	cases := []string{
		// 主流形态
		"package p\nfunc f(){ s := `hello ${name}`; _ = s }\n",
		"package p\nfunc f(){ s := `a${x}b${y}c`; _ = s }\n",
		"package p\nfunc f(){ s := `${n}`; _ = s }\n",
		"package p\nfunc f(){ s := `x = ${1+2}`; _ = s }\n",
		"package p\nfunc f(){ s := `${n} and ${m}`; _ = s }\n",
		"package p\nfunc f(){ s := `\n multiline ${x}`; _ = s }\n",
		// 整数特化
		"package p\nfunc f(){ s := `v ${1}`; _ = s }\n",
		"package p\nfunc f(){ s := `${1}${2}`; _ = s }\n",
		"package p\nvar n int = 1\nfunc f(){ s := `n=${n}`; _ = s }\n",
		// 字符串插值 / 方法调用 / sig 读
		"package p\nfunc f(){ s := `v=${\"hi\"}`; _ = s }\n",
		"package p\nfunc f(){ s := `x=${obj.Get()}`; _ = s }\n",
		"package p\nsig count = 0\nfunc f(){ s := `c=${count}`; _ = s }\n",
		// 纯静态：原样保留
		"package p\nfunc f(){ s := `plain text`; _ = s }\n",
	}
	for _, src := range cases {
		assertGoParity(t, src)
	}
}

// TestEmitterTemplateFragments 验证关键改写片段与纯静态保留。
func TestEmitterTemplateFragments(t *testing.T) {
	cases := []struct {
		src     string
		want    []string
		notWant []string
	}{
		{
			"package p\nfunc f(){ s := `hello ${name}`; _ = s }\n",
			[]string{`"hello "`, "fmt.Sprint(name)"},
			[]string{"`hello"},
		},
		{
			"package p\nfunc f(){ s := `v ${1}`; _ = s }\n",
			[]string{"strconv.Itoa(1)"},
			[]string{"fmt.Sprint"},
		},
		{
			"package p\nsig count = 0\nfunc f(){ s := `c=${count}`; _ = s }\n",
			[]string{"fmt.Sprint(count())"},
			nil,
		},
		{
			"package p\nfunc f(){ s := `plain text`; _ = s }\n",
			[]string{"`plain text`"},
			[]string{"fmt.Sprint"},
		},
	}
	for _, tc := range cases {
		got := GenerateGoFromTree(Parse(tc.src))
		for _, w := range tc.want {
			if !strings.Contains(got, w) {
				t.Errorf("缺少片段 %q\n src=%q\n got=%q", w, tc.src, got)
			}
		}
		for _, nw := range tc.notWant {
			if strings.Contains(got, nw) {
				t.Errorf("不应含片段 %q\n src=%q\n got=%q", nw, tc.src, got)
			}
		}
	}
}

// TestEmitterTemplateReadOnly 验证模板降级不改树。
func TestEmitterTemplateReadOnly(t *testing.T) {
	for _, src := range []string{
		"package p\nfunc f(){ s := `hello ${name}`; _ = s }\n",
		"package p\nfunc f(){ s := `a${x}b${y}c`; _ = s }\n",
		"package p\nfunc f(){ s := `plain text`; _ = s }\n",
	} {
		root := Parse(src)
		_ = GenerateGoFromTree(root)
		if got := Print(root); got != src {
			t.Errorf("树被改动: src=%q print=%q", src, got)
		}
	}
}
