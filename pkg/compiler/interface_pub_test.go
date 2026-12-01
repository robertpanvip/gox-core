package compiler

// interface 方法 pub（language-spec.md §1）：spec 承诺 pub 作用于 interface 方法。
// 现有实现走 transformPub 的通用 default 分支（pub 后紧跟标识符即大写），
// 本文件锁定该行为，防止后续重构破坏；并用 go/types 验证「接口 pub 方法 +
// 实现方法 pub」在产物里真正满足 Go 的结构化接口（方法名精确匹配）。

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"
)

// ifacePubTypeCheck 用 go/types 校验产物语法与接口实现（含 var _ T = impl{} 断言）。
func ifacePubTypeCheck(t *testing.T, src string) error {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "iface_pub.go", src, 0)
	if err != nil {
		return err
	}
	conf := types.Config{Importer: importer.Default()}
	_, err = conf.Check("iface_pub", fset, []*ast.File{f}, nil)
	return err
}

// 核心行为：接口方法 pub → 大写；私有方法保持小写；实现/调用处同步还原。
func TestInterfaceMethodPub(t *testing.T) {
	src := `package main

type reader interface {
    pub open() string
    close()
}

type file struct{}
pub func (f file) open() string { return "x" }
func (f file) close() {}

var _ reader = file{}

func use(r reader) string { return r.open() }
func main() {}
`
	got := compileOK(t, "iface_pub.gx", src)
	containsAll(t, got,
		"Open() string",                   // 接口 pub 方法大写
		"close()",                         // 未 pub 的接口方法保持小写
		"func (f file) Open() string",     // 实现方法 pub → 大写
		"func (f file) close()",           // 实现方法未 pub → 保持小写
		"return r.Open()",                 // selector 调用还原
	)
	if err := ifacePubTypeCheck(t, got); err != nil {
		t.Errorf("产物中 file 应实现 reader 接口: %v\n---\n%s\n---", err, got)
	}
}

// 仅接口方法 pub、无同名 pub 实现：锁定「接口方法 pub 走 transformPub default
// 分支直接大写」这条主路径。若注入缺陷让 default 分支不再 upper，此测试必须变红
// （不能只靠同名 pub func 经 restoreRefs 兜底，否则主路径退化也被掩盖）。
func TestInterfaceMethodPubWithoutImpl(t *testing.T) {
	src := `package main

type reader interface {
    pub open() string
    pub close()
}
func main() {}
`
	got := compileOK(t, "iface_pub_noimpl.gx", src)
	containsAll(t, got, "Open() string", "Close()")
	if strings.Contains(got, "open() string") || strings.Contains(got, "close()") {
		t.Errorf("接口 pub 方法应大写，产物仍含小写：\n%s", got)
	}
}

// pub type + pub 方法组合：类型名与接口方法都大写。
func TestInterfacePubTypeAndMethods(t *testing.T) {
	src := `package main

pub type reader interface {
    pub open() string
    pub read(p []byte) (int, error)
}

type file struct{}
pub func (f file) open() string { return "x" }
pub func (f file) read(p []byte) (int, error) { return 0, nil }

var _ reader = file{}
func main() {}
`
	got := compileOK(t, "iface_pub_type.gx", src)
	containsAll(t, got,
		"type Reader interface",
		"Open() string",
		"Read(p []byte) (int, error)",
	)
	if err := ifacePubTypeCheck(t, got); err != nil {
		t.Errorf("产物中 file 应实现 Reader 接口: %v\n---\n%s\n---", err, got)
	}
}

// 导出表：ScanExports 应收集 interface 的 pub 方法与 pub 类型名；
// 未 pub 的方法不进表。跨模块调用方据此精确还原，不靠 upperFirst 猜测。
func TestInterfaceMethodPubScanExports(t *testing.T) {
	src := `package lib

pub type reader interface {
    pub open() string
    pub read(p []byte) (int, error)
    close()
}
`
	exports := ScanExports(src)
	for name, want := range map[string]string{
		"reader": "Reader",
		"open":   "Open",
		"read":   "Read",
	} {
		if got, ok := exports[name]; !ok || got != want {
			t.Errorf("导出表缺 %q→%q（实际 %q, ok=%v）; exports=%#v", name, want, got, ok, exports)
		}
	}
	if _, ok := exports["close"]; ok {
		t.Errorf("未 pub 的接口方法 close 不应进导出表; exports=%#v", exports)
	}
}

// 缺陷注入对照：若 pub 方法未被大写（如误删 default 分支），
// interface 声明的 open() 与实现的 Open() 不匹配 → go/types 断言失败。
func TestInterfaceMethodPubDefectGuard(t *testing.T) {
	src := `package iface_pub

type reader interface {
    Open() string
}
type file struct{}
func (f file) open() string { return "x" }
var _ reader = file{}
`
	if err := ifacePubTypeCheck(t, src); err == nil {
		t.Error("方法名不匹配时 go/types 应报「file 不实现 reader」，否则守卫失效")
	}
}
