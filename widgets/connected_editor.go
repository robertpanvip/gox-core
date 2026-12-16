package widgets

// connected_editor.go — 自接管的编辑器输入控制器（"预制好，直接用"）。
//
// 目标：像 Web 组件一样，使用方只声明编辑器 + 挂 onChange/onRun 回调，
// 键盘 / IME / 剪贴板 / 鼠标点击拖拽 / 光标选区 全部内部完成，app 侧零命中、
// 零输入胶水代码。
//
// 职责边界（与审查对齐）：
//   - ConnectedEditor 只是【控制器】：事件路由 + 鼠标状态机 + 回调；它不是第二个编辑内核。
//   - EditorState 是唯一权威文本/光标/选区/IME/Undo 状态源。
//   - 文本编辑语义复用 ApplyTextCommand（与单行 Input 共用同一份）。
//   - 点击命中（Web 事件委托语义）：父容器收到点击 → 用注入的行盒 + 坐标
//     找到真实被点中的 gx-editor-row（data-line）→ PickColumn 换算列。
//   - core 不依赖渲染树/后端；只认中立的 LineBox 结构，后端把 DebugAllBoxes 转成它。

// LineBox 是一个"行"的布局盒（后端无关），字段对齐渲染端的命中盒快照。
// Line 来自行 div 的 data-line（真实文档行号，虚拟滚动下不等于可见序号）。
// GutterWidth 是行号槽宽度（含间距）：命中盒左侧这段点击等价列 0；
// 由布局/后端注入，core 不硬编码主题布局细节。<=0 时视为无行号槽。
 type LineBox struct {
	 Line        int     // 文档行号（data-line）
	 X           float64 // 行盒左上角屏幕坐标
	 Y           float64
	 W           float64
	 H           float64
	 GutterWidth float64 // 行号槽宽度（左侧多少 px 映射为列 0）

	// NodeID 是该行盒节点 id（gx-editor-row 的 nid，十进制串），与字级命中
	// 带回的 EditorCommand.HitOwnerID 比对，验证字级列确实来自这一行——
	// 防止旁边普通 Text / 别的编辑器的命中被误用到本行光标定位。
	// 空串表示后端未提供（老 wire / 无法取 nid），此时归属校验降级为仅看命中。
	 NodeID string
}

// LineBoxProvider 由渲染/装配层注入，返回当前帧的行盒快照。
 type LineBoxProvider func() []LineBox

// EditorChange 是文本变化回调，语义对齐 Web 的 onChange/onInput。
 type EditorChange func(text string)

// EditorCommand 是交给控制器处理的编辑器交互命令（后端事件转来的中立命令）。
// 文本编辑命令复用 TextCommand；这里额外收 pointer / 移动 / run 这些编辑器特有动作。
 type EditorCommand struct {
	 Kind string // 见 EditorCmd* 常量

	// 文本命令字段（Kind=TextCommand 时有效，直接透传给 ApplyTextCommand）
	 TextCommand TextCommand

	// pointer_down / pointer_move / pointer_up
	 X, Y      float64
	 Detail    int  // 连击计数：1=单击定位 2=选词 3=选行
	 Shift     bool // Shift+点击 / 拖拽时扩展选区
	 CharIndex int  // 字级命中：渲染层 cluster 表二分出的行内 rune 列；-1=未提供，回退几何命中

	// 字级命中归属（与 CharIndex 成对，来自渲染层）——Editor 的 NodeID+CharIndex 绑定校验。
	// HitNodeID：命中的文本节点 id（gx-code-line span 的后代）。
	// HitOwnerID：命中文本沿祖先最近的编辑器行节点 id（gx-editor-row 的 nid）。
	// HitProbed：本次 pointer 是否做过字级命中探测（新后端恒 true；老 wire=false）。
	// 新后端下，HitOwnerID 必须与几何命中行盒的 NodeID 一致，字级列才被采信；
	// 否则（命中普通 Text / 别的编辑器）忽略字级列，退回几何命中，绝不误改光标。
	 HitNodeID  string
	 HitOwnerID string
	 HitProbed  bool

	// 移动命令（方向键 / 按词移动）
	 DLine, DCol int
	 WordDir     int
}

const (
	 EditorCmdText       = "text"         // 文本编辑命令 → ApplyTextCommand
	 EditorCmdPointer    = "pointer"      // pointer_down：定位光标 + 起锚 + 开始拖拽
	 EditorCmdPointerSel = "pointer_sel"  // pointer_move：拖拽中扩展选区
	 EditorCmdPointerUp  = "pointer_up"   // pointer_up：结束拖拽状态机
	 EditorCmdMove       = "move"         // 相对移动（方向键）
	 EditorCmdMoveWord   = "move_word"    // 按词移动（Ctrl+方向）
	 EditorCmdHome       = "home"
	 EditorCmdEnd        = "end"
	 EditorCmdNewline    = "newline"      // Enter 换行
	 EditorCmdTab        = "tab"          // Tab 缩进
	 EditorCmdRun        = "run"          // Ctrl+Enter 运行（应用回调）
)

// ConnectedEditor 把编辑器状态 + 输入语义 + 鼠标状态机 + 回调封装成一个"直接用"的对象。
// 使用方：
//
//	ed := NewConnectedEditor(src, lineBoxes, env)
//	ed.SetOnChange(func(s string) { /* 文本变了 */ })
//	ed.SetOnRun(func() { /* Ctrl+Enter */ })
//	// 渲染：widgets.Editor(ed.State())
//	// 事件：win.SetDispatcher(func(ev rb.InputEvent) {
//	//          if cmd, ok := rb.ToEditorCommand(ev); ok { ed.OnEvent(cmd) }
//	//      })
 type ConnectedEditor struct {
	state    *EditorState
	boxes    LineBoxProvider
	env      TextCommandEnv
	onChange EditorChange
	onRun    func()

	// dragging 是鼠标拖拽状态机的内部状态：pointer_down 置位、pointer_up 复位。
	// 由控制器自己维护，app 无需持有/回传 dragging。
	dragging bool

	// lastRevision 记录上次 onChange 时的文档版本号。仅当文档内容真变化才回调，
	// 纯光标移动/选区/组字不触发，且避免每次事件都做 O(N) 全文序列化比对。
	lastRevision uint64
}

// NewConnectedEditor 创建自接管编辑器。boxes / env 可为 nil（无点击定位 / 无剪贴板）。
 func NewConnectedEditor(source string, boxes LineBoxProvider, env TextCommandEnv) *ConnectedEditor {
	st := NewEditorState(source)
	return newConnectedEditor(st, boxes, env)
}

// NewEmptyEditorState 创建一个真正空的编辑器实例（不填默认示例源码）。
// NewEditorState("") 保持既有语义（空串→默认示例），本函数供需要空白编辑器的场景显式调用。
 func NewEmptyEditorState() *EditorState {
	st := NewEditorState("")
	st.SetText("") // 走正规替换路径，同步 Rope/行缓存/版本
	return st
}

// NewConnectedEditorWithState 包住一个已有的 EditorState（如组件库全局 ui.Ed()），
// 让控制器与场景树渲染的是同一份状态，用于装配层把现有编辑器接入自接管控制器。
 func NewConnectedEditorWithState(st *EditorState, boxes LineBoxProvider, env TextCommandEnv) *ConnectedEditor {
	if st == nil {
		st = NewEmptyEditorState()
	}
	return newConnectedEditor(st, boxes, env)
}

func newConnectedEditor(st *EditorState, boxes LineBoxProvider, env TextCommandEnv) *ConnectedEditor {
	return &ConnectedEditor{
		state: st, boxes: boxes, env: env,
		lastRevision: st.TextRevision(),
	}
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
		// pointer_down：定位/选词/选行 + 起锚；Shift 时扩展；开始拖拽。
		consumed = e.onPointerDown(cmd)
		e.dragging = consumed
	case EditorCmdPointerSel:
		// pointer_move：仅拖拽态下扩展选区；未拖拽时不吞事件。
		if e.dragging {
			consumed = e.onPointerMove(cmd)
		}
	case EditorCmdPointerUp:
		// pointer_up：无条件复位拖拽状态；即使命中失败也要结束状态机。
		e.dragging = false
		consumed = true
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

// onPointerDown 处理按下：按连击数定位/选词/选行，Shift 时扩展选区（保留锚点）。
func (e *ConnectedEditor) onPointerDown(cmd EditorCommand) bool {
	line, col, ok := e.hitTest(cmd)
	if !ok {
		return false
	}
	switch {
	case cmd.Detail >= 3:
		e.state.SelectLine(line)
	case cmd.Detail == 2:
		e.state.SelectWord(line, col)
	case cmd.Shift:
		// Shift+点击：保留原锚点，扩展选区到命中点。
		e.state.ExtendTo(line, col)
	default:
		e.state.SetCursor(line, col)
	}
	return true
}

// onPointerMove 处理拖拽移动：保留按下时的锚点，把光标扩展到当前命中点。
func (e *ConnectedEditor) onPointerMove(cmd EditorCommand) bool {
	line, col, ok := e.hitTest(cmd)
	if !ok {
		return false
	}
	e.state.ExtendTo(line, col)
	return true
}

// hitTest 命中行盒拿行号 + 该行盒 nid；列优先用渲染层回传的字级 CharIndex（rune 列）。
//
// 归属校验（Editor 的 NodeID+CharIndex 绑定）：新后端 HitProbed=true 时，字级命中
// 必须能证明「列来自当前几何命中的这一行」——即 HitOwnerID 非空且等于行盒 NodeID。
// 否则（命中的是旁边普通 Text / 别的编辑器的文本，或命中文本无 editor 行祖先）
// 忽略字级列、退回几何 PickColumn，绝不让不属于本行的命中结果移动本行光标。
//
// 老 wire（HitProbed=false）维持原行为：charIndex>=0 直接用（兼容未升级的装配层）。
// 行号始终走行盒几何命中——行盒是渲染层给的精确矩形，这一步本来就准。
func (e *ConnectedEditor) hitTest(cmd EditorCommand) (line, col int, ok bool) {
	if e.boxes == nil {
		return 0, 0, false
	}
	boxes := e.boxes()
	line, col, nodeID, ok := hitTestLineBoxWithNode(boxes, cmd.X, cmd.Y, e.state)
	if !ok {
		return 0, 0, false
	}
	if cmd.CharIndex < 0 {
		return line, col, true // 未提供字级列 → 几何 PickColumn
	}
	if cmd.HitProbed {
		// 字级列来自渲染层「全场景最小文本命中」，需校验命中文本确实属于当前行盒。
		// HitOwnerID 为空/"0" → 命中文本没有 editor 行祖先（普通 Text / 单行 Input）；
		// 行盒 NodeID 为空 → 装配层未提供 nid，无法证明归属。两种都回退几何。
		if cmd.HitOwnerID == "" || cmd.HitOwnerID == "0" || nodeID == "" || cmd.HitOwnerID != nodeID {
			return line, col, true
		}
	}
	return line, cmd.CharIndex, true // 归属校验通过或老 wire → 用字级列
}

// HitTestLineBox 纯函数：在一组行盒里找包含 (x,y) 且面积最小的行
// （对应 Web 事件委托"真实目标是最内层元素"），用 PickColumn 换算列。
// 严格矩形命中：x/y 都必须落在盒内 [X,X+W)×[Y,Y+H)，盒外空白不命中。
// 行号槽宽度由 LineBox.GutterWidth 注入；点行号槽等价列 0。
 func HitTestLineBox(boxes []LineBox, x, y float64, st *EditorState) (line, col int, ok bool) {
	line, col, _, ok = hitTestLineBoxWithNode(boxes, x, y, st)
	return line, col, ok
}

// hitTestLineBoxWithNode 同 HitTestLineBox，额外返回命中行盒的 NodeID 供归属校验。
func hitTestLineBoxWithNode(boxes []LineBox, x, y float64, st *EditorState) (line, col int, nodeID string, ok bool) {
	best := -1
	bestArea := 0.0
	for i, b := range boxes {
		if b.H <= 0 || b.W <= 0 {
			continue
		}
		// 严格矩形命中：补齐右边界检查，行盒外空白不再误命中。
		if x < b.X || x >= b.X+b.W || y < b.Y || y >= b.Y+b.H {
			continue
		}
		area := b.W * b.H
		if best < 0 || area < bestArea {
			best, bestArea = i, area
		}
	}
	if best < 0 {
		return 0, 0, "", false
	}
	b := boxes[best]
	gutter := b.GutterWidth // <=0 视为无行号槽
	if gutter < 0 {
		gutter = 0
	}
	relX := x - (b.X + gutter)
	if relX < 0 {
		relX = 0
	}
	return b.Line, st.PickColumn(b.Line, relX), b.NodeID, true
}

// flushChange 在文档内容真变化时回调 onChange（对齐 Web onChange：仅内容变化触发，
// 纯光标移动/选区/组字不触发）。按 textRevision 比对：未变化时完全不调用 Text()，
// 避免每次事件都做 O(N) 全文序列化；变化时取一次全文文本回传给应用。
func (e *ConnectedEditor) flushChange() {
	if e.onChange == nil {
		return
	}
	rev := e.state.TextRevision()
	if rev == e.lastRevision {
		return
	}
	e.lastRevision = rev
	e.onChange(e.state.Text())
}
