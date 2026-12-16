package widgets

import (
	"testing"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
	"github.com/robertpanvip/gox-core/runtime/signal"
)

// 本测试验证 Input 焦点态实例化（见 gox-input-instance-audit.md）的验收标准：
// 两个 Input 实例各有独立的光标/选区/组字，切换焦点后旧框状态保留、不被覆盖。
// 旧实现用包级全局单例 + focusID 读时筛选——只有聚焦那个是「活的」，切框即丢状态。

func newInstanceInput(t *testing.T, id, value string) (*scene.Instance, *scene.Node, signal.Signal[string]) {
	t.Helper()
	v := signal.New(value)
	inp := Input(InputProps{
		Id: signal.New(id), Value: v, Placeholder: signal.New(""),
		Width: signal.New("200"), Tone: signal.New(""), Icon: signal.New(""),
		OnInput: BindInput(func(s string) { v(s) }),
	})
	box := findKind(inp.Root(), "input")
	return inp, box, v
}

// TestInputInstanceStateIsolation 验证光标/选区/组字按实例隔离，切焦点后旧框状态保留。
func TestInputInstanceStateIsolation(t *testing.T) {
	Blur()
	defer Blur()

	inpA, boxA, valA := newInstanceInput(t, "inst-A", "abcdef")
	_, boxB, _ := newInstanceInput(t, "inst-B", "0123456789")

	// --- 聚焦 A：设置光标=2、选区 [1,4]、组字串 ---
	Focus(boxA)
	inpA.Update()
	SetSelection(valA(), 1, 4) // A 选区 [1,4]，光标 head=4
	SetCaretColumn(valA(), 2)  // A 光标=2（清选区）
	InputPreedit(boxA, "ni")   // A 组字 "ni"

	stA := stateForID("inst-A")
	stB := stateForID("inst-B")
	if got := stA.CaretCol(); got != 2 {
		t.Fatalf("A 光标应为 2, got %d", got)
	}
	if got := stA.PreeditText(); got != "ni" {
		t.Fatalf("A 组字应为 ni, got %q", got)
	}

	// --- 聚焦 B：B 必须是全新独立状态，不能读到 A 的光标/组字 ---
	Focus(boxB)
	if got := stB.CaretCol(); got != 0 {
		t.Errorf("B 初始光标应为 0, got %d", got)
	}
	if got := stB.PreeditText(); got != "" {
		t.Errorf("B 初始组字应为空, got %q", got)
	}
	if stB.HasSelection() {
		t.Error("B 初始不应有选区")
	}
	// 在 B 上设置不同状态
	SetSelection("0123456789", 3, 7)
	SetPreeditOn(t, boxB, "hao")
	if got := stB.CaretCol(); got != 7 {
		t.Errorf("B 光标应为 7, got %d", got)
	}

	// --- 关键：切走 B 后，A 的状态必须原样保留（旧实现会在这里丢失）---
	if got := stA.CaretCol(); got != 2 {
		t.Errorf("切到 B 后 A 光标应仍为 2, got %d", got)
	}
	if got := stA.PreeditText(); got != "ni" {
		t.Errorf("切到 B 后 A 组字应仍为 ni, got %q", got)
	}

	// --- 切回 A：最新的焦点态 API 读到 A 自己保留的状态 ---
	Focus(boxA)
	inpA.Update()
	if got := CaretColumn(); got != 2 {
		t.Errorf("切回 A 后全局光标 API 应读到 A 的 2, got %d", got)
	}
	if got := focusState().PreeditText(); got != "ni" {
		t.Errorf("切回 A 后组字应读到 A 的 ni, got %q", got)
	}
	// B 的状态也不应被回切 A 影响
	if got := stB.CaretCol(); got != 7 {
		t.Errorf("切回 A 后 B 光标应仍为 7, got %d", got)
	}
}

// TestInputStateOfNodeTargetsInstance 验证带 node 的编辑命令作用于目标节点自己的 state，
// 即使该节点不是当前焦点，也不会写到别的实例。
func TestInputStateOfNodeTargetsInstance(t *testing.T) {
	Blur()
	defer Blur()

	_, boxA, valA := newInstanceInput(t, "target-A", "abcdef")
	_, boxB, _ := newInstanceInput(t, "target-B", "0123456789")

	// 聚焦 B
	Focus(boxB)
	// 给 A 实例显式定位光标到 2（A 此刻非焦点，直接通过其 state 定位）。
	stateOfNode(boxA).SetCaretColumn("abcdef", 2)
	// 直接对 A 节点下编辑命令（stateOfNode 应命中 A，而非当前的 B）
	InputCharAt(boxA, 'X')
	if got := valA(); got != "abXcdef" {
		t.Errorf("A 节点插入应作用于 A 的值, got %q", got)
	}
	stA := stateForID("target-A")
	stB := stateForID("target-B")
	if got := stA.CaretCol(); got != 3 {
		t.Errorf("A 光标应随插入移到 3, got %d", got)
	}
	if got := stB.CaretCol(); got != 0 {
		t.Errorf("B 状态不应被 A 的编辑改动, got %d", got)
	}
}

// SetPreeditOn 通过公共 API 给指定焦点输入框设置组字串。
func SetPreeditOn(t *testing.T, n *scene.Node, text string) {
	t.Helper()
	if !InputPreedit(n, text) {
		t.Fatalf("InputPreedit 未命中焦点输入框")
	}
}
