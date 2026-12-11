package compiler

import (
	"strings"
	"testing"
)

// 回归：外部包里恰好与链式方法同名的小写函数（如 strings.join）不得被
// hasChainMethodCalls 误判为集合链式调用。否则会触发全局 []T→list.List[T]
// 提升，把 `[]rune(s)` 这类类型转换改成非法的 `list.List[rune](s)`。
func TestImportPkgCallNotChainMethod(t *testing.T) {
	src := `package probe

import "strings"

func joinLines(ls []string) string { return strings.join(ls, "\n") }
func runes(s string) []rune { return []rune(s) }
`
	res, err := Compile("probe.gx", src)
	if err != nil {
		t.Fatalf("编译失败: %v", err)
	}
	got := res.GoSource
	if strings.Contains(got, "list2.") || strings.Contains(got, "list.List") {
		t.Errorf("外部包 strings.join 被误判为链式方法，触发了非法集合提升:\n%s", got)
	}
	// strings.join 是外部包函数，源码小写书写由 transformExternal 还原为 Join。
	if !strings.Contains(got, "strings.Join(") {
		t.Errorf("strings.join 未被还原为 strings.Join:\n%s", got)
	}
	// []rune(s) 类型转换必须保持原生切片。
	if !strings.Contains(got, "[]rune(s)") {
		t.Errorf("[]rune(s) 被错误提升:\n%s", got)
	}
}
