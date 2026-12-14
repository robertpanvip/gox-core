package compiler

// type_text.go —— 类型文本规范化的统一入口。
//
// 背景：gxcore 的轻量类型图需要把绑定里的类型文本（"*T"、"[]T"、"map[K]V"、
// "chan<- T"、"Box[int]" 等）归一到可查表的「核心类型名」，用于在类型索引里
// 定位声明。这段逻辑原先以 coreTypeText 独立于 gxcore 演化，属于「第二套类型
// 语法处理器」的苗头。本文件把它收敛到 compiler（类型权威包），作为唯一入口。
//
// 注意：这是字符串层的规范化（消费 Binding.Type.String() 等已有类型文本），
// 与结构化 TypeInfo 是不同层次——不重造类型系统，只做统一的文本归一。

import "strings"

// CoreTypeText 把类型文本归一到核心类型名（剥离指针/slice/array/map/chan/
// 泛型实参），供类型索引按名定位声明。
//
// 规则：
//   - func(...)                → ""（不可查表的函数类型）
//   - *T / []T / [N]T          → T
//   - map[K]V / Box[int]       → V / Box（取元素类型 / 去类型实参）
//   - <-chan T / chan<- T      → T
//   - 普通名（Thing、f.Thing） → 原样
//
// 泛型实参本身若为复杂类型（map[K][]T、Box[map[K]V]）由循环递归处理。
func CoreTypeText(typeText string) string {
	t := strings.TrimSpace(typeText)
	if t == "" {
		return ""
	}
	for {
		switch {
		case strings.HasPrefix(t, "func("):
			return ""
		case strings.HasPrefix(t, "*"):
			t = strings.TrimSpace(t[1:])
		case strings.HasPrefix(t, "[]"):
			t = strings.TrimSpace(t[2:])
		case strings.HasPrefix(t, "<-chan"):
			t = strings.TrimSpace(strings.TrimPrefix(t, "<-chan"))
		case strings.HasPrefix(t, "chan<-"):
			t = strings.TrimSpace(strings.TrimPrefix(t, "chan<-"))
		case strings.HasPrefix(t, "chan ") || strings.HasPrefix(t, "chan\t"):
			t = strings.TrimSpace(t[4:])
		case strings.HasPrefix(t, "map") && len(t) > 3 && t[3] == '[':
			close := matchingBracket(t, 3)
			if close < 0 {
				return ""
			}
			t = strings.TrimSpace(t[close+1:])
		case t[0] == '[':
			close := matchingBracket(t, 0)
			if close < 0 {
				return ""
			}
			t = strings.TrimSpace(t[close+1:])
		default:
			// 去类型实参后缀：Box[int]、f.Box[map[K]V]（保留限定名）。
			if i := strings.Index(t, "["); i >= 0 {
				close := matchingBracket(t, i)
				if close >= 0 && strings.TrimSpace(t[close+1:]) == "" {
					t = strings.TrimSpace(t[:i])
				}
			}
			return t
		}
		if t == "" {
			return ""
		}
	}
}

// matchingBracket 返回 s[open] 的 '[' 所配对的 ']' 下标（支持嵌套），无配对返回 -1。
func matchingBracket(s string, open int) int {
	if open < 0 || open >= len(s) || s[open] != '[' {
		return -1
	}
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}
