package widgets

// connected_editor.go — 自接管的编辑器输入控制器（"预制好，直接用"）。
//
// 目标：像 Web 组件一样，使用方只声明编辑器 + 挂 onChange/onRun 回调，
// 键盘 / IME / 剪贴板 / 光标匹配 / 点击定位 全部内部完成，app 侧零命中代码。
//
// 分层（复用现有能力，不重写编辑内核）：
//   - 文本编辑语义：复用 ApplyTextCommand（与单行 Input 共用同一份）；
//   - 光标/选区状态、PickColumn、移动/选词/换行：全部在 EditorState；
//   - 点击定位（Web 事件委托语义）：父容器收到点击 → 用后端提供的行盒
//     （含 data-line）按坐标找到真实被点中的 gx-editor-row → 行号，列用
//     PickColumn。core 不依赖后端/渲染树，行盒由注入的 LineBoxProvider 提供。
//
// 依赖方向：core 只认 LineBox 这个中立结构，后端把 DebugAllBoxes 转成它即可。

// LineBox 是一个"行"的布局盒（后端无关），字段对齐渲染端的命中盒快照。
// Line 来自行 div 的 data-line（真实文档行号，虚拟滚动下不等于可见序号）。
type LineBox struct {
	Line int     // 文档行号（data-line）
	X    float64 // 行盒左上角屏幕坐标
	Y    float64
	W    float64
	H    float64
}

// LineBoxProvider 由渲染/装配层注入，返回当前帧的行盒快照。
// 单次注入，之后控制器每次点击自己取，app 不再写命中代码。
type LineBoxProvider func() []LineBox

// EditorChange 是文本变化回调，语义对齐 Web 的 onChange/onInput。
type EditorChange func(text string)

// EditorCommand 是交给控制器处理的编辑器输入动作（后端事件转来的中立命令）。
// 文本编辑命令复用 TextCommand；这里额外收 pointer / 移动 / run 这些编辑器特有动作。
type EditorCommand struct {
	Kind string // 见 EditorCmd* 常量

	// 文本命令字段（Kind=TextCommand 时有效，直接透传给 ApplyTextCommand）
	TextCommand TextCommand

	// pointer_down / pointer_move / pointer_up
	X, Y   float64
	Detail int // 连击计数：1=单击定位 2=选词 3=选行
	Shift  bool

	// 移动命令（方向键 / Home / End / 按词移动）
	DLine, DCol int
	WordDir     int
	Home, End   bool
}

const (
	EditorCmdText       = "text"        // 文本编辑命令 → ApplyTextCommand
	EditorCmdPointer    = "pointer"     // 点击定位（委托命中）
	EditorCmdPointerSel = "pointer_sel" // 拖拽扩展选区
	EditorCmdMove       = "move"        // 相对移动（方向键）
	EditorCmdMoveWord   = "move_word"   // 按词移动（Ctrl+方向）
	EditorCmdHome       = "home"
	EditorCmdEnd        = "end"
	EditorCmdNewline    = "newline" // Enter 换行
	EditorCmdTab        = "tab"     // Tab 缩进
	EditorCmdRun        = "run"     // Ctrl+Enter 运行（应用回调）
)

// ConnectedEditor 把编辑器状态 + 输入语义 + 命中 + 回调封装成一个"直接用"的对象。
// 使用方：
//
//	ed := NewConnectedEditor(src, lineBoxes, env)
//	ed.SetOnChange(func(s string) { /* 文本变了 */ })
//	ed.SetOnRun(func() { /* Ctrl+Enter */ })
//	// 渲染：widgets.Editor(ed.State())
//	// 事件：win.SetDispatcher(func(ev rb.InputEvent) { ed.OnEvent(...) })
type ConnectedEditor struct {
	state    *EditorState
	boxes    LineBoxProvider
	env      TextCommandEnv
	onChange EditorChange
	onRun    func()
	lastText string
}

// NewConnectedEditor 创建自接管编辑器。boxes / env 可为 nil（无点击定位 / 无剪贴板）。
func NewConnectedEditor(source string, boxes LineBoxProvider, env TextCommandEnv) *ConnectedEditor {
	st := NewEditorState(source)
	return &ConnectedEditor{state: st, boxes: boxes, env: env, lastText: st.Text()}
}

// NewConnectedEditorWithState 包住一个已有的 EditorState（如组件库全局 ui.Ed()），
// 让 ConnectedEditor 与场景树渲染的是同一份状态。用于装配层把现有编辑器接入自接管控制器。
func NewConnectedEditorWithState(st *EditorState, boxes LineBoxProvider, env TextCommandEnv) *ConnectedEditor {
	if st == nil {
		st = NewEditorState("")
	}
	return &ConnectedEditor{state: st, boxes: boxes, env: env, lastText: st.Text()}
}

// State 返回底层编辑器状态，供 widgets.Editor(st) 渲染。
func (e *ConnectedEditor) State() *EditorState { return e.state }

func (e *ConnectedEditor) SetOnChange(fn EditorChange) { e.onChange = fn }
func (e *ConnectedEditor) SetOnRun(fn func())          { e.onRun = fn }

// OnEvent 处理一条编辑器动作命令，返回是否消费。所有输入都走这一个入口。
func (e *ConnectedEditor) OnEvent(cmd EditorCommand) bool {
	consumed := false
	switch cmd.Kind {
	case EditorCmdText:
		consumed = ApplyTextCommand(e.state, cmd.TextCommand, e.env)
	case EditorCmdPointer:
		consumed = e.onPointer(cmd, false)
	case EditorCmdPointerSel:
		consumed = e.onPointer(cmd, true)
	case EditorCmdMove:
		e.state.MoveEx(cmd.DLine, cmd.DCol, cmd.Shift)
		consumed = true
	case EditorCmdMoveWord:
		e.state.MoveWord(cmd.WordDir, cmd.Shift)
		consumed = true
	case EditorCmdHome:
		e.state.KeyHome(cmd.Shift)
		consumed = true
	case EditorCmdEnd:
		e.state.KeyEnd(cmd.Shift)
		consumed = true
	case EditorCmdNewline:
		e.state.Newline()
		consumed = true
	case EditorCmdTab:
		e.state.Insert("\t")
		consumed = true
	case EditorCmdRun:
		if e.onRun != nil {
			e.onRun()
		}
		consumed = true
	}
	e.flushChange()
	return consumed
}

// onPointer 实现事件委托命中：按坐标在行盒里找真实被点中的 gx-editor-row，
// 行号取 data-line，列用 PickColumn。2 击选词、3 击选行。
func (e *ConnectedEditor) onPointer(cmd EditorCommand, extend bool) bool {
	if e.boxes == nil {
		return false
	}
	line, col, ok := HitTestLineBox(e.boxes(), cmd.X, cmd.Y, e.state)
	if !ok {
		return false
	}
	switch {
	case cmd.Detail >= 3:
		e.state.SelectLine(line)
	case cmd.Detail == 2:
		e.state.SelectWord(line, col)
	default:
		if extend {
			e.state.ExtendTo(line, col)
		} else {
			e.state.SetCursor(line, col)
		}
	}
	return true
}

// HitTestLineBox 是纯函数：在一组行盒里找包含 (x,y) 且面积最小的行
// （对应 Web 事件委托里"真实点击目标是最内层元素"），用 PickColumn 换算列。
// 行内行号槽宽度 50（42 gutter + 8 gap），点行号区等价列 0。
func HitTestLineBox(boxes []LineBox, x, y float64, st *EditorState) (line, col int, ok bool) {
	const gutterPx = 50.0
	best := -1
	bestArea := 0.0
	for i, b := range boxes {
		if b.H <= 0 || b.W <= 0 {
			continue
		}
		if x < b.X || y < b.Y || y >= b.Y+b.H {
			continue
		}
		area := b.W * b.H
		if best < 0 || area < bestArea {
			best, bestArea = i, area
		}
	}
	if best < 0 {
		return 0, 0, false
	}
	b := boxes[best]
	relX := x - (b.X + gutterPx)
	return b.Line, st.PickColumn(b.Line, relX), true
}

// flushChange 在文本变化时回调 onChange（对齐 Web onChange：仅内容变化触发，
// 纯光标移动/组字不触发）。EditorState.Text() 内部会惰性序列化 Rope，这里只在
// 命令处理后比对，开销一次 O(N) 序列化——与 Web 每次 input 拿 value 同口径。
func (e *ConnectedEditor) flushChange() {
	if e.onChange == nil {
		return
	}
	cur := e.state.Text()
	if cur != e.lastText {
		e.lastText = cur
		e.onChange(cur)
	}
}
