package compiler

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
