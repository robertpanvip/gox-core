// text_offset.gx — 文本 offset 单位转换的集中层（GX 权威源）。
//
// 背景（架构评审 §3.3 决策点 1）：
//   - wire 统一 UTF-8 byte offset（对齐 winit / TSF / NSTextInputClient / Web）；
//   - GoX Core 内部统一 rune offset（caretCol / selAnchor / editPlan 全是 rune）；
//   - Web composition* / macOS NSTextInputClient 还使用 UTF-16 code unit offset。
//
// 三个口径之间的转换必须**显式、集中**，不允许散落在适配层。本文件是唯一转换层。
// 约定：所有转换函数对 off<0 原样返回 -1（表示"未提供 / 由 Core 维护"），
// 对超出串长的 offset 夹紧到对应上限，绝不 panic。
package widgets

import (
	"unicode/utf16"
	"unicode/utf8"
)

// UTF8ByteToRune 把 UTF-8 byte offset 转成 rune offset（以 s 为基准）。
// 用于 wire→Core 入口：把平台字节位置转成内部 rune 位置。
 func UTF8ByteToRune(s string, off int) int {
	if off < 0 {
		return -1
	}
	if off >= len(s) {
		return len([]rune(s))
	}
	// 逐个 rune 前进，累计字节位置。byte offset 落在字符中间时回退到该字符起点
	// （RuneCountInString(s[:off]) 会把残字节算成 RuneError，必须避免）。
	bo, ro := 0, 0
	for bo < len(s) {
		_, size := utf8.DecodeRuneInString(s[bo:])
		if bo >= off {
			return ro
		}
		if bo+size > off {
			return ro // off 落在本字符内部，回退到字符起点
		}
		bo += size
		ro++
	}
	return ro
}

// RuneToUTF8Byte 把 rune offset 转成 UTF-8 byte offset（以 s 为基准）。
// 用于 Core→wire 出口：回写选区/光标给平台。
 func RuneToUTF8Byte(s string, off int) int {
	if off < 0 {
		return -1
	}
	rs := []rune(s)
	if off > len(rs) {
		return len(s)
	}
	return len(string(rs[:off]))
}

// RuneToUTF16 把 rune offset 转成 UTF-16 code unit offset（以 s 为基准）。
// emoji 等 BMP 外字符占 2 个 UTF-16 code unit，对齐 Web/TSF 的选区口径。
 func RuneToUTF16(s string, off int) int {
	if off < 0 {
		return -1
	}
	rs := []rune(s)
	if off > len(rs) {
		return len(utf16.Encode(rs))
	}
	return len(utf16.Encode(rs[:off]))
}

// UTF16ToRune 把 UTF-16 code unit offset 转成 rune offset（以 s 为基准）。
// 落在代理对中间的 offset 向下取到该字符起点（Web 平台同样按整字符处理）。
 func UTF16ToRune(s string, off int) int {
	if off < 0 {
		return -1
	}
	units := utf16.Encode([]rune(s))
	if off > len(units) {
		return len([]rune(s))
	}
	// 若落在高代理之后、低代理之前，回退到高代理位置，避免切在代理对中间。
	if off > 0 && off < len(units) &&
		utf16.IsSurrogate(rune(units[off-1])) && utf16.IsSurrogate(rune(units[off])) {
		// 相邻两个都是 surrogate：判断是否为配对（高在前低在后）。
		if units[off-1] >= 0xD800 && units[off-1] <= 0xDBFF &&
			units[off] >= 0xDC00 && units[off] <= 0xDFFF {
			off--
		}
	}
	return len(utf16.Decode(units[:off]))
}

// UTF8ByteToUTF16 把 UTF-8 byte offset 直接转成 UTF-16 code unit offset（以 s 为基准）。
// 等价于 UTF8ByteToRune → RuneToUTF16，但只解码一次。
 func UTF8ByteToUTF16(s string, off int) int {
	return RuneToUTF16(s, UTF8ByteToRune(s, off))
}
