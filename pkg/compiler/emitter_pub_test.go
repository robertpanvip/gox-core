package compiler

import (
	"strings"
	"testing"
)

// TestEmitterPub 验证 pub 可见性降级：pub 提升（小写→大写、去 pub）、大写私有化（p_ 前缀）、
// 声明与引用联动、struct 字段 pub。
func TestEmitterPub(t *testing.T) {
	cases := []struct {
		name, src string
		want      []string
		notWant   []string
	}{
		{
			name: "pub函数去修饰",
			src:  "package p\npub func Foo() { Bar() }\nfunc Bar() {}\n",
			want: []string{"func Foo()", "p_Bar()", "func p_Bar()"},
		},
		{
			name: "大写私有",
			src:  "package p\nfunc Foo() { Bar() }\nfunc Bar() {}\n",
			want: []string{"func p_Foo()", "p_Bar()", "func p_Bar()"},
		},
		{
			name: "小写pub提升",
			src:  "package p\npub func foo() { foo() }\n",
			want: []string{"func Foo()", "Foo()"},
		},
		{
			name: "变量",
			src:  "package p\npub var Count = 1\nvar Max = 2\n",
			want: []string{"var Count = 1", "var p_Max = 2"},
		},
		{
			name:    "struct字段",
			src:     "package p\npub type T struct { pub Name string; Age int }\n",
			want:    []string{"type T struct", "Name string", "p_Age int"},
			notWant: []string{"pub Name"},
		},
		{
			name:    "var分组内pub",
			src:     "package p\nvar (\n\tpub ThemeBg = \"#fff\"\n\tThemeText = \"#000\"\n)\n",
			want:    []string{"var (", "ThemeBg = \"#fff\"", "p_ThemeText = \"#000\""},
			notWant: []string{"pub ThemeBg"},
		},
		{
			name:    "const分组内pub",
			src:     "package p\nconst (\n\tpub LightBlue = \"#0088FF\"\n\tDarkBlue = \"#0091FF\"\n)\n",
			want:    []string{"const (", "LightBlue = \"#0088FF\"", "DarkBlue = \"#0091FF\""},
			notWant: []string{"pub LightBlue", "p_LightBlue", "p_DarkBlue"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := Parse(tc.src)
			before := Print(root)
			got := GenerateGoFromTree(root)
			for _, w := range tc.want {
				if !strings.Contains(normWS(got), normWS(w)) {
					t.Errorf("不含 %q:\n%s", w, got)
				}
			}
			for _, nw := range tc.notWant {
				if strings.Contains(got, nw) {
					t.Errorf("不应含 %q:\n%s", nw, got)
				}
			}
			if Print(root) != before || before != tc.src {
				t.Errorf("树被改写: %q", Print(root))
			}
		})
	}
}

// TestEmitterPubParity 对拍 compiler（token 级忽略空白）。
func TestEmitterPubParity(t *testing.T) {
	cases := []string{
		"package p\npub func Foo() { Bar() }\nfunc Bar() {}\n",
		"package p\nfunc Foo() { Bar() }\nfunc Bar() {}\n",
		"package p\npub func foo() { foo() }\n",
		"package p\npub type T struct { pub Name string; Age int }\n",
		"package p\npub var Count = 1\nvar Max = 2\n",
		"package p\npub func Show() { Hide() }\nfunc Hide() { Show() }\n",
	}
	for _, src := range cases {
		assertGoParity(t, src)
	}
}

// TestEmitterPubUnion 解开第3发遗留：小写 type 声明的 pub 私有化 + union 擦除组合对拍。
func TestEmitterPubUnion(t *testing.T) {
	assertGoParity(t, "package p\ntype S struct { x int|string }\n")
	assertGoParity(t, "package p\ntype Num = int|string\n")
}

// TestEmitterCrossCutNoOrder 验证 pub 改名与 sig 读两条横切在同一标识符上同时生效，
// 且与"规则顺序"无关——这是单一分发模型相对旧规则链（命中即止会漏掉一条）的关键修正。
// 注：sig 字段声明降级（sig Count int → Signal.Signal[int]）由后续 signal fields 语法负责，
// 这里用 pub 字段（非 sig）验证 pub 生效，用 sig 变量（BSig 不参与 pub）验证 sig 读生效，
// 再用 sig 字段引用验证两者叠加（t.p_Count()）。
func TestEmitterCrossCutNoOrder(t *testing.T) {
	cases := []struct {
		src  string
		want string
	}{
		{"package p\nsig Count = 0\nfunc f() int { return Count }\n", "return Count()"},
		{"package p\npub type T struct { pub Count int }\nfunc f(t T) int { return t.Count }\n", "return t.Count"},
		{"package p\ntype T struct { sig Count int }\nfunc f(t T) int { return t.Count }\n", "return t.p_Count()"},
	}
	for _, tc := range cases {
		got := GenerateGoFromTree(Parse(tc.src))
		if !strings.Contains(normWS(got), normWS(tc.want)) {
			t.Errorf("横切组合未同时生效 %q，want %q:\n%s", tc.src, tc.want, got)
		}
	}
}
