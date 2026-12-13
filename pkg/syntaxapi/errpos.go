package syntaxapi

// errpos.go — 从编译期错误字符串中提取 GX 源码坐标，供 LSP / CLI 把诊断
// 定位到出错的 .gx 行列（而非统一落在 0,0）。
//
// GX 编译期错误（question.go / signal.go / analysis.go / destructure.go 等）
// 统一形如「行:列: 消息」（行、列 1 基），个别带文件名前缀「文件:行:列: 消息」。
// 无法解析时返回 ok=false，调用方回退到 (0,0)，保持旧行为。

import (
	"strconv"
	"strings"
)

// ParseErrorPos 解析编译错误里的源码坐标。
// 支持两种前缀：
//   - "行:列: 消息"         → 行、列（1 基）
//   - "文件:行:列: 消息"    → 行、列（1 基），文件名被忽略
//
// 返回 (line, col, ok)；行/列均为 1 基，便于调用方统一减 1 转 LSP 0 基。
func ParseErrorPos(err error) (line, col int, ok bool) {
	if err == nil {
		return 0, 0, false
	}
	s := strings.TrimSpace(err.Error())

	// 形态一：行:列: 消息
	if l, c, rest, good := parseLeadingNums(s); good && strings.HasPrefix(rest, ":") {
		return l, c, true
	}

	// 形态二：文件:行:列: 消息（文件名不含冒号，Windows 盘符场景罕见，忽略）
	if i := strings.IndexByte(s, ':'); i > 0 {
		if l, c, rest, good := parseLeadingNums(s[i+1:]); good && strings.HasPrefix(rest, ":") {
			return l, c, true
		}
	}
	return 0, 0, false
}

// parseLeadingNums 从 s 开头解析两个正整数（用 ':' 分隔），返回 (a, b, 剩余, ok)。
func parseLeadingNums(s string) (a, b int, rest string, ok bool) {
	i := strings.IndexByte(s, ':')
	if i <= 0 {
		return 0, 0, s, false
	}
	a, err := strconv.Atoi(s[:i])
	if err != nil || a <= 0 {
		return 0, 0, s, false
	}
	t := s[i+1:]
	j := strings.IndexByte(t, ':')
	if j <= 0 {
		return 0, 0, s, false
	}
	b, err = strconv.Atoi(t[:j])
	if err != nil || b <= 0 {
		return 0, 0, s, false
	}
	return a, b, t[j:], true
}
