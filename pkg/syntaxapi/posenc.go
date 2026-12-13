package syntaxapi

// posenc.go — UTF-16（LSP 默认）与 UTF-8 字节列（GX 编译器内部）的互转。
//
// GX 编译器（lexer / sourcemap / ByteOffset）一律用 UTF-8 **字节列**：
// lexer 按字节递增 col，sourcemap 记录的也是字节列。而 LSP 3.17 规定
// Position.character 默认按 UTF-16 code unit 计（未协商 positionEncoding 时）。
// 中文（BMP，UTF-8 3 字节 / UTF-16 1 单元）会让两种列号产生偏差；emoji 等
// 非 BMP 字符（UTF-8 4 字节 / UTF-16 2 单元）偏差更大。
//
// 本文件提供纯函数转换，供 LSP 层在协议边界调用。只处理单行文本（不含换行），
// 越界列夹到行尾；落在多字节字符/代理对中间的列夹到字符起点。

import (
	"unicode/utf16"
	"unicode/utf8"
)

// Utf16ColToByteCol 把一行的 UTF-16 列号（0 基，code unit）转成 UTF-8 字节列号。
func Utf16ColToByteCol(line string, col int) int {
	if col <= 0 {
		return 0
	}
	byteCol, units := 0, 0
	for i := 0; i < len(line) && units < col; {
		r, size := utf8.DecodeRuneInString(line[i:])
		w := utf16.RuneLen(r)
		if units+w > col { // 落在代理对中间 → 夹到字符起点
			return byteCol
		}
		units += w
		byteCol += size
		i += size
	}
	return byteCol
}

// ByteColToUtf16Col 把一行的 UTF-8 字节列号（0 基）转成 UTF-16 列号。
func ByteColToUtf16Col(line string, col int) int {
	if col <= 0 {
		return 0
	}
	byteCol, units := 0, 0
	for i := 0; i < len(line) && byteCol < col; {
		r, size := utf8.DecodeRuneInString(line[i:])
		if byteCol+size > col { // 落在多字节字符中间 → 夹到字符起点
			return units
		}
		byteCol += size
		units += utf16.RuneLen(r)
		i += size
	}
	return units
}

// RuneColToByteCol 把一行的 rune 列号（0 基，字符数）转成 UTF-8 字节列号。
//
// GX 编辑器（widgets/editor.go 的 PrefixWidth / PickColumn / cursorCol）一律按
// rune 计列，而 goxlsp 符号表/sourcemap 按字节计列。playground wasm 上层把
// 编辑器光标列直接透传给 lsp* API，必须在边界做 rune→字节换算，否则同行
// 中文/emoji 之后的标识符定位整体偏移。emoji（非 BMP）算 1 个 rune。
func RuneColToByteCol(line string, runeCol int) int {
	if runeCol <= 0 {
		return 0
	}
	byteCol, n := 0, 0
	for i := 0; i < len(line) && n < runeCol; {
		_, size := utf8.DecodeRuneInString(line[i:])
		n++
		byteCol += size
		i += size
	}
	return byteCol
}

// ByteColToRuneCol 把一行的 UTF-8 字节列号（0 基）转成 rune 列号。
// 落在多字节字符中间的字节列夹到该字符起点（与 ByteColToUtf16Col 同口径）。
func ByteColToRuneCol(line string, byteCol int) int {
	if byteCol <= 0 {
		return 0
	}
	bytePos, n := 0, 0
	for i := 0; i < len(line) && bytePos < byteCol; {
		_, size := utf8.DecodeRuneInString(line[i:])
		if bytePos+size > byteCol { // 落在多字节字符中间 → 夹到字符起点
			return n
		}
		bytePos += size
		n++
		i += size
	}
	return n
}
