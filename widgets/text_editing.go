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
// 两侧无法对齐。因此 EditPlan 只在**本文件内**用小写字段访问，对外一律通过端到端
// 小写函数暴露（小写函数名跨 .gx 文件原名可见），调用方不直接碰 EditPlan 字段。
package widgets

import (
	uniseg "github.com/rivo/uniseg"
	Rope "github.com/robertpanvip/gox-core/runtime/rope"
)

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

// EditPlan 是一次编辑的纯决策结果（文件内私有，不跨文件暴露字段）：
//   - 删除 [delStart, delEnd) rune 区间；
//   - 在该区间原位插入 insert；
//   - 编辑后光标落到 caret（rune offset）。
type p_EditPlan struct {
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

// ---- grapheme cluster 边界（UAX#29，对齐浏览器退格/前删按字形簇）----
//
// 坐标统一为 rune offset，与 EditPlan 一致。uniseg.StepString 按完整 UAX#29
// 规则切分 grapheme cluster（emoji ZWJ 序列、带音标字符、区域指示符对等都不会被拆开）。
// 关键性质：cluster 不跨换行符，故 Editor 只需传「当前行局部文本」即可精确算边界，
// 避免对整篇 Rope 做 O(N) 展平；Input 为单行，直接传全文。

// graphemeStartBefore 返回 pos（rune offset）左侧所在簇的起始 rune offset。
// 退格时删除 [start, pos) 即删掉光标左侧一整个字形簇。
// pos<=0 返回 0；pos 超长返回最后一个簇起点（夹到末尾簇）。
func graphemeStartBefore(text string, pos int) int {
	rs := []rune(text)
	if len(rs) == 0 || pos <= 0 {
		return 0
	}
	if pos > len(rs) {
		pos = len(rs)
	}
	state := -1
	rest := text
	at := 0 // 当前簇在全文中的 rune 起点
	for len(rest) > 0 {
		cluster, next, _, newState := uniseg.StepString(rest, state)
		state = newState
		size := len([]rune(cluster))
		// 簇覆盖 rune 区间 [at, at+size)。pos 落在簇内或簇末尾 => 该簇是左侧簇。
		if pos <= at+size {
			return at
		}
		at += size
		rest = next
	}
	return at
}

// graphemeEndAfter 返回 pos（rune offset）右侧所在簇的结束 rune offset（开区间）。
// 前删时删除 [pos, end) 即删掉光标右侧一整个字形簇。
// pos>=len 返回 len；pos<0 返回 0。
func graphemeEndAfter(text string, pos int) int {
	rs := []rune(text)
	n := len(rs)
	if n == 0 || pos >= n {
		return n
	}
	if pos < 0 {
		return 0
	}
	state := -1
	rest := text
	at := 0
	for len(rest) > 0 {
		cluster, next, _, newState := uniseg.StepString(rest, state)
		state = newState
		size := len([]rune(cluster))
		// 簇覆盖 [at, at+size)。pos 落在簇内（含起点）=> 该簇是右侧簇。
		if pos < at+size {
			return at + size
		}
		at += size
		rest = next
	}
	return n
}

// planInsert 在选区（或光标）处插入文本：有选区先替换选区，光标落在插入串末尾。
func planInsert(n int, selStart int, selEnd int, text string) p_EditPlan {
	if text == "" {
		// no-op：光标保持在调用方传入的位置（selStart），不要回退到 0。
		c := clampEdit(n, selStart)
		return p_EditPlan{delStart: c, delEnd: c, caret: c, insert: "", changed: false}
	}
	s := clampEdit(n, selStart)
	e := clampEdit(n, selEnd)
	if e < s {
		t := s
		s = e
		e = t
	}
	caret := s + len([]rune(text))
	return p_EditPlan{delStart: s, delEnd: e, caret: caret, insert: text, changed: true}
}

// planBackspace 退格：有选区删选区，否则删光标左侧一个 grapheme 簇（列 0 无动作）。
// clusterStart 是调用方按 UAX#29 算出的左侧簇起点（绝对 rune offset）；合法时用它
// 替换默认的单 rune 回退。行首时 clusterStart==c，回退到 c-1 即删换行符合并上一行。
func planBackspace(n int, selStart int, selEnd int, caret int, clusterStart int) p_EditPlan {
	s := clampEdit(n, selStart)
	e := clampEdit(n, selEnd)
	if e > s {
		return p_EditPlan{delStart: s, delEnd: e, caret: s, insert: "", changed: true}
	}
	c := clampEdit(n, caret)
	if c == 0 {
		return p_EditPlan{delStart: 0, delEnd: 0, caret: 0, insert: "", changed: false}
	}
	del := c - 1 // 单 rune 回退（跨行合并 / 调用方未提供合法簇边界时）
	if clusterStart >= 0 && clusterStart < c {
		del = clusterStart
	}
	return p_EditPlan{delStart: del, delEnd: c, caret: del, insert: "", changed: true}
}

// planDeleteForward 前向删（Delete 键）：有选区删选区，否则删光标右侧一个 grapheme 簇（末尾无动作）。
// clusterEnd 是调用方按 UAX#29 算出的右侧簇终点（开区间绝对 rune offset）；合法时用它
// 替换默认的单 rune 回退。行尾时 clusterEnd==c，回退到 c+1 即删换行符合并下一行。
func planDeleteForward(n int, selStart int, selEnd int, caret int, clusterEnd int) p_EditPlan {
	s := clampEdit(n, selStart)
	e := clampEdit(n, selEnd)
	if e > s {
		return p_EditPlan{delStart: s, delEnd: e, caret: s, insert: "", changed: true}
	}
	c := clampEdit(n, caret)
	if c >= n {
		// no-op：光标保持在调用方传入的位置（clamp 到 [0,n]），不要回退到 0。
		return p_EditPlan{delStart: c, delEnd: c, caret: c, insert: "", changed: false}
	}
	end := c + 1 // 单 rune 回退
	if clusterEnd > c && clusterEnd <= n {
		end = clusterEnd
	}
	return p_EditPlan{delStart: c, delEnd: end, caret: c, insert: "", changed: true}
}

// planDeleteSelection 删除当前选区（Ctrl+X 剪半边）；无选区无动作。
func planDeleteSelection(n int, selStart int, selEnd int) p_EditPlan {
	s := clampEdit(n, selStart)
	e := clampEdit(n, selEnd)
	if e <= s {
		return p_EditPlan{delStart: 0, delEnd: 0, caret: 0, insert: "", changed: false}
	}
	return p_EditPlan{delStart: s, delEnd: e, caret: s, insert: "", changed: true}
}

// planSelectAll 全选：返回 [0,n] 区间的锚点与光标。
func planSelectAll(n int) (int, int) {
	if n < 0 {
		n = 0
	}
	return 0, n
}

// applyPlanToString 把决策应用到 string：删除 [delStart,delEnd) 再插入 insert。
func applyPlanToString(text string, p p_EditPlan) string {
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
// Input 侧只调这些函数，不碰 EditPlan 字段；决策逻辑仍然只有这一份。

// editInsertString 插入/粘贴：在选区处插入 text，返回新文本与新光标。
func editInsertString(value string, selStart int, selEnd int, text string) (string, int, bool) {
	p := planInsert(len([]rune(value)), selStart, selEnd, text)
	return applyPlanToString(value, p), p.caret, p.changed
}

// editBackspaceString 退格：返回新文本与新光标。单行全文算簇，退格删左侧一整簇。
func editBackspaceString(value string, selStart int, selEnd int, caret int) (string, int, bool) {
	clusterStart := graphemeStartBefore(value, caret)
	p := planBackspace(len([]rune(value)), selStart, selEnd, caret, clusterStart)
	return applyPlanToString(value, p), p.caret, p.changed
}

// editDeleteForwardString 前向删：返回新文本与新光标。单行全文算簇，前删删右侧一整簇。
func editDeleteForwardString(value string, selStart int, selEnd int, caret int) (string, int, bool) {
	clusterEnd := graphemeEndAfter(value, caret)
	p := planDeleteForward(len([]rune(value)), selStart, selEnd, caret, clusterEnd)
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
func applyPlanToRope(r *Rope.Rope, p p_EditPlan) (*Rope.Rope, int) {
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

// lineLocalClusterStart 在 Rope 的 caret 所在行内算「左侧簇起点」的绝对 rune offset。
// 只取当前行文本（cluster 不跨 \n），避免对整篇 Rope 做 O(N) 展平。
// caret 落在行首（col==0）时返回 caret 本身——planBackspace 据此回退到 c-1 删换行合并上一行。
func lineLocalClusterStart(r *Rope.Rope, caret int) int {
	line, col := r.OffsetToLineCol(caret)
	lineStart := r.LineStart(line)
	lineText := r.Line(line)
	local := graphemeStartBefore(lineText, col)
	return lineStart + local
}

// lineLocalClusterEnd 在 Rope 的 caret 所在行内算「右侧簇终点」的绝对 rune offset（开区间）。
// caret 落在行尾（col==len(line)）时返回 caret 本身——planDeleteForward 据此回退到 c+1 删换行合并下一行。
func lineLocalClusterEnd(r *Rope.Rope, caret int) int {
	line, col := r.OffsetToLineCol(caret)
	lineStart := r.LineStart(line)
	lineText := r.Line(line)
	local := graphemeEndAfter(lineText, col)
	return lineStart + local
}

// editBackspaceRope 退格（Rope 版）：返回新 Rope 与新光标 offset。按行算簇整删。
func editBackspaceRope(r *Rope.Rope, n int, selStart int, selEnd int, caret int) (*Rope.Rope, int) {
	clusterStart := lineLocalClusterStart(r, caret)
	p := planBackspace(n, selStart, selEnd, caret, clusterStart)
	return applyPlanToRope(r, p)
}

// editDeleteForwardRope 前向删（Rope 版）：返回新 Rope 与新光标 offset。按行算簇整删。
func editDeleteForwardRope(r *Rope.Rope, n int, selStart int, selEnd int, caret int) (*Rope.Rope, int) {
	clusterEnd := lineLocalClusterEnd(r, caret)
	p := planDeleteForward(n, selStart, selEnd, caret, clusterEnd)
	return applyPlanToRope(r, p)
}

// editDeleteSelectionRope 删除当前选区（Rope 版）：返回新 Rope 与新光标 offset。
// Editor 的 deleteSelection / backspace(有选区) / deleteForward(有选区) 共用此路径，
// 与单行 Input 的 editDeleteSelectionString 同源于 planDeleteSelection。
func editDeleteSelectionRope(r *Rope.Rope, n int, selStart int, selEnd int) (*Rope.Rope, int) {
	p := planDeleteSelection(n, selStart, selEnd)
	return applyPlanToRope(r, p)
}

// TextEditing 是文本访问抽象：Editor 用 Rope 适配，Input 用 string 适配。
// 作为编译期契约保留；编辑决策已解耦到 EditPlan，不依赖此接口的具体方法集。
type p_TextEditing interface {
	len() int
	text() string
}
