package goxlsp

// utf8boundary.go — wasm 上层坐标边界换算。
//
// 背景：GX 编辑器（widgets/editor.go）一律按 rune 计列（cursorCol / PrefixWidth /
// PickColumn），而 goxlsp 的符号表、sourcemap、类型层全部按 UTF-8 字节列计列。
// playground wasm 的 main.go 把编辑器光标列直接透传给 lsp* JSON 门面——若不在
// 边界换算，同行中文/emoji 之后的标识符定位会整体偏移（见 wasm_upper_test.go 复现）。
//
// 约定：所有 *JSON 门面方法（宿主/JS 直接调用）的 line/col 入参与返回里的
// Range.Character / Col 一律是编辑器口径的 **rune 列**；底层 *At 方法保持字节列
// 契约不变（现有单测全部按字节列编写）。换算只发生在门面这一层。
//
// 本文件只做单行文本换算；越界列由 compiler 的纯函数夹到行尾。

import "github.com/robertpanvip/gox-core/pkg/syntaxapi"

// lineAt 返回 .gx 源码第 line 行（0 基）原文；越界返回空串。
func (s *Session) lineAt(line int) string {
	ls := s.lines()
	if line < 0 || line >= len(ls) {
		return ""
	}
	return ls[line]
}

// inByteCol 把门面入参 rune 列换成底层字节列。
func (s *Session) inByteCol(line, col int) int {
	return syntaxapi.RuneColToByteCol(s.lineAt(line), col)
}

// outRuneCol 把底层字节列换成门面出参 rune 列。
func (s *Session) outRuneCol(line, col int) int {
	return syntaxapi.ByteColToRuneCol(s.lineAt(line), col)
}

// posToRune 把一个 Position 的 Character（字节列）就地换成 rune 列。
// Line 按编辑器源码取行；调用方保证 p 来自 .gx 坐标（非内嵌 std 源）。
func (s *Session) posToRune(p *Position) {
	p.Character = s.outRuneCol(p.Line, p.Character)
}

// rangeToRune 把 Range 两端 Character 从字节列换成 rune 列。
func (s *Session) rangeToRune(r *Range) {
	s.posToRune(&r.Start)
	s.posToRune(&r.End)
}
