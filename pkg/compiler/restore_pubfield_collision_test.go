package compiler

import (
	"strings"
	"testing"
)

// 回归：与私有字段同名的 pub 方法（小写源码 + pub），其方法体内对该字段的
// selector 读（s.dir）以及构造时的复合字面量 key（&T{dir: ...}）不得被
// restoreRefs 误还原成导出名（s.Dir / T{Dir: ...}）。
//
// GX 靠首字母大小写区分 Go 可见性：小写源码 dir + pub 产出导出 Dir 方法，
// 而私有字段 dir 在 Go 里仍小写——两者在产物中不冲突。编译器必须按上下文
// 区分「pub 方法引用」与「同名字段访问」，否则生成代码编译失败。
func TestRestoreRefsPubMethodFieldCollision(t *testing.T) {
	src := `package probe

import Signal "github.com/robertpanvip/gox-core/runtime/signal"

type state struct {
	sig  dir   string
	     text  string
}

pub func newState(d string) *state {
	return &state{dir: Signal.new(d), text: d}
}

pub func (s *state) dir() string { return s.dir }
pub func (s *state) text() string { return s.text }
`
	out, err := Compile("probe.gx", src)
	if err != nil {
		t.Fatalf("编译失败: %v", err)
	}
	goSrc := out.GoSource
	for _, bad := range []string{
		"&state{Dir:",   // 复合字面量 key 被误还原
		"&state{Text:",  // 同上
		"return s.Dir",  // selector 字段读被误还原成导出方法
		"return s.Text", // 同上
	} {
		if strings.Contains(goSrc, bad) {
			t.Errorf("产物中出现了被误还原的私有字段引用 %q:\n%s", bad, goSrc)
		}
	}
	// 正确的产物应保留小写的构造 key 与字段读。
	for _, good := range []string{
		"&state{dir:",
		", text: d}",
		"return s.dir()", // sig 字段读改写为调用，保持小写
		"return s.text",
	} {
		if !strings.Contains(goSrc, good) {
			t.Errorf("产物中缺少正确的私有字段引用 %q:\n%s", good, goSrc)
		}
	}
	// 方法声明本身应被还原为导出名。
	if !strings.Contains(goSrc, "func (s *state) Dir()") {
		t.Errorf("pub 方法 dir 未被还原为 Dir:\n%s", goSrc)
	}
	if !strings.Contains(goSrc, "func (s *state) Text()") {
		t.Errorf("pub 方法 text 未被还原为 Text:\n%s", goSrc)
	}
}
