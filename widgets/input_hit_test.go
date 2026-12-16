package widgets

import (
	"testing"

	scene "github.com/robertpanvip/gox-core/runtime/scene"
	"github.com/robertpanvip/gox-core/runtime/signal"
)

// resetInputWindow 清零包级窗口预算/容量，确保字级命中测试在「窗口起点=0」
// 的确定条件下运行（其它测试注入的 budget/cap 是包级全局，需显式隔离）。
func resetInputWindow(t *testing.T) {
	t.Helper()
	SetInputBudgetPx(0)
	SetInputWindowCap(0)
	t.Cleanup(func() {
		SetInputBudgetPx(0)
		SetInputWindowCap(0)
	})
}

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

// TestApplyInputHit_DoubleClickSelectsWord 双击选词：锚点落词首、光标落词尾，
// 与 Editor 的 SelectWord 语义一致（复用同一个 wordRunAt）。
func TestApplyInputHit_DoubleClickSelectsWord(t *testing.T) {
	resetInputWindow(t)
	Blur()
	defer Blur()
	inp, box, span := hitTestInput(t, "hit-dbl", "hello world foo")
	if !ApplyInputHit(inp.Root(), InputHitCommand{
		Kind: InputHitDown, HitNodeID: span.ID.String(),
		CharIndex: 8, Detail: 2, // 落在 world 的 'r' 上
	}) {
		t.Fatal("双击命中 Input 应成功")
	}
	st := stateOfNode(box)
	s, e := st.SelectionRange("hello world foo")
	if s != 6 || e != 11 {
		t.Fatalf("双击应选词 world=[6,11)，实际 [%d,%d)", s, e)
	}
}

// TestApplyInputHit_DoubleClickAtWordEdge 词尾空格上双击优先选左侧词，
// 与 Editor 的 wordRunAt 边界语义一致。
func TestApplyInputHit_DoubleClickAtWordEdge(t *testing.T) {
	resetInputWindow(t)
	Blur()
	defer Blur()
	inp, box, span := hitTestInput(t, "hit-edge", "hello world foo")
	if !ApplyInputHit(inp.Root(), InputHitCommand{
		Kind: InputHitDown, HitNodeID: span.ID.String(),
		CharIndex: 11, Detail: 2, // world 后的空格
	}) {
		t.Fatal("双击命中 Input 应成功")
	}
	st := stateOfNode(box)
	s, e := st.SelectionRange("hello world foo")
	if s != 6 || e != 11 {
		t.Fatalf("词尾空格双击应优先选左侧词 world=[6,11)，实际 [%d,%d)", s, e)
	}
}

// TestApplyInputHit_TripleClickSelectsAll 三击选行：单行 Input 无换行概念，
// "整行"即整个 value，等价全选；Detail>=3 一律按选行处理。
func TestApplyInputHit_TripleClickSelectsAll(t *testing.T) {
	resetInputWindow(t)
	Blur()
	defer Blur()
	inp, box, span := hitTestInput(t, "hit-triple", "hello world")
	for _, detail := range []int{3, 4} {
		if !ApplyInputHit(inp.Root(), InputHitCommand{
			Kind: InputHitDown, HitNodeID: span.ID.String(),
			CharIndex: 3, Detail: detail,
		}) {
			t.Fatalf("Detail=%d 命中 Input 应成功", detail)
		}
		st := stateOfNode(box)
		s, e := st.SelectionRange("hello world")
		if s != 0 || e != 11 {
			t.Fatalf("Detail=%d 应全选 [0,11)，实际 [%d,%d)", detail, s, e)
		}
	}
}

// TestApplyInputHit_NoFallbackOnNonInputHit（P1-A 回归）验证：新后端 HitProbed=true
// 且命中节点不是 Input（命中的是旁边的普通 Text）时，不得回退到当前焦点 Input——
// 否则"点普通文本却改了焦点输入框光标"是错误行为。老 wire（HitProbed=false）才回退。
func TestApplyInputHit_NoFallbackOnNonInputHit(t *testing.T) {
	resetInputWindow(t)
	Blur()
	defer Blur()

	// 聚焦 Input A，先定位一个已知光标列（=4）。
	inpA, boxA, _ := hitTestInput(t, "fallback-A", "abcdefgh")
	Focus(boxA)
	stA := stateOfNode(boxA)
	stA.SetCaretColumn("abcdefgh", 4)
	if got := stA.EffectiveCaret("abcdefgh"); got != 4 {
		t.Fatalf("前置：A 光标应为 4，实际 %d", got)
	}

	// 造一个"普通文本节点"（不在任何 Input 祖先链里），id=9999，挂到 A 的场景根下。
	plainText := &scene.Node{Kind: "span", ID: 9999, Text: "some label"}
	root := inpA.Root()
	root.Children = append(root.Children, plainText)

	// 场景 1：新后端命中普通 Text（HitProbed=true，HitNodeID=普通文本）→ 返回 false，
	// A 光标保持 4 不变。
	hit := InputHitCommand{
		Kind: InputHitDown, HitNodeID: "9999", CharIndex: 2,
		HitProbed: true, Detail: 1,
	}
	if ApplyInputHit(root, hit) {
		t.Fatal("命中普通 Text（HitProbed=true）不应消费为 Input 命中")
	}
	if got := stA.EffectiveCaret("abcdefgh"); got != 4 {
		t.Fatalf("命中普通 Text 后 A 光标应保持 4，实际 %d（错误回退焦点）", got)
	}

	// 场景 2：点击空白（HitProbed=true，HitNodeID 为空）→ 同样返回 false，不回退。
	blank := InputHitCommand{
		Kind: InputHitDown, HitNodeID: "", CharIndex: -1, X: 999,
		HitProbed: true, Detail: 1,
	}
	if ApplyInputHit(root, blank) {
		t.Fatal("点击空白（HitProbed=true）不应消费为 Input 命中")
	}
	if got := stA.EffectiveCaret("abcdefgh"); got != 4 {
		t.Fatalf("点击空白后 A 光标应保持 4，实际 %d（错误回退焦点）", got)
	}

	// 场景 3：老 wire（HitProbed=false，无 HitNodeID）→ 回退到焦点 A，列按几何/字级定位。
	oldWire := InputHitCommand{
		Kind: InputHitDown, HitNodeID: "", CharIndex: 6,
		HitProbed: false, Detail: 1,
	}
	if !ApplyInputHit(root, oldWire) {
		t.Fatal("老 wire（HitProbed=false）应回退到焦点 Input")
	}
	if got := stA.EffectiveCaret("abcdefgh"); got != 6 {
		t.Fatalf("老 wire 回退应定位 A 光标到 6，实际 %d", got)
	}
}

// TestApplyInputHit_TailBlankViaContainer（本轮核心回归）验证：点击文字尾部空白时，
// 字级命中失败（HitNodeID 空、CharIndex=-1），但命中 Input 容器（HitInputID 非空）——
// ApplyInputHit 应定位该 Input 并用 HitInputX 走几何列，超界 clamp 到 runeLen（末尾）。
// 这正是 HitProbed 改造引入的新边界：不能为了防误命中而牺牲尾部定位体验。
func TestApplyInputHit_TailBlankViaContainer(t *testing.T) {
	resetInputWindow(t)
	Blur()
	defer Blur()

	inp, box, _ := hitTestInput(t, "tail-A", "abcdefgh")
	root := inp.Root()
	st := stateOfNode(box)

	// 点击尾部空白：容器 A 命中，局部 x 远超文字宽度 → 几何列 clamp 到末尾 8。
	hit := InputHitCommand{
		Kind: InputHitDown, HitNodeID: "", CharIndex: -1,
		HitInputID: box.ID.String(), HitInputX: 1000,
		HitProbed: true, Detail: 1,
	}
	if !ApplyInputHit(root, hit) {
		t.Fatal("命中 Input 容器尾部空白应消费为 Input 命中")
	}
	if got := st.EffectiveCaret("abcdefgh"); got != 8 {
		t.Fatalf("尾部空白应定位到末尾 8，实际 %d", got)
	}

	// 容器命中 + 局部 x=0 → 列 0（点击内容区最左空白）。
	hit0 := InputHitCommand{
		Kind: InputHitDown, HitNodeID: "", CharIndex: -1,
		HitInputID: box.ID.String(), HitInputX: 0,
		HitProbed: true, Detail: 1,
	}
	if !ApplyInputHit(root, hit0) {
		t.Fatal("容器命中应消费为 Input 命中")
	}
	if got := st.EffectiveCaret("abcdefgh"); got != 0 {
		t.Fatalf("容器左缘空白应定位到列 0，实际 %d", got)
	}
}

// TestApplyInputHit_ContainerDragToBoundary 验证拖拽移动到文字外（仍在容器内）时，
// 选区能扩展到边界（clamp 到末尾），修复"拖到文字区域外无法继续扩展"的风险。
func TestApplyInputHit_ContainerDragToBoundary(t *testing.T) {
	resetInputWindow(t)
	Blur()
	defer Blur()

	inp, box, _ := hitTestInput(t, "drag-A", "abcdefgh")
	root := inp.Root()
	st := stateOfNode(box)
	st.SetCaretColumn("abcdefgh", 2)
	st.SetSelAnchor(-1)

	// pointer_move：容器命中，局部 x 超界 → 选区从锚点 2 扩展到末尾 8。
	move := InputHitCommand{
		Kind: InputHitMove, HitNodeID: "", CharIndex: -1,
		HitInputID: box.ID.String(), HitInputX: 1000,
		HitProbed: true, Detail: 1,
	}
	if !ApplyInputHit(root, move) {
		t.Fatal("拖拽容器命中应消费为 Input 命中")
	}
	s, e := st.SelectionRange("abcdefgh")
	if s != 2 || e != 8 {
		t.Fatalf("拖拽应扩展选区到 [2,8)，实际 [%d,%d)", s, e)
	}
}

// TestApplyInputHit_ContainerCrossBox 验证容器命中也不会跨框错配：
// 用 B 框容器 id 在 A 框树里查不到 Input，返回 false，不改 A 光标。
func TestApplyInputHit_ContainerCrossBox(t *testing.T) {
	resetInputWindow(t)
	Blur()
	defer Blur()

	inpA, boxA, _ := hitTestInput(t, "cross-A", "abcdefgh")
	_, boxB, _ := hitTestInput(t, "cross-B", "world")
	root := inpA.Root()
	stA := stateOfNode(boxA)
	stA.SetCaretColumn("abcdefgh", 3)

	// 容器 id 是 B 框的，但场景树是 A 的 → findByID 查不到 → 不回退（HitProbed=true）。
	if InputNodeByContainerID(root, boxB.ID.String()) != nil {
		t.Fatal("B 框容器 id 不应在 A 框树里命中")
	}
	hit := InputHitCommand{
		Kind: InputHitDown, HitNodeID: "", CharIndex: -1,
		HitInputID: boxB.ID.String(), HitInputX: 50,
		HitProbed: true, Detail: 1,
	}
	if ApplyInputHit(root, hit) {
		t.Fatal("跨框容器命中不应消费为 Input 命中")
	}
	if got := stA.EffectiveCaret("abcdefgh"); got != 3 {
		t.Fatalf("跨框命中不应改 A 光标，实际 %d", got)
	}
}

// TestApplyInputHit_CharIndexBeatsContainer 验证字级命中优先于容器几何列：
// 同时有 charIndex 与容器命中时，光标用字级列（3），不被几何 X 覆盖。
func TestApplyInputHit_CharIndexBeatsContainer(t *testing.T) {
	resetInputWindow(t)
	Blur()
	defer Blur()

	inp, box, _ := hitTestInput(t, "prio-A", "abcdefgh")
	st := stateOfNode(box)
	hit := InputHitCommand{
		Kind: InputHitDown, HitNodeID: box.ID.String(), CharIndex: 3,
		HitInputID: box.ID.String(), HitInputX: 1000,
		HitProbed: true, Detail: 1,
	}
	if !ApplyInputHit(inp.Root(), hit) {
		t.Fatal("字级命中应消费为 Input 命中")
	}
	if got := st.EffectiveCaret("abcdefgh"); got != 3 {
		t.Fatalf("字级 charIndex 应优先于容器几何列，实际 %d", got)
	}
}
