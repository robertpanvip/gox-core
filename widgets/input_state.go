// input_state.gx — Input 实例级编辑焦点态 + 注册表（GX 权威源）。
//
// 设计背景（见 gox-input-instance-audit.md）：
// 旧实现把 caretCol/caretPinned/preeditText/selAnchor/windowStart 放在包级全局，
// 渲染层用 focusID 做「读时筛选」——能显示多个输入框，但只有聚焦那个的焦点态是活的，
// 切换焦点时旧框状态被新框覆盖、不再保留。
//
// 本文件把这份「焦点态」搬进与 gx-input-id 一一绑定的 InputState：
//   - 每个 Input 实例通过 stateForID(id) 拿到自己的 state，渲染 getter 读自己的 state；
//   - 编辑命令通过 stateOfNode(n) 作用于目标节点对应实例的 state；
//   - 全局只保留 focusToken（谁聚焦）、blinkOn、宽度/窗口配置（装配层测量配置）。
//
// 关键边界：文本权威仍在业务 value（props.Value / n.Props["value"]）。
// InputState 只存「光标/选区/组字/窗口锁定」这些编辑过程态，不复制全文——
// 因此不存在 TextModel <-> value 的双向同步。编辑原语输入 (text string, st)，
// 输出 (next string)，再把 next 交回业务回写；state 只更新光标/选区等整数态。
//
// 响应式：struct 的 sig 字段读 s.caretCol 建立依赖、写 s.caretCol = v 触发重绘，
// 与原全局 sig 完全等价。widgets.gx 侧以 st.Xxx() 方法调用。
package widgets

import (
	"fmt"
	"sync"

	Signal "github.com/robertpanvip/gox-core/runtime/signal"
	scene "github.com/robertpanvip/gox-core/runtime/scene"
)

// InputState 是单个 Input 实例的编辑焦点态。与 gx-input-id 一一绑定。
 type InputState struct {
	 caretCol       Signal.Signal[int]    // 光标 rune 列
	 caretPinned    Signal.Signal[bool]   // 光标是否显式定位；false 时跟随文本末尾
	 preeditText    Signal.Signal[string] // IME 组字预览（未上屏）
	 preeditSelStart Signal.Signal[int]   // preedit 内部候选选中起点（rune）；-1 无
	 preeditSelEnd   Signal.Signal[int]   // preedit 内部候选选中终点（rune）；-1 无
	 selAnchor      Signal.Signal[int]    // 选区锚点列；-1 表示无选区
	 windowStart    Signal.Signal[int]    // 拖选锁定的窗口起始 rune 列；-1 表示不覆盖

	undoStack []p_InputEditSnapshot // 撤销栈：编辑前快照（含历史文本副本）
	redoStack []p_InputEditSnapshot // 重做栈
}

// InputEditSnapshot 是一次编辑前的完整快照。文本权威在业务 value，InputState
// 自身不持有当前文本，故撤销快照必须存一份历史文本副本（与 Editor 的 undoStack
// 存历史 Doc 根同理）。撤销时把 Text 经 dispatchText 回写业务，再把光标/选区/组字
// 恢复到快照值——不产生第二个文本权威。
type p_InputEditSnapshot struct {
	 Text        string
	 Caret       int  // 编辑前的生效光标列（EffectiveCaret）
	 SelAnchor   int  // 编辑前的选区锚点；-1 无选区
	 CaretPinned bool // 编辑前光标是否显式定位
}

func newInputState() *InputState {
	return &InputState{
		caretCol:Signal.New(0),
		caretPinned:Signal.New(false),
		preeditText:Signal.New(""),
		preeditSelStart:Signal.New(-1),
		preeditSelEnd:Signal.New(-1),
		selAnchor:Signal.New(-1),
		windowStart:Signal.New(-1),
	}
}

// ---- 注册表：gx-input-id -> *InputState ----

var (
	inputStatesMu sync.RWMutex
	inputStates   = map[string]*InputState{}
)

// stateForID 返回 id 对应实例的 state，不存在则惰性创建。
// 因为 gx-input-id 跨组件重建稳定，state 也会跨重建保留——这正是实例化的目标。
func stateForID(id string) *InputState {
	inputStatesMu.RLock()
	s, ok := inputStates[id]
	inputStatesMu.RUnlock()
	if ok {
		return s
	}
	inputStatesMu.Lock()
	defer inputStatesMu.Unlock()
	if s2, ok2 := inputStates[id]; ok2 {
		return s2
	}
	s = newInputState()
	inputStates[id] = s
	return s
}

// focusedState 返回当前聚焦输入框的 state；无焦点时返回 nil。
// 读 focusToken()（signal）会建立依赖——焦点切换时订阅了焦点态的 getter 会重算。
func focusedState() *InputState {
	id := focusToken()
	if id == "" {
		return nil
	}
	return stateForID(id)
}

// stateOfNode 返回节点 gx-input-id 对应的 state；非输入框或取不到 id 时 nil。
func stateOfNode(n *scene.Node) *InputState {
	if n == nil || n.Props == nil {
		return nil
	}
	v, ok := n.Props["gx-input-id"]
	if !ok {
		return nil
	}
	return stateForID(fmt.Sprint(v))
}

var fallbackInputState = newInputState()

// focusState 返回当前聚焦实例的 state；无焦点时返回一个稳定的默认 state。
// 供「无 node 参数的全局 API / 辅助函数」使用：这些函数在语义上本就作用于
// 当前焦点输入框。无焦点时仍需一个持久 state——因为大量既有测试/装配层在无焦点
// 场景下连续调用 SetSelection→SelectionRange 这类全局 API，若每次新建会导致状态
// 丢失；但也不入库，不污染任何真实实例。
func focusState() *InputState {
	if s := focusedState(); s != nil {
		return s
	}
	return fallbackInputState
}

// ---- 焦点态字段访问（GX 侧经此读写，保持响应式）----

 func (s *InputState) CaretCol() int             { return s.caretCol() }
 func (s *InputState) SetCaretCol(v int)         { s.caretCol(v) }
 func (s *InputState) CaretPinned() bool         { return s.caretPinned() }
 func (s *InputState) SetCaretPinned(v bool)     { s.caretPinned(v) }
 func (s *InputState) PreeditText() string       { return s.preeditText() }
 func (s *InputState) SetPreeditText(v string)   { s.preeditText(v) }
 func (s *InputState) SetPreedit(v string) {
	s.preeditText(v)
	s.preeditSelStart(-1)
	s.preeditSelEnd(-1)
}
// SetPreeditRange 更新组字串及其内部候选选中区间（rune，开区间；-1 无）。
 func (s *InputState) SetPreeditRange(v string, selStart, selEnd int) {
	s.preeditText(v)
	s.preeditSelStart(selStart)
	s.preeditSelEnd(selEnd)
}
// PreeditSel 返回 preedit 内部候选选中区间（rune），-1 表示无。
 func (s *InputState) PreeditSel() (int, int) { return s.preeditSelStart(), s.preeditSelEnd() }
 func (s *InputState) SelAnchor() int            { return s.selAnchor() }
 func (s *InputState) SetSelAnchor(v int)        { s.selAnchor(v) }
 func (s *InputState) WindowStart() int          { return s.windowStart() }
 func (s *InputState) SetWindowStart(v int)      { s.windowStart(v) }

// resetOnFocus 在切换到不同输入框时重置「新选中实例」的瞬时焦点态。
// 注意：旧实例的状态不在这里清零——它保留在自己的 state 里，切回时自然恢复。
func (s *InputState) resetOnFocus() {
	s.preeditText("")
	s.preeditSelStart(-1)
	s.preeditSelEnd(-1)
	s.caretPinned(false)
	s.selAnchor(-1)
	s.windowStart(-1)
}

 func (s *InputState) ClearPreedit() {
	s.preeditText("")
	s.preeditSelStart(-1)
	s.preeditSelEnd(-1)
}
 func (s *InputState) ClearSelection() { s.selAnchor(-1) }

// ---- 焦点态派生的纯计算（从 widgets.gx 搬来，参数显式带 state）----

func clampCaretState(text string, col int) int {
	n := len([]rune(text))
	if col < 0 {
		return 0
	}
	if col > n {
		return n
	}
	return col
}

// EffectiveCaret 返回当前生效的光标列：未显式定位时跟随文本末尾。
 func (s *InputState) EffectiveCaret(text string) int {
	if !s.caretPinned() {
		return len([]rune(text))
	}
	return clampCaretState(text, s.caretCol())
}

 func (s *InputState) HasSelection() bool { return s.selAnchor() >= 0 }

// SelectionRange 返回选区 [start,end) rune 区间（左小右大）。
 func (s *InputState) SelectionRange(text string) (start, end int) {
	head := s.EffectiveCaret(text)
	a := s.selAnchor()
	if a < 0 {
		return head, head
	}
	a = clampCaretState(text, a)
	if a <= head {
		return a, head
	}
	return head, a
}

 func (s *InputState) SelectionRangeProp(text string) string {
	st, en := s.SelectionRange(text)
	if en <= st {
		return ""
	}
	return fmt.Sprintf("%d:%d", st, en)
}

 func (s *InputState) SelectedText(text string) string {
	st, en := s.SelectionRange(text)
	if en <= st {
		return ""
	}
	rs := []rune(text)
	return string(rs[st:en])
}

// SetSelection 设置选区锚点与光标列（clamp 到文本范围）。
 func (s *InputState) SetSelection(text string, anchor, head int) {
	s.caretCol(clampCaretState(text, head))
	s.selAnchor(clampCaretState(text, anchor))
	s.caretPinned(true)
}

 func (s *InputState) SelectAll(text string) {
	Signal.Batch(func() {
		s.selAnchor(0)
		s.caretCol(len([]rune(text)))
		s.caretPinned(true)
	})
}

 func (s *InputState) SetCaretColumn(text string, col int) {
	s.caretCol(clampCaretState(text, col))
	s.selAnchor(-1)
	s.caretPinned(true)
}

 func (s *InputState) UnpinCaret() { s.caretPinned(false) }

// ---- 窗口相关计算依赖装配层注入的配置（保留包级全局，见审计 §1.2）----
// 这些函数从 widgets.gx 搬来，逻辑不变，只是把 effectiveCaret / windowStart 改为
// 显式读 state。宽度/预算配置仍是包级 sig（测量配置，非焦点态）。

func caretRunePxState(r rune) float64 {
	if w, ok := inputRuneW()[r]; ok && w > 0 {
		return w
	}
	// 全角判断走共享口径（text_editing.gx 的 runeCellCount），不再各自复制一份。
	if runeCellCount(r) == 2 {
		return inputWideW()
	}
	return inputNarrowW()
}

func caretPrefixWidthState(text string, col int) float64 {
	rs := []rune(text)
	if col > len(rs) {
		col = len(rs)
	}
	acc := 0.0
	for i := 0; i < col; i += 1 {
		acc += caretRunePxState(rs[i])
	}
	return acc
}

func caretLeftPxState(s *InputState, value string) float64 {
	n := s.EffectiveCaret(value)
	return caretPrefixWidthState(value, n)
}

 func (s *InputState) CaretLeftPx(value string) float64 { return caretLeftPxState(s, value) }

// WindowBounds 计算当前 rune 窗口 [start,end)（逻辑搬自 widgets.gx inputWindowBounds）。
 func (s *InputState) WindowBounds(value string) (start, end int) {
	rs := []rune(value)
	n := len(rs)
	if ov := s.windowStart(); ov >= 0 {
		return windowBoundsFromStartState(rs, ov)
	}
	if budget := inputBudgetPx(); budget > 0 {
		return windowBoundsByBudgetState(rs, s.EffectiveCaret(value), budget)
	}
	capN := inputWindowCap()
	if capN <= 0 || n <= capN {
		return 0, n
	}
	caret := s.EffectiveCaret(value)
	start = caret - capN + 3
	if start < 0 {
		start = 0
	}
	if start > n-capN {
		start = n - capN
	}
	end = start + capN
	if end > n {
		end = n
	}
	return start, end
}

func windowBoundsByBudgetState(rs []rune, caret int, budget float64) (start, end int) {
	n := len(rs)
	if n == 0 {
		return 0, 0
	}
	if caret < 0 {
		caret = 0
	}
	if caret > n {
		caret = n
	}
	prefix := make([]float64, n+1)
	for i, r := range rs {
		prefix[i+1] = prefix[i] + caretRunePxState(r)
	}
	end = n
	start = 0
	for start < end && prefix[end]-prefix[start] > budget {
		start += 1
	}
	if caret < start {
		start = caret
		end = caret
		for end < n && prefix[end+1]-prefix[start] <= budget {
			end += 1
		}
	}
	return start, end
}

func windowBoundsFromStartState(rs []rune, start int) (int, int) {
	n := len(rs)
	if n == 0 {
		return 0, 0
	}
	if start < 0 {
		start = 0
	}
	if start > n-1 {
		start = n - 1
	}
	if budget := inputBudgetPx(); budget > 0 {
		prefix := make([]float64, n+1)
		for i, r := range rs {
			prefix[i+1] = prefix[i] + caretRunePxState(r)
		}
		end := start + 1
		for end < n && prefix[end+1]-prefix[start] <= budget {
			end += 1
		}
		return start, end
	}
	capN := inputWindowCap()
	if capN <= 0 {
		return start, n
	}
	end := start + capN
	if end > n {
		end = n
	}
	return start, end
}

func windowTailStartState(rs []rune) int {
	n := len(rs)
	if n == 0 {
		return 0
	}
	if budget := inputBudgetPx(); budget > 0 {
		prefix := make([]float64, n+1)
		for i, r := range rs {
			prefix[i+1] = prefix[i] + caretRunePxState(r)
		}
		start := n
		for start > 0 && prefix[n]-prefix[start-1] <= budget {
			start -= 1
		}
		return start
	}
	capN := inputWindowCap()
	if capN > 0 && n > capN {
		return n - capN
	}
	return 0
}

 func (s *InputState) WindowedText(value string) string {
	st, en := s.WindowBounds(value)
	return string([]rune(value)[st:en])
}

 func (s *InputState) WindowedCaretPx(value string) float64 {
	st, _ := s.WindowBounds(value)
	return caretPrefixWidthState(value, s.EffectiveCaret(value)) - caretPrefixWidthState(value, st)
}

 func (s *InputState) WindowedSelRange(value string) string {
	gs, ge := s.SelectionRange(value)
	if ge <= gs {
		return ""
	}
	st, en := s.WindowBounds(value)
	a, b := gs-st, ge-st
	if a < 0 {
		a = 0
	}
	if b > en-st {
		b = en - st
	}
	if b <= a {
		return ""
	}
	return fmt.Sprintf("%d:%d", a, b)
}

// ScrollSelectionWindow 在拖选过程中按 dir 平移窗口，选区 head 延伸到新暴露的一端。
 func (s *InputState) ScrollSelectionWindow(text string, dir, step int) bool {
	rs := []rune(text)
	n := len(rs)
	if n == 0 || step <= 0 {
		return false
	}
	oldStart := s.WindowBoundsStartOnly(text)
	start := oldStart
	if dir < 0 {
		start -= step
		if start < 0 {
			start = 0
		}
	} else {
		start += step
		maxStart := windowTailStartState(rs)
		if start > maxStart {
			start = maxStart
		}
	}
	if start == oldStart {
		return false
	}
	s.windowStart(start)
	newStart, newEnd := windowBoundsFromStartState(rs, start)
	a := s.selAnchor()
	if a < 0 {
		a = oldStart
	}
	head := newEnd - 1
	if dir < 0 {
		head = newStart
	}
	s.caretCol(clampCaretState(text, head))
	s.selAnchor(clampCaretState(text, a))
	s.caretPinned(true)
	return true
}

// WindowBoundsStartOnly 返回窗口起始列（等价 InputWindowStart）。
 func (s *InputState) WindowBoundsStartOnly(value string) int {
	st, _ := s.WindowBounds(value)
	return st
}

// caretPickColumnState 是 caretPrefixWidthState 的逆：给定行内 x 像素，返回最近 rune 边界。
func caretPickColumnState(text string, x float64) int {
	if x <= 0 {
		return 0
	}
	acc := 0.0
	rs := []rune(text)
	for i, r := range rs {
		w := caretRunePxState(r)
		if x < acc+w/2 {
			return i
		}
		acc += w
	}
	return len(rs)
}

// CaretPickGlobal 把「相对可见窗口起点」的 x 像素换算为全文 rune 列。
 func (s *InputState) CaretPickGlobal(text string, localX float64) int {
	st, _ := s.WindowBounds(text)
	sub := string([]rune(text)[st:])
	return clampCaretState(text, st+caretPickColumnState(sub, localX))
}

// CaretFromCharIndex 把渲染层字级命中的行内 rune 列换算为全文 rune 列。
// charIndex 是渲染层 cluster 表对「当前可见子串」二分出的 rune 列，故需加窗口起点。
// charIndex < 0 表示未提供，返回 -1 让调用方回退几何命中（caretPickGlobal）。
 func (s *InputState) CaretFromCharIndex(value string, charIndex int) int {
	if charIndex < 0 {
		return -1
	}
	st, _ := s.WindowBounds(value)
	return clampCaretState(value, st+charIndex)
}

// ---- 撤销 / 重做（与 EditorState 同构的状态机）----

// snapshotEdit 捕获编辑前的快照。beforeText 为编辑前的完整文本，由调用方传入
// （文本权威在业务 value，InputState 自身不存当前文本）；光标/选区/组字取自 state。
func (s *InputState) snapshotEdit(beforeText string) p_InputEditSnapshot {
	return p_InputEditSnapshot{
		Text:        beforeText,
		Caret:       s.EffectiveCaret(beforeText),
		SelAnchor:   s.selAnchor(),
		CaretPinned: s.caretPinned(),
	}
}

// pushUndo 在一次文本变更前调用：把编辑前快照压入撤销栈，并清空重做栈
// （新分支历史，与 EditorState.pushUndo 一致）。
 func (s *InputState) PushUndo(beforeText string) {
	s.undoStack = append(s.undoStack, s.snapshotEdit(beforeText))
	s.redoStack = nil
}

// canUndo / canRedo 供装配层查询按钮可用态。
 func (s *InputState) CanUndo() bool { return len(s.undoStack) > 0 }
 func (s *InputState) CanRedo() bool { return len(s.redoStack) > 0 }

// peekUndo / peekRedo 窥视栈顶快照但不改栈。
// 分两段（peek → 回写文本 → commit）是为了保证「文本回写成功后才推进历史」：
// dispatchText 可能失败（节点无 onInput handler），失败时历史栈保持原样。
 func (s *InputState) PeekUndo() (snap p_InputEditSnapshot, ok bool) {
	if len(s.undoStack) == 0 {
		return snap, false
	}
	return s.undoStack[len(s.undoStack)-1], true
}
 func (s *InputState) PeekRedo() (snap p_InputEditSnapshot, ok bool) {
	if len(s.redoStack) == 0 {
		return snap, false
	}
	return s.redoStack[len(s.redoStack)-1], true
}

// commitUndo / commitRedo 在文本回写成功后推进历史栈。
// currentText 必须是回写发生前读取的文本（压入对方栈的快照）。
 func (s *InputState) CommitUndo(currentText string) {
	n := len(s.undoStack) - 1
	s.undoStack = s.undoStack[:n]
	s.redoStack = append(s.redoStack, s.snapshotEdit(currentText))
}
 func (s *InputState) CommitRedo(currentText string) {
	n := len(s.redoStack) - 1
	s.redoStack = s.redoStack[:n]
	s.undoStack = append(s.undoStack, s.snapshotEdit(currentText))
}

// restoreEdit 把光标/选区/组字恢复到快照值。文本本身由调用方经 dispatchText 回写。
// 撤销后组字态清空（未上屏预览不参与历史），窗口锁定解除恢复正常跟随。
 func (s *InputState) RestoreEdit(snap p_InputEditSnapshot) {
	s.caretCol(snap.Caret)
	s.caretPinned(snap.CaretPinned)
	s.selAnchor(snap.SelAnchor)
	s.preeditText("")
	s.preeditSelStart(-1)
	s.preeditSelEnd(-1)
	s.windowStart(-1)
}
