// text_editing.gx — Input 与 Editor 共享的编辑决策原语（GX 权威源）。
//
// 设计目标（见 gox-input-instance-audit.md §3/§4）：
// Input 的 InputCharAt/InputBackspaceAt/InputDeleteAt/InputPasteAt 与 EditorState 的
// Insert/Backspace/DeleteForward/Paste 是「同一套编辑语义的两份实现」——Input 用
// string 切片、Editor 用 Rope。本文件把「删哪段、插什么、光标去哪」这份**决策**
// 抽成与存储无关的纯函数；「应用决策」才由各自适配（string splice / Rope delta）。
//
// 坐标统一：全部用一维 rune offset。Input 的 caretCol 本身就是 rune 列；Editor 的
// 二维 (line,col) 经 Rope.LineColToOffset / OffsetToLineCol 无损换算（Editor 侧适配时）。
//
// 跨文件约定：GX 编译器对 struct 字段「定义侧大写→p_ 私有化 / 访问侧小写→首字母大写化」，
// 两侧无法对齐。因此 editPlan 只在**本文件内**用小写字段访问，对外一律通过端到端
// 小写函数暴露（小写函数名跨 .gx 文件原名可见），调用方不直接碰 editPlan 字段。
package widgets

import Rope "github.com/robertpanvip/gox-core/runtime/rope"

// runeCellCount 返回单个 rune 占用的显示格数：CJK/全角 2 格，其余 1 格。
// 这是 Input 宽度估算与 Editor 点击换算/光标渲染共用的**统一口径**——
// 过去在 widgets.gx(caretCell)、input_state.gx(inputCaretCell)、editor.gx(runeCells)
// 各有完全相同的一份，现归一到此。小写函数名跨 .gx 文件原名可见。
func runeCellCount(r rune) int {
	if r >= 0x1100 && (r <= 0x115f ||
		r == 0x2329 || r == 0x232a ||
		(r >= 0x2e80 && r <= 0xa4cf && r != 0x303f) ||
		(r >= 0xac00 && r <= 0xd7a3) ||
		(r >= 0xf900 && r <= 0xfaff) ||
		(r >= 0xfe10 && r <= 0xfe19) ||
		(r >= 0xfe30 && r <= 0xfe6f) ||
		(r >= 0xff00 && r <= 0xff60) ||
		(r >= 0xffe0 && r <= 0xffe6)) {
		return 2
	}
	return 1
}

// isWordRune 判断一个 rune 是否属于"词字符"：ASCII 字母数字、下划线，以及全角
// （CJK 等 runeCellCount==2 的字符）。这是双击选词的统一词边界口径——过去定义在
// editor.gx，Input 的 input_hit.go 跨文件借用（归属错位），现下沉到共享层，
// Editor 与 Input 都从此取。小写函数名跨 .gx 文件原名可见。
func isWordRune(r rune) bool {
	if r == '_' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
		return true
	}
	return runeCellCount(r) == 2
}

// wordRunAt 返回 col 所在"词"的 [start,end) rune 区间（双击选词用）。
// 边界策略：落在词尾空格上时优先取左侧词；无词字符时返回 [col,col+1)。
func wordRunAt(line string, col int) (int, int) {
	rs := []rune(line)
	if len(rs) == 0 {
		return 0, 0
	}
	at := col
	if at > len(rs) {
		at = len(rs)
	}
	pick := at
	if at > 0 && (at == len(rs) || !isWordRune(rs[at])) {
		pick = at - 1
	}
	if at < len(rs) && isWordRune(rs[at]) {
		pick = at
	}
	word := isWordRune(rs[pick])
	start := pick
	for start > 0 && isWordRune(rs[start-1]) == word {
		start = start - 1
	}
	end := pick + 1
	for end < len(rs) && isWordRune(rs[end]) == word {
		end = end + 1
	}
	return start, end
}

// editPlan 是一次编辑的纯决策结果（文件内私有，不跨文件暴露字段）：
//   - 删除 [delStart, delEnd) rune 区间；
//   - 在该区间原位插入 insert；
//   - 编辑后光标落到 caret（rune offset）。
type editPlan struct {
	delStart int
	delEnd   int
	caret    int
	insert   string
	changed  bool
}

// clampEdit 把列号夹到 [0,n]。
func clampEdit(n int, v int) int {
	if n < 0 {
		n = 0
	}
	if v < 0 {
		return 0
	}
	if v > n {
		return n
	}
	return v
}

// planInsert 在选区（或光标）处插入文本：有选区先替换选区，光标落在插入串末尾。
func planInsert(n int, selStart int, selEnd int, text string) editPlan {
	if text == "" {
		// no-op：光标保持在调用方传入的位置（selStart），不要回退到 0。
		c := clampEdit(n, selStart)
		return editPlan{delStart: c, delEnd: c, caret: c, insert: "", changed: false}
	}
	s := clampEdit(n, selStart)
	e := clampEdit(n, selEnd)
	if e < s {
		t := s
		s = e
		e = t
	}
	caret := s + len([]rune(text))
	return editPlan{delStart: s, delEnd: e, caret: caret, insert: text, changed: true}
}

// planBackspace 退格：有选区删选区，否则删光标左侧一个 rune（列 0 无动作）。
func planBackspace(n int, selStart int, selEnd int, caret int) editPlan {
	s := clampEdit(n, selStart)
	e := clampEdit(n, selEnd)
	if e > s {
		return editPlan{delStart: s, delEnd: e, caret: s, insert: "", changed: true}
	}
	c := clampEdit(n, caret)
	if c == 0 {
		return editPlan{delStart: 0, delEnd: 0, caret: 0, insert: "", changed: false}
	}
	return editPlan{delStart: c - 1, delEnd: c, caret: c - 1, insert: "", changed: true}
}

// planDeleteForward 前向删（Delete 键）：有选区删选区，否则删光标处一个 rune（末尾无动作）。
func planDeleteForward(n int, selStart int, selEnd int, caret int) editPlan {
	s := clampEdit(n, selStart)
	e := clampEdit(n, selEnd)
	if e > s {
		return editPlan{delStart: s, delEnd: e, caret: s, insert: "", changed: true}
	}
	c := clampEdit(n, caret)
	if c >= n {
		// no-op：光标保持在调用方传入的位置（clamp 到 [0,n]），不要回退到 0。
		return editPlan{delStart: c, delEnd: c, caret: c, insert: "", changed: false}
	}
	return editPlan{delStart: c, delEnd: c + 1, caret: c, insert: "", changed: true}
}

// planDeleteSelection 删除当前选区（Ctrl+X 剪半边）；无选区无动作。
func planDeleteSelection(n int, selStart int, selEnd int) editPlan {
	s := clampEdit(n, selStart)
	e := clampEdit(n, selEnd)
	if e <= s {
		return editPlan{delStart: 0, delEnd: 0, caret: 0, insert: "", changed: false}
	}
	return editPlan{delStart: s, delEnd: e, caret: s, insert: "", changed: true}
}

// planSelectAll 全选：返回 [0,n] 区间的锚点与光标。
func planSelectAll(n int) (int, int) {
	if n < 0 {
		n = 0
	}
	return 0, n
}

// applyPlanToString 把决策应用到 string：删除 [delStart,delEnd) 再插入 insert。
func applyPlanToString(text string, p editPlan) string {
	if !p.changed {
		return text
	}
	rs := []rune(text)
	n := len(rs)
	s := clampEdit(n, p.delStart)
	e := clampEdit(n, p.delEnd)
	if e < s {
		e = s
	}
	return string(rs[:s]) + p.insert + string(rs[e:])
}

// ---- 对外端到端函数：返回 (next 文本, 新光标, 是否变更) ----
// Input 侧只调这些函数，不碰 editPlan 字段；决策逻辑仍然只有这一份。

// editInsertString 插入/粘贴：在选区处插入 text，返回新文本与新光标。
func editInsertString(value string, selStart int, selEnd int, text string) (string, int, bool) {
	p := planInsert(len([]rune(value)), selStart, selEnd, text)
	return applyPlanToString(value, p), p.caret, p.changed
}

// editBackspaceString 退格：返回新文本与新光标。
func editBackspaceString(value string, selStart int, selEnd int, caret int) (string, int, bool) {
	p := planBackspace(len([]rune(value)), selStart, selEnd, caret)
	return applyPlanToString(value, p), p.caret, p.changed
}

// editDeleteForwardString 前向删：返回新文本与新光标。
func editDeleteForwardString(value string, selStart int, selEnd int, caret int) (string, int, bool) {
	p := planDeleteForward(len([]rune(value)), selStart, selEnd, caret)
	return applyPlanToString(value, p), p.caret, p.changed
}

// editDeleteSelectionString 删除当前选区（Ctrl+X 剪半边）：返回新文本与新光标。
// 与 Input 的 DeleteSelection / Editor 的 deleteSelection 共用同一份 planDeleteSelection 决策；
// 无选区时 changed=false、文本与光标保持不变。
func editDeleteSelectionString(value string, selStart int, selEnd int) (string, int, bool) {
	p := planDeleteSelection(len([]rune(value)), selStart, selEnd)
	return applyPlanToString(value, p), p.caret, p.changed
}

// ---- Rope 应用器（Editor 侧共用同一份 plan 决策）----

// applyPlanToRope 把决策应用到 Rope：先删 [delStart,delEnd)，再在 delStart 插入 insert。
// 返回 (新 Rope, 新光标 rune offset)。Rope 的 Delete/Insert 均为一维 rune offset，
// 自带越界夹紧，与 string 应用器同口径。
func applyPlanToRope(r *Rope.Rope, p editPlan) (*Rope.Rope, int) {
	nr := r
	if p.changed {
		if p.delEnd > p.delStart {
			nr = nr.Delete(p.delStart, p.delEnd-p.delStart)
		}
		if p.insert != "" {
			nr = nr.Insert(p.delStart, p.insert)
		}
	}
	return nr, p.caret
}

// editInsertRope 插入/粘贴（Rope 版）：有选区先删，再插入，返回新 Rope 与新光标 offset。
func editInsertRope(r *Rope.Rope, n int, selStart int, selEnd int, text string) (*Rope.Rope, int) {
	p := planInsert(n, selStart, selEnd, text)
	return applyPlanToRope(r, p)
}

// editBackspaceRope 退格（Rope 版）：返回新 Rope 与新光标 offset。
func editBackspaceRope(r *Rope.Rope, n int, selStart int, selEnd int, caret int) (*Rope.Rope, int) {
	p := planBackspace(n, selStart, selEnd, caret)
	return applyPlanToRope(r, p)
}

// editDeleteForwardRope 前向删（Rope 版）：返回新 Rope 与新光标 offset。
func editDeleteForwardRope(r *Rope.Rope, n int, selStart int, selEnd int, caret int) (*Rope.Rope, int) {
	p := planDeleteForward(n, selStart, selEnd, caret)
	return applyPlanToRope(r, p)
}

// editDeleteSelectionRope 删除当前选区（Rope 版）：返回新 Rope 与新光标 offset。
// Editor 的 deleteSelection / backspace(有选区) / deleteForward(有选区) 共用此路径，
// 与单行 Input 的 editDeleteSelectionString 同源于 planDeleteSelection。
func editDeleteSelectionRope(r *Rope.Rope, n int, selStart int, selEnd int) (*Rope.Rope, int) {
	p := planDeleteSelection(n, selStart, selEnd)
	return applyPlanToRope(r, p)
}

// textEditing 是文本访问抽象：Editor 用 Rope 适配，Input 用 string 适配。
// 作为编译期契约保留；编辑决策已解耦到 editPlan，不依赖此接口的具体方法集。
type textEditing interface {
	len() int
	text() string
}
