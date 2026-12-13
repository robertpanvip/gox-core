package syntax

// 位置编码函数已迁入 pkg/syntaxapi，这里用转发函数保持全仓零改动兼容。
// 阶段 D 把调用方 import 换成 syntaxapi 后，本文件即可删除。

import "github.com/robertpanvip/gox-core/pkg/syntaxapi"

func Utf16ColToByteCol(line string, col int) int    { return syntaxapi.Utf16ColToByteCol(line, col) }
func ByteColToUtf16Col(line string, col int) int    { return syntaxapi.ByteColToUtf16Col(line, col) }
func RuneColToByteCol(line string, runeCol int) int { return syntaxapi.RuneColToByteCol(line, runeCol) }
func ByteColToRuneCol(line string, byteCol int) int { return syntaxapi.ByteColToRuneCol(line, byteCol) }
