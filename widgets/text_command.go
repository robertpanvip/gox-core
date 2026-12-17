package widgets

// text_command.go — 统一文本输入命令的 Go 侧中立模型 + 通用适配器。
// 本文件是普通 Go 文件，不参与 gx 转译（同 editor_export.go）。
//
// 设计目标：把「平台事件（Rust/Web/Android）→ 编辑动作」这层翻译从每个 app
// 手写的胶水里抽出来，沉淀成组件库能力。于是：
//   - 后端只负责把原生输入翻译成中立 TextCommand；
//   - 组件（单行 Input / 多行 EditorState）只负责执行编辑动作；
//   - 中间这一层 ApplyTextCommand 两边共用，语义只此一份。
//
// 这样 editor 和 input 一样「预制好、直接用」：装配层一行调用即可，
// 不再各写一份逐字符落地 / 双重触发 / Escape 关窗的老逻辑。

import scene "github.com/robertpanvip/gox-core/runtime/scene"

// TextCommand 是与后端无关的中立文本编辑命令。
// 各端把平台事件转成它，再交给 ApplyTextCommand，从而让单行 Input 与多行
// EditorState 共用同一套编辑语义。
 type TextCommand struct {
	 Kind          string // 见 Cmd* 常量：ime_commit / ime_preedit / backspace / delete / key_command
	 Text          string // commit/preedit 文本；key_command 时可放键名
	 Command       string // key_command 子命令：见 CmdSelectAll 等
	 ClipboardData string // paste 载荷（已由后端读入，避免 core 依赖 OS 剪贴板）
	 SessionID     uint64 // 聚焦会话 id（透传，供上层做乱序/过期过滤）
	 Seq           uint64 // 会话内序号（透传）
	 Revision      uint64 // 权威文本版本（透传）

	// Preedit 区间信息（UTF-8 byte offset，与 wire 同口径；-1 未提供）。
	// 口径统一在 wire 层：后端原样透传平台 byte offset，Core 唯一的集中转换层
	// widgets/text_offset.gx 负责 byte→rune→utf16，禁止散落在适配层。
	// SelStart/SelEnd 是候选串内部光标/选中区间，相对 Text（winit Ime::Preedit 第二参）；
	// MarkedStart/MarkedEnd 是文档级替换范围（-1=由 Core 维护，当前 preedit 叠加在光标处）。
	 SelStart     int // preedit 内部选中起点（byte）；-1 无
	 SelEnd       int // preedit 内部选中终点（byte）；-1 无
	 MarkedStart  int // 文档级 marked 起点（byte）；-1 由 Core 维护
	 MarkedEnd    int // 文档级 marked 终点（byte）；-1 由 Core 维护
	 DeleteBefore int // DeleteSurroundingText：光标前删除字节数（预留）
	 DeleteAfter  int // DeleteSurroundingText：光标后删除字节数（预留）
}

// 命令 kind 常量（与 Rust 统一文本输入协议对齐）。
const (
	 CmdCommit    = "ime_commit"
	 CmdPreedit   = "ime_preedit"
	 CmdBackspace = "backspace"
	 CmdDelete    = "delete"
	 CmdKey       = "key_command"
)

// key_command 子命令常量。
const (
	 CmdSelectAll = "select_all"
	 CmdCopy      = "copy"
	 CmdCut       = "cut"
	 CmdPaste     = "paste"
	 CmdDeleteSel = "delete"
	 CmdEscape    = "escape"
	 CmdUndo      = "undo"
	 CmdRedo      = "redo"
	 CmdEnter     = "enter"
)

// TextEditTarget 是文本编辑能力的最小契约。
// *EditorState 天然实现；InputTarget 把单行 Input 的全局函数包装成同一接口。
 type TextEditTarget interface {
	 CommitText(text string) // 整串替换选区/组字并插入光标
	 SetPreedit(text string) // 组字显示（空串=取消）
	 ClearPreedit()
	 Backspace()
	 DeleteForward()
	 SelectAll()
	 SelectedText() string
	 DeleteSelection()
	 ClearSelection()
	 Undo()
	 Redo()
	 Newline()
}

// TextCommandEnv 提供组件之外、需要平台介入的能力（剪贴板 / Escape）。
// core 不直接依赖任何 OS 或后端，这些能力由装配层注入。回调可为 nil。
 type TextCommandEnv struct {
	 ClipboardGet func() string
	 ClipboardSet func(string)
	 Escape       func() // 应用层处理（关窗/关弹窗）；nil 则忽略
}

// ApplyTextCommand 把一条中立命令翻译成对 target 的编辑动作。
// 返回 true 表示该命令是文本命令且已消费；false 表示非文本命令，交通用分发。
//
// 关键语义（根治逐字符落地 / 双重触发 / Escape 关窗三类老问题）：
//   - ime_commit：整串一次落地，先清组字预览再 CommitText（不逐 rune、不尾部追加）；
//   - ime_preedit：只更新显示层组字，不碰文档/撤销栈；
//   - backspace/delete：走认光标/选区的 *At 语义（由 target 内部保证）；
//   - key_command：select_all/copy/cut/paste/escape/undo/redo 归一，剪贴板经 env 注入；
//   - 一个命令只在一个分支消费，杜绝「自己解析 key + 又收到 key_command」双重触发。
 func ApplyTextCommand(target TextEditTarget, cmd TextCommand, env TextCommandEnv) bool {
	if target == nil {
		return false
	}
	switch cmd.Kind {
	case CmdCommit:
		target.ClearPreedit()
		target.CommitText(cmd.Text)
		return true
	case CmdPreedit:
		// 有候选选中区间且 target 支持时走 range 版本（preedit 内部光标/高亮）。
		// wire 的 sel 是 UTF-8 byte offset；在此经集中转换层转 rune 后传给 target，
		// 保证 Core 内部一律 rune 口径（架构评审 §3.3 决策点 1）。
		// 否则回退旧 SetPreedit，兼容未升级的 target。
		if cmd.SelStart >= 0 && cmd.SelEnd >= 0 {
			if rt, ok := target.(interface {
				SetPreeditRange(text string, selStart, selEnd int)
			}); ok {
				rs := UTF8ByteToRune(cmd.Text, cmd.SelStart)
				re := UTF8ByteToRune(cmd.Text, cmd.SelEnd)
				rt.SetPreeditRange(cmd.Text, rs, re)
				return true
			}
		}
		target.SetPreedit(cmd.Text)
		return true
	case CmdBackspace:
		target.Backspace()
		return true
	case CmdDelete:
		target.DeleteForward()
		return true
	case CmdKey:
		return applyKeyCommand(target, cmd, env)
	default:
		return false
	}
}

func applyKeyCommand(target TextEditTarget, cmd TextCommand, env TextCommandEnv) bool {
	switch cmd.Command {
	case CmdSelectAll:
		target.SelectAll()
		return true
	case CmdCopy:
		if env.ClipboardSet != nil {
			env.ClipboardSet(target.SelectedText())
		}
		return true
	case CmdCut:
		sel := target.SelectedText()
		if env.ClipboardSet != nil {
			env.ClipboardSet(sel)
		}
		if sel != "" {
			target.DeleteSelection()
		}
		return true
	case CmdPaste:
		text := cmd.ClipboardData
		if text == "" && env.ClipboardGet != nil {
			text = env.ClipboardGet()
		}
		if text != "" {
			target.CommitText(text)
		}
		return true
	case CmdDeleteSel:
		target.DeleteForward()
		return true
	case CmdEscape:
		target.ClearPreedit()
		target.ClearSelection()
		if env.Escape != nil {
			env.Escape()
		}
		return true
	case CmdUndo:
		target.Undo()
		return true
	case CmdRedo:
		target.Redo()
		return true
	case CmdEnter:
		target.Newline()
		return true
	default:
		return false
	}
}

// CommitText 让多行 EditorState 满足 TextEditTarget：整串落地走 Insert
// （自带清组字、选区替换、undo、光标推进）。这是 editor 复用的关键薄方法。
 func (s *EditorState) CommitText(text string) { s.Insert(text) }

// 编译期断言：EditorState 与 InputTarget 都满足统一契约。
var _ TextEditTarget = (*EditorState)(nil)
var _ TextEditTarget = (*InputTarget)(nil)

// InputTarget 把单行 Input 的全局函数包装成 TextEditTarget，
// 持有稳定焦点节点 n 与读值的 value getter。撤销/重做委托给 InputState
// 的历史栈（经 UndoInput/RedoInput 回写业务）；单行的换行仍为 no-op。
 type InputTarget struct {
	 Node  *scene.Node
	 Value func() string
}

 func (t *InputTarget) CommitText(text string) {
	if t.Node != nil {
		InputPasteAt(t.Node, text)
	}
}
 func (t *InputTarget) SetPreedit(text string) {
	if t.Node != nil {
		InputPreedit(t.Node, text)
	}
}
// SetPreeditRange 更新组字串及其内部候选选中区间（rune offset，-1 无）。
// 让 ApplyTextCommand 的 ime_preedit 能把 winit 候选光标透传到 InputState。
 func (t *InputTarget) SetPreeditRange(text string, selStart, selEnd int) {
	if t.Node != nil {
		InputPreeditRange(t.Node, text, selStart, selEnd)
	}
}
// ClearPreedit 作用于 target 绑定的 node 实例，而非全局焦点 fallback。
 func (t *InputTarget) ClearPreedit() {
	if t.Node != nil {
		ClearPreeditAt(t.Node)
	}
}
 func (t *InputTarget) Backspace() {
	if t.Node != nil {
		InputBackspaceAt(t.Node)
	}
}
 func (t *InputTarget) DeleteForward() {
	if t.Node != nil {
		InputDeleteAt(t.Node)
	}
}
 func (t *InputTarget) SelectAll() {
	if t.Node != nil {
		SelectAllInputAt(t.Node, t.valueOrEmpty())
	}
}
 func (t *InputTarget) SelectedText() string {
	if t.Node == nil {
		return ""
	}
	return SelectedTextAt(t.Node, t.valueOrEmpty())
}
 func (t *InputTarget) DeleteSelection() {
	if t.Node != nil {
		DeleteSelection(t.Node)
	}
}
// ClearSelection 作用于 target 绑定的 node 实例，而非全局焦点 fallback。
 func (t *InputTarget) ClearSelection() {
	if t.Node != nil {
		ClearSelectionAt(t.Node)
	}
}

// valueOrEmpty 让需要 text 的 At 操作在 Value getter 缺失时安全退化为空串
// （状态操作的 clamp/选区计算对空串有定义，不会 panic）。
func (t *InputTarget) valueOrEmpty() string {
	if t.Value == nil {
		return ""
	}
	return t.Value()
}
 func (t *InputTarget) Undo() {
	if t.Node != nil {
		UndoInput(t.Node)
	}
}
 func (t *InputTarget) Redo() {
	if t.Node != nil {
		RedoInput(t.Node)
	}
}
 func (t *InputTarget) Newline()        {} // 单行无换行；提交由应用层处理
