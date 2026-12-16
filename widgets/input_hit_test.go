package widgets

import (
	"testing"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
	"github.com/robertpanvip/gox-core/runtime/signal"
)

// hitTestInput 造一个受控 Input，返回场景根、input 容器节点、文本 span 节点。
// 文本 span 的 id 模拟渲染层字级命中回传的文本节点 nid。
func hitTestInput(t *testing.T, id, value string) (*scene.Instance, *scene.Node, *scene.Node) {
	t.Helper()
	inp := Input(InputProps{
		Id: signal.New(id), Value: signal.New(value),
		Placeholder: signal.New(""), Width: signal.New("240"),
		Tone: signal.New(""), Icon: signal.New(""),
	})
	root := inp.Root()
	box := findKind(root, "input")
	if box == nil {
		t.Fatal("Input 应渲染出 input 容器节点")
	}
	var textSpan *scene.Node
	var walk func(*scene.Node)
	walk = func(n *scene.Node) {
		if textSpan != nil || n == nil {
			return
		}
		if n.Kind == "span" {
			role, _ := n.Props["gx-role"].(string)
			if role != "caret-start" && role != "caret-end" && role == "" {
				textSpan = n
				return
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(box)
	if textSpan == nil {
		t.Fatal("Input 应渲染出文本 span 节点")
	}
	return inp, box, textSpan
}

// TestInputNodeAtHit_ResolvesOwnInstance 验证从命中的文本节点 id 沿父链上溯，
// 能反查回带 gx-input-id 的 Input 容器——这是字级命中反查实例的基础。
func TestInputNodeAtHit_ResolvesOwnInstance(t *testing.T) {
	inp, box, textSpan := hitTestInput(t, "hit-A", "hello")
	got := InputNodeAtHit(inp.Root(), textSpan.ID.String())
	if got != box {
		t.Fatalf("文本节点 id 应反查回自己的 Input 容器；got id=%v", got)
	}
}

// TestInputNodeAtHit_NoCrossBox 验证用 B 框的文本节点 id 在 A 框场景树里查不到 Input——
// 杜绝「点 B 框却改了 A 框光标」的跨框错配。
func TestInputNodeAtHit_NoCrossBox(t *testing.T) {
	inpA, _, _ := hitTestInput(t, "hit-A", "hello")
	_, _, spanB := hitTestInput(t, "hit-B", "world")
	got := InputNodeAtHit(inpA.Root(), spanB.ID.String())
	if got != nil {
		t.Fatalf("B 框文本节点 id 不应在 A 框树里命中任何 Input；got=%v", got)
	}
}

// TestApplyInputHit_CharIndexOverridesGeometry 验证字级命中列优先于几何估算：
// charIndex=3 时无论 X 给多大，光标都精准落在第 3 列。
func TestApplyInputHit_CharIndexOverridesGeometry(t *testing.T) {
	Blur()
	defer Blur()
	inp, box, span := hitTestInput(t, "hit-C", "abcdef")
	cmd := InputHitCommand{
		Kind: InputHitDown, HitNodeID: span.ID.String(),
		CharIndex: 3, X: 9999, Detail: 1,
	}
	if !ApplyInputHit(inp.Root(), cmd) {
		t.Fatal("命中 Input 应成功")
	}
	st := stateOfNode(box)
	if got := st.EffectiveCaret("abcdef"); got != 3 {
		t.Fatalf("字级命中 charIndex=3 应定位到第 3 列，实际 %d", got)
	}
	if got := focusToken(); got != "hit-C" {
		t.Fatalf("命中应聚焦目标 Input，focusToken=%q", got)
	}
}

// TestApplyInputHit_FallbackGeometry 验证 charIndex<0 时回退到几何命中（X 决定列）。
func TestApplyInputHit_FallbackGeometry(t *testing.T) {
	Blur()
	defer Blur()
	inp, box, span := hitTestInput(t, "hit-D", "hello")
	col := caretPickColumnState("hello", 10.0) // 取一个几何命中的具体列
	cmd := InputHitCommand{
		Kind: InputHitDown, HitNodeID: span.ID.String(),
		CharIndex: -1, X: 10.0, Detail: 1,
	}
	if !ApplyInputHit(inp.Root(), cmd) {
		t.Fatal("命中 Input 应成功")
	}
	st := stateOfNode(box)
	if got := st.EffectiveCaret("hello"); got != col {
		t.Fatalf("回退几何命中应定位到第 %d 列，实际 %d", col, got)
	}
}

// TestApplyInputHit_MoveExtendsSelection 验证 pointer_move 保留锚点、扩展选区。
func TestApplyInputHit_MoveExtendsSelection(t *testing.T) {
	Blur()
	defer Blur()
	inp, box, span := hitTestInput(t, "hit-E", "abcdefgh")
	if !ApplyInputHit(inp.Root(), InputHitCommand{
		Kind: InputHitDown, HitNodeID: span.ID.String(), CharIndex: 2, Detail: 1,
	}) {
		t.Fatal("down 应命中")
	}
	if !ApplyInputHit(inp.Root(), InputHitCommand{
		Kind: InputHitMove, HitNodeID: span.ID.String(), CharIndex: 6, Detail: 1,
	}) {
		t.Fatal("move 应命中")
	}
	st := stateOfNode(box)
	s, e := st.SelectionRange("abcdefgh")
	if s != 2 || e != 6 {
		t.Fatalf("拖拽应形成 [2,6) 选区，实际 [%d,%d)", s, e)
	}
}

// TestCaretFromCharIndex_WindowOffset 验证字级列叠加窗口起点换算成全文列。
func TestCaretFromCharIndex_WindowOffset(t *testing.T) {
	st := newInputState()
	st.SetWindowStart(10)
	// 可见子串从第 10 列开始，字级命中可见子串第 3 列 → 全文第 13 列。
	if got := st.CaretFromCharIndex("0123456789abcdefghij", 3); got != 13 {
		t.Fatalf("字级列应叠加窗口起点：期望 13，实际 %d", got)
	}
	// -1 表示未提供 → 回退信号。
	if got := st.CaretFromCharIndex("0123456789abcdefghij", -1); got != -1 {
		t.Fatalf("charIndex<0 应返回 -1 回退信号，实际 %d", got)
	}
}
