package compiler

import (
	"testing"
)

// TestBinderPubMarks 锁定 Binder 对 pub 修饰符的认识：
// Bind() 之后，符号表应立即带有 pub 声明的 IsPub/PubName 镜像，
// 且 struct pub 字段、interface pub 方法都能按声明位置查到绑定。
// 这些是 restoreRefs 走「符号表单一权威」判断的地基，不能被 names 兜底掩盖。
func TestBinderPubMarks(t *testing.T) {
	src := `package main
pub func greet() {}
pub var url = "x"
pub const size = 3
pub type point struct {
	pub x int
	y int
}
type reader interface { pub open() }
pub sig count = 0
func main() {}
`
	toks := New(src).AllTokens()
	b := Bind(toks)

	// 期望：名字 → (导出名, 是否 pub)
	want := map[string]struct {
		up    string
		isPub bool
	}{
		"greet": {"Greet", true},
		"url":   {"Url", true},
		"size":  {"Size", true},
		"point": {"Point", true},
		"x":     {"X", true}, // struct pub 字段
		"open":  {"Open", true},
		"count": {"Count", true},
	}
	seen := map[string]bool{}
	for _, bd := range b.AllBindings() {
		exp, ok := want[bd.Name]
		if !ok {
			continue
		}
		seen[bd.Name] = true
		if bd.IsPub != exp.isPub || bd.PubName != exp.up {
			t.Errorf("%s: IsPub=%v PubName=%q, want IsPub=%v PubName=%q",
				bd.Name, bd.IsPub, bd.PubName, exp.isPub, exp.up)
		}
	}
	for name := range want {
		if !seen[name] {
			t.Errorf("绑定 %q 未被登记/回填（Binder 未认识该 pub 声明）", name)
		}
	}

	// 私有字段 y 不应被标为 pub（确认 pub 没有泄漏到非 pub 声明）。
	for _, bd := range b.AllBindings() {
		if bd.Name == "y" {
			if bd.IsPub || bd.PubName != "" {
				t.Errorf("私有字段 y 被误标 pub: IsPub=%v PubName=%q", bd.IsPub, bd.PubName)
			}
		}
	}
}

// TestBinderPubFieldIsRealName 确认 `pub x int` 登记的是字段名 x，
// 而不是把修饰符 pub 误登记成字段（structFieldIdxs 的修复点）。
func TestBinderPubFieldIsRealName(t *testing.T) {
	src := `package main
type point struct {
	pub x int
	y int
}
func main() {}
`
	toks := New(src).AllTokens()
	b := Bind(toks)
	for _, bd := range b.AllBindings() {
		if bd.Name == "pub" && bd.Kind == BkField {
			t.Error("修饰符 pub 被误登记为字段名（structFieldIdxs 未跳过 pub）")
		}
		if bd.Name == "x" && bd.Kind == BkField && bd.IsPub {
			return // 正确：x 是 pub 字段
		}
	}
	t.Error("未找到 pub 字段 x 的绑定")
}
