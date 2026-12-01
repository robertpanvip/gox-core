package compiler

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"
)

// compileTypeOK 编译 GX 源码，并用 go/types 校验生成 Go 无类型/重复声明错误
// （Validate 只查语法，查不出 `type Color` 与 `var Color` 撞名这类语义错误）。
func compileTypeOK(t *testing.T, src string) string {
	t.Helper()
	res, err := CompileSource(src)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if res.InvalidGo {
		t.Fatalf("InvalidGo=true\n---\n%s", res.GoSource)
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "main.go", res.GoSource, 0)
	if err != nil {
		t.Fatalf("parse generated Go: %v\n---\n%s", err, res.GoSource)
	}
	conf := types.Config{Importer: importer.Default()}
	if _, err := conf.Check("probe", fset, []*ast.File{f}, nil); err != nil {
		t.Fatalf("type-check generated Go: %v\n---\n%s", err, res.GoSource)
	}
	return res.GoSource
}

// TestEnumSameNameAsVar：枚举生成的大写符号（类型/成员）与用户小写变量同名时，
// restoreRefs 不能把普通变量也还原成大写，否则生成 `type Color`+`var Color` 撞名。
func TestEnumSameNameAsVar(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want []string
		not  []string
	}{
		{
			name: "枚举类型名与变量同名（枚举在前）",
			src:  "package main\npub enum color { red, green }\nvar color = 5\nfunc main() { _ = color }\n",
			want: []string{"type Color int", "var color = 5", "_ = color"},
			not:  []string{"var Color = 5"},
		},
		{
			name: "枚举类型名与变量同名（变量在前）",
			src:  "package main\nvar color = 5\npub enum color { red, green }\nfunc main() { _ = color }\n",
			want: []string{"type Color int", "var color = 5", "_ = color"},
			not:  []string{"var Color = 5"},
		},
		{
			name: "枚举成员名与变量同名（小写）",
			src:  "package main\npub enum color { red, green }\nvar colorRed = 5\nfunc main() { _ = colorRed }\n",
			want: []string{"ColorRed Color = iota", "var colorRed = 5", "_ = colorRed"},
			not:  []string{"var ColorRed = 5"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := compileTypeOK(t, c.src)
			containsAll(t, got, c.want...)
			for _, s := range c.not {
				if strings.Contains(got, s) {
					t.Errorf("不应包含 %q:\n%s", s, got)
				}
			}
		})
	}
}

// TestPubVarRestoreNotBroken：修复不能破坏 pub 变量的裸引用还原与枚举类型引用。
func TestPubVarRestoreNotBroken(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want []string
	}{
		{
			name: "pub 变量声明与引用都大写",
			src:  "package main\npub var foo = 5\nfunc main() { x := foo; _ = x }\n",
			want: []string{"var Foo = 5", "x := Foo"},
		},
		{
			name: "枚举类型引用仍还原为大写",
			src:  "package main\npub enum color { red, green }\nfunc main() { var x color = colorRed; _ = x }\n",
			want: []string{"var x Color = ColorRed"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := compileTypeOK(t, c.src)
			containsAll(t, got, c.want...)
		})
	}
}
