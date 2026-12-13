package gxcore

// isIdentByte 判定字节是否属于 GX 标识符（ASCII 字母、数字、下划线）。
// 编辑器/导航层在按偏移定位标识符边界时使用纯文本扫描，不依赖语法树。
// 从已删除的旧 parse.go 中保留下来的纯文本工具，供typednav/editorapi/
// typelink/workspace 共用。
func isIdentByte(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}
