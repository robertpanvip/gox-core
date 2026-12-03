package scene

import (
	"strings"
	"testing"
)

// TestForKeyNonComparablePanics 验收评审 P1：For 的 key 函数返回切片等不可比较
// 类型时，必须给出明确诊断（而非 Go map 的晦涩 panic）。
func TestForKeyNonComparablePanics(t *testing.T) {
	f := NewFor(
		func() []any { return []any{[]int{1, 2}} },
		func(v any) any { return v }, // key 是 []int —— 不可比较
		func(v any) *Instance { return Render(Template{Ops: []Op{{Code: OpElem, Arg: "li"}, {Code: OpClose}}}) },
	)
	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("不可比较 key 应 panic")
		}
		msg := ""
		if s, ok := r.(string); ok {
			msg = s
		}
		if !strings.Contains(msg, "不可比较") || !strings.Contains(msg, "For 的 key") {
			t.Fatalf("应给出明确 GX 诊断, got=%v", r)
		}
	}()
	f.Resolve()
}

// TestForDuplicateKeyDiagnostic 验收评审 P1：重复 key 时 OnDuplicateKey 诊断钩子
// 被调用（每次 Resolve 至多一次），且列表不塌缩。
func TestForDuplicateKeyDiagnostic(t *testing.T) {
	old := OnDuplicateKey
	defer func() { OnDuplicateKey = old }()
	var dups []any
	OnDuplicateKey = func(k any) { dups = append(dups, k) }

	items := []any{"x", "x", "y", "y"}
	f := NewFor(
		func() []any { return items },
		func(v any) any { return v },
		func(v any) *Instance { return Render(Template{Ops: []Op{{Code: OpElem, Arg: "li"}, {Code: OpClose}}}) },
	)
	root := f.Resolve()
	if root == nil || len(root.Root().Children) != len(items) {
		t.Fatalf("重复 key 不应塌缩, got children=%d", func() int {
			if root == nil {
				return -1
			}
			return len(root.Root().Children)
		}())
	}
	if len(dups) != 1 {
		t.Fatalf("每次 Resolve 重复 key 诊断至多一次, got=%d", len(dups))
	}
	if dups[0] != "x" {
		t.Fatalf("诊断应报告首个重复 key x, got=%v", dups[0])
	}
}

// TestForNilKeyStillValid 守护：nil key（不可比较类型白名单中的合法值）不应 panic。
func TestForNilKeyStillValid(t *testing.T) {
	f := NewFor(
		func() []any { return []any{nil, nil} },
		func(v any) any { return v }, // key 为 nil
		func(v any) *Instance { return Render(Template{Ops: []Op{{Code: OpElem, Arg: "li"}, {Code: OpClose}}}) },
	)
	root := f.Resolve()
	if root == nil || len(root.Root().Children) != 2 {
		t.Fatal("nil key 应合法且保留 2 项")
	}
}
