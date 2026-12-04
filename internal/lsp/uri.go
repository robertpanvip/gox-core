package lsp

// 路径 → LSP file URI 的统一转换。
//
// LSP 规范（RFC 8089）要求 file URI 的路径分隔符必须是正斜杠，即使在
// Windows 上也是 file:///C:/... ——绝不能是 "file://" + filepath.Join 拼出的
// file://C:\...（反斜杠 + 盘符前缺第三个斜杠）。后者在 Windows 下会让
// "URI 是否指向 GOROOT/src/fmt" 这类断言（含 /src/fmt/）失败。
//
// 这里不依赖 filepath.ToSlash（它只在 Go 构建目标为 Windows 时反转义杠，
// 跨平台单测无法覆盖），而是显式把 \ 替换为 /，保证同一份逻辑在任何
// 主机上都能把 Windows 风格路径规范化。

import (
	"net/url"
	"strings"
)

// pathToFileURI 把本机绝对路径（Unix 或 Windows 风格）转成规范 file URI：
//   - /usr/local/go/src/fmt/print.go → file:///usr/local/go/src/fmt/print.go
//   - C:\Go\src\fmt\print.go         → file:///C:/Go/src/fmt/print.go
//   - C:\Program Files\Go\...        → file:///C:/Program%20Files/Go/...（空格转义）
//
// 盘符（单字母后跟冒号）补前导 /，使 "file://" + path 得到规范的三斜杠。
func pathToFileURI(p string) string {
	s := strings.ReplaceAll(p, `\`, "/")
	if len(s) >= 2 && s[1] == ':' && isASCIILetter(s[0]) {
		s = "/" + s
	}
	return (&url.URL{Scheme: "file", Path: s}).String()
}

func isASCIILetter(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}
