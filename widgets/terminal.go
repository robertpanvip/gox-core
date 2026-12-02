package widgets

import Signal "github.com/robertpanvip/gox-core/runtime/signal"

import (
	"fmt"
	gxscene "github.com/robertpanvip/gox-core/runtime/scene"
	"strings"
)

// ---- 内置终端面板（Console）----
//
// 一个苹果风格的输出终端组件：程序内的 println / print / 日志输出统一显示
// 在这里，替代「输出没有地方看」的窘境。与 gox-term（独立桌面 shell 程序）
// 不同，这是**进程内输出面板**——不跑 shell、不占 PTY，纯展示 + 可订阅：
//
//   - Print / Println / Printf：写入缓冲并触发面板刷新（sig 驱动）
//   - OnOutput：输出钩子——web 装配层可借此把同一份输出转发到浏览器
//     DevTools console（桌面端可转发到系统日志）
//   - RunMark：加分隔行，标记一段输出的来源（playground 每次 Run 一条）
//   - Clear：清屏
//
// 缓冲按 maxLines 环形裁剪（默认 500 行），长时间输出不会无限膨胀。
// 多实例隔离：每个 TerminalState 互不共享，可在同一 App 内并存多个。

type TerminalState struct {
	text Signal.Signal[string]
	onOutput func(string)
	maxLines int
}

// NewTerminal 创建一个终端实例。
func NewTerminal() *TerminalState {
	return &TerminalState{maxLines: 500, text: Signal.New("")}
}

// OnOutput 注册输出钩子（非响应式：注册发生在建树前，不参与渲染）。
// fn 收到的文本与 Print 写入的内容一致（含换行），nil 解除钩子。
func (s *TerminalState) OnOutput(fn func(string)) {
	s.onOutput = fn
}

// Print 追加文本（不自动换行）。触发面板刷新与输出钩子。
func (s *TerminalState) Print(text string) {
	if text == "" {
		return
	}
	s.text( s.text() + text)
	s.trim()
	if s.onOutput != nil {
		s.onOutput(text)
	}
}

// Println 追加一行。
func (s *TerminalState) Println(text string) {
	s.Print(text + "\n")
}

// Printf 按 fmt 语义格式化后追加：%v/%d/%s/%t 按 %v 规则展开（fmt.Sprintf）。
func (s *TerminalState) Printf(format string, args ...any) {
	s.Print(fmt.Sprintf(format, args...))
}

// RunMark 写一条分隔行，标记一段输出的起点（如每次 Run）。
func (s *TerminalState) RunMark(label string) {
	s.Print("── " + label + " ──\n")
}

// Clear 清屏。
func (s *TerminalState) Clear() {
	s.text( "")
}

// Text 返回当前缓冲全文（测试/导出用）。
func (s *TerminalState) Text() string {
	return s.text()
}

// LineCount 返回当前内容行数（标题栏展示）：非空内容至少 1 行，
// 末尾不带换行的残行也计入。
func (s *TerminalState) LineCount() int {
	t := s.text()
	if t == "" {
		return 0
	}
	n := strings.Count(t, "\n")
	if !strings.HasSuffix(t, "\n") {
		n++
	}
	return n
}

// trim 按 maxLines 裁剪：保留最后 N 行。
func (s *TerminalState) trim() {
	n := s.maxLines
	if n <= 0 {
		return
	}
	for i := 0; i < 8; i++ { // 多裁一轮防御长粘贴
		lines := strings.Count(s.text(), "\n")
		if lines <= n {
			return
		}
		idx := indexNthNewline(s.text(), lines-n+1)
		if idx < 0 {
			return
		}
		s.text( s.text()[idx+1:])
	}
}

// indexNthNewline 返回第 nth 个 '\n' 的下标（nth 从 1 起），找不到返回 -1。
func indexNthNewline(s string, nth int) int {
	count := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			count++
			if count == nth {
				return i
			}
		}
	}
	return -1
}

// ---- 视图 ----

// Terminal 渲染终端面板。props:
//
//	state  *TerminalState  必填：终端实例
//	height string          内容区高度（CSS 值，默认 "160"）
//	title  string          标题（默认 "Console"）
//	collapsed bool         初始收起（只显示标题栏）
type TerminalProps struct {
	State Signal.Signal[*TerminalState]
	Height Signal.Signal[string] 
	Title Signal.Signal[string] 
}

func Terminal(props TerminalProps) *gxscene.Instance {
	h := props.Height()
	if h == "" {
		h = "160"
	}
	t := props.Title()
	if t == "" {
		t = "Console"
	}

	// 行数徽标（sig 驱动：每次输出刷新）。
	linesText := func() string {
		if st := props.State(); st != nil {
			return fmt.Sprintf("%d 行", st.LineCount())
		}
		return ""
	}
	bodyText := func() string {
		if st := props.State(); st != nil {
			return st.Text() // 方法读：Text 内部走 sig 读（避免 getter 闭包内跨变量 sig 字段推断缺口）
		}
		return ""
	}
	return gxscene.Render(gxscene.Template{Ops:[]gxscene.Op{gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"column",Key:"flex-direction",},gxscene.Op{Code:gxscene.OpAttr,Arg:"0",Key:"gap",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border-radius",Slot:0,},gxscene.Op{Code:gxscene.OpAttr,Arg:"hidden",Key:"overflow",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"border-width",Slot:1,},gxscene.Op{Code:gxscene.OpAttr,Arg:"#3a3f4b",Key:"border",},gxscene.Op{Code:gxscene.OpAttr,Arg:"0 1 4 rgba(0,0,0,0.25)",Key:"box-shadow",},gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"row",Key:"flex-direction",},gxscene.Op{Code:gxscene.OpAttr,Arg:"8",Key:"gap",},gxscene.Op{Code:gxscene.OpAttr,Arg:"6 10",Key:"padding",},gxscene.Op{Code:gxscene.OpAttr,Arg:"#2a2e37",Key:"bg",},gxscene.Op{Code:gxscene.OpAttr,Arg:"center",Key:"align-items",},gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"8",Key:"size",},gxscene.Op{Code:gxscene.OpAttr,Arg:"#ff5f57",Key:"bg",},gxscene.Op{Code:gxscene.OpAttr,Arg:"4",Key:"border-radius",},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"8",Key:"size",},gxscene.Op{Code:gxscene.OpAttr,Arg:"#febc2e",Key:"bg",},gxscene.Op{Code:gxscene.OpAttr,Arg:"4",Key:"border-radius",},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"8",Key:"size",},gxscene.Op{Code:gxscene.OpAttr,Arg:"#28c840",Key:"bg",},gxscene.Op{Code:gxscene.OpAttr,Arg:"4",Key:"border-radius",},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpElem,Arg:"span",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"font-size",Slot:2,},gxscene.Op{Code:gxscene.OpAttr,Arg:"bold",Key:"weight",},gxscene.Op{Code:gxscene.OpAttr,Arg:"#8b919e",Key:"color",},gxscene.Op{Code:gxscene.OpDynChild,Slot:3,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpElem,Arg:"span",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"font-size",Slot:4,},gxscene.Op{Code:gxscene.OpAttr,Arg:"#5d6470",Key:"color",},gxscene.Op{Code:gxscene.OpDynChild,Slot:5,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpElem,Arg:"div",},gxscene.Op{Code:gxscene.OpAttr,Arg:"#1d2129",Key:"bg",},gxscene.Op{Code:gxscene.OpAttr,Arg:"8 10",Key:"padding",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"height",Slot:6,},gxscene.Op{Code:gxscene.OpAttr,Arg:"auto",Key:"overflow",},gxscene.Op{Code:gxscene.OpAttr,Arg:"pre",Key:"white-space",},gxscene.Op{Code:gxscene.OpDynAttr,Key:"font-family",Slot:7,},gxscene.Op{Code:gxscene.OpDynAttr,Key:"font-size",Slot:8,},gxscene.Op{Code:gxscene.OpAttr,Arg:"#a8d8b9",Key:"color",},gxscene.Op{Code:gxscene.OpDynChild,Slot:9,},gxscene.Op{Code:gxscene.OpClose,},gxscene.Op{Code:gxscene.OpClose,},},N:10,}, func() any{ return RadiusCard }, func() any{ return HairlineWidth }, func() any{ return FontFootnote }, func() any{ return t }, func() any{ return FontFootnote }, func() any{ return linesText() }, func() any{ return h }, func() any{ return terminalFontFamily }, func() any{ return FontFootnote }, func() any{ return bodyText() })
}

// 终端面板的动态槽位（与 Terminal 中的 ops 序列严格对应）。
const (
	titleSlotIdx = 0
	linesSlotIdx = 1
	textSlotIdx  = 2
)

// terminalFontFamily 终端等宽字体栈。
const terminalFontFamily = "ui-monospace, SFMono-Regular, Menlo, Consolas, monospace"
