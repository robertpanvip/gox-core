package compiler

// 可行性原型：验证「GX 声明全小写 + pub 加 G_ 前缀」方案能否自洽。
// 本文件不修改生产编译器，只用 go/types 校验「按该规则生成的 Go 代码」
// 是否合法、能否跨模块、能否实现 Go 接口。验证结论见各子测试输出。

import (
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"
)

// protoNaming 是「全小写 + pub 加 G_ 前缀」的命名规则原型。
// external=true 表示外部 Go 包符号（http.StatusOK），必须原样保留。
func protoNaming(orig string, isPub, external bool) string {
	if external {
		return orig // 外部符号不动，否则 undefined
	}
	lower := lowerFirst(orig)
	if isPub {
		return "G_" + lower
	}
	return lower
}

// protoTypeCheck 用 go/types 校验一段 Go 源码是否合法（含重复声明、方法集检查）。
func protoTypeCheck(t *testing.T, label, src string, imp types.Importer) error {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "proto.go", src, 0)
	if err != nil {
		t.Logf("[%s] 语法错误: %v", label, err)
		return err
	}
	conf := types.Config{Importer: imp}
	_, err = conf.Check("proto", fset, []*ast.File{f}, nil)
	return err
}

// 硬骨头 1：命名规则映射 + 外部标准库符号不受影响。
func TestProtoGPrefixNaming(t *testing.T) {
	cases := []struct {
		orig     string
		pub      bool
		external bool
		want     string
	}{
		{"Foo", false, false, "foo"},  // 无 pub：全小写（私有）
		{"foo", true, false, "G_foo"}, // pub：加前缀
		{"Foo", true, false, "G_foo"}, // pub 且已大写：也归一到 G_foo
		{"URL", false, false, "uRL"},  // 注意：lowerFirst 只小写首字母 → uRL（非 url）
		{"URL", true, false, "G_uRL"}, // pub 缩写：G_uRL（风格扭曲）
		{"StatusOK", true, false, "G_statusOK"},
		{"StatusOK", false, true, "StatusOK"}, // 外部标准库：原样保留
		{"URL", false, true, "URL"},
	}
	for _, c := range cases {
		got := protoNaming(c.orig, c.pub, c.external)
		status := "OK"
		if got != c.want {
			status = "MISMATCH"
			t.Errorf("%s pub=%v ext=%v: got %q want %q", c.orig, c.pub, c.external, got, c.want)
		}
		t.Logf("[映射] %-10s pub=%-5v ext=%-5v -> %-12s %s", c.orig, c.pub, c.external, got, status)
	}

	// 产物类型检查：自己的符号用新命名，外部 http.StatusOK 原样。
	src := `package main
import "net/http"
func foo() int { return 1 }
func G_bar() int { return 2 }
func main() { _ = foo(); _ = G_bar(); _ = http.StatusOK; _ = http.MethodGet }
`
	if err := protoTypeCheck(t, "基础产物", src, importer.Default()); err != nil {
		t.Errorf("基础产物应合法: %v", err)
	} else {
		t.Log("[基础产物] PASS: 全小写私有 + G_ 前缀导出 + 外部大写符号，类型检查通过")
	}
}

// 两难：全大写缩写「小写化」的两种策略都有缺陷。
func TestProtoGPrefixAllCapsDilemma(t *testing.T) {
	names := []string{"URL", "StatusOK", "HTTPServer", "ID"}
	t.Log("[全大写缩写两难] 标识符 | lowerFirst(首字母) | strings.ToLower(全小写)")
	for _, n := range names {
		t.Logf("[全大写缩写两难] %-12s | %-14s | %s", n, lowerFirst(n), strings.ToLower(n))
	}
	t.Log("[结论] lowerFirst 让 URL→uRL（保留驼峰但风格怪）；ToLower 让 StatusOK→statusok（丢失驼峰边界）。")
	t.Log("[结论] 两者都不等于 Go 惯用的 URL/StatusOK，且外部符号 http.StatusOK 不能小写化（会 undefined）。")
}

// 硬骨头 2：Go 接口实现——G_ 前缀会不会让方法对不上接口。
func TestProtoGPrefixGoInterface(t *testing.T) {
	// 按方案：方法无 pub → 小写 read；有 pub → G_read。两者都不是 Read。
	srcNoPub := `package main
import "io"
type P struct{}
func (p P) read(b []byte) (int, error) { return 0, nil }
var _ io.Reader = P{}
`
	errNoPub := protoTypeCheck(t, "接口-无pub", srcNoPub, importer.Default())
	if errNoPub != nil {
		t.Logf("[接口-无pub] 预期失败: %v", errNoPub)
	} else {
		t.Errorf("[接口-无pub] 本应失败，意外通过")
	}

	srcPub := `package main
import "io"
type P struct{}
func (p P) G_read(b []byte) (int, error) { return 0, nil }
var _ io.Reader = P{}
`
	errPub := protoTypeCheck(t, "接口-pub", srcPub, importer.Default())
	if errPub != nil {
		t.Logf("[接口-pub] 预期失败: %v", errPub)
	} else {
		t.Errorf("[接口-pub] 本应失败，意外通过")
	}

	// 只有豁免「方法名保持 Go 拼写」才可能实现接口。
	srcExempt := `package main
import "io"
type P struct{}
func (p P) Read(b []byte) (int, error) { return 0, nil }
var _ io.Reader = P{}
`
	if err := protoTypeCheck(t, "接口-豁免", srcExempt, importer.Default()); err != nil {
		t.Errorf("豁免后应通过: %v", err)
	} else {
		t.Log("[接口-豁免] PASS: 方法名保留 Go 拼写可实现 io.Reader，但这与「全部小写」规则冲突，需专门豁免")
	}
}

// 硬骨头 3：跨模块——导入方能否把 foo 还原成被导入方的 G_foo。
type protoImporter struct{ pkgs map[string]*types.Package }

func (i *protoImporter) Import(path string) (*types.Package, error) {
	if p, ok := i.pkgs[path]; ok {
		return p, nil
	}
	return nil, fmt.Errorf("package %q not found", path)
}

func TestProtoGPrefixCrossModule(t *testing.T) {
	// 构造被导入包 example.com/a，只导出 G_foo（新规则下 pub func foo 的产物）。
	pkgA := types.NewPackage("example.com/a", "a")
	sig := types.NewSignatureType(nil, nil, nil, nil, types.NewTuple(), false)
	pkgA.Scope().Insert(types.NewFunc(token.NoPos, pkgA, "G_foo", sig))
	pkgA.MarkComplete()
	imp := &protoImporter{pkgs: map[string]*types.Package{"example.com/a": pkgA}}

	// 导入方写 a.foo()，编译器查导出表 foo→G_foo，产物应为 a.G_foo()。
	srcOK := `package main
import a "example.com/a"
func main() { a.G_foo() }
`
	if err := protoTypeCheck(t, "跨模块-正确还原", srcOK, imp); err != nil {
		t.Errorf("正确还原应通过: %v", err)
	} else {
		t.Log("[跨模块-正确还原] PASS: 导出表 foo→G_foo 映射后，a.G_foo() 类型检查通过")
	}

	// 若还原规则没改（仍按 upperFirst → Foo），产物 a.Foo() 会 undefined。
	srcWrong := `package main
import a "example.com/a"
func main() { a.Foo() }
`
	err := protoTypeCheck(t, "跨模块-旧规则", srcWrong, imp)
	if err != nil && strings.Contains(err.Error(), "undefined") {
		t.Logf("[跨模块-旧规则] 预期失败: %v", err)
	} else {
		t.Errorf("[跨模块-旧规则] 本应 undefined，实际: %v", err)
	}
	t.Log("[跨模块] 结论: 现有 ScanExports/import-case 机制可承载 foo→G_foo 映射，但所有 import 还原规则必须同步重写")
}
