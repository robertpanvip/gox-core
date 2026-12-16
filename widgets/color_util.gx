package widgets

// 颜色微调工具：从控件当前底色派生 hover / active 态颜色。
//
// 后端（Rust/TinySkia/Web）支持 &:hover / &:active 伪状态子表覆盖，子表值是
// 一串紧凑 JSON（如 `{"bg":"#3a8cff"}`）。控件层只需在动态属性插槽里给出这串
// JSON，后端命中节点时自动覆盖同名 props。这里负责生成子表里需要的颜色值。
//
// 设计要点：
//   - 亮度感知：深色底 hover 时提亮、浅色底 hover 时压暗，保证任何主题下都有
//     肉眼可见的反馈；active 永远比 hover 再深一档，符合「按下=变暗」的直觉。
//   - 保留 alpha：#rrggbbaa 的透明度通道原样透传，不参与亮度计算。
//   - 容错：非法/空颜色原样返回，绝不生成空串导致后端把底色覆盖成透明。

import (
	"fmt"
	"strconv"
	"strings"
)

// clampByte 把整数钳制到 [0,255]。
func clampByte(v int) int {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return v
}

// parseHexColor 解析 #rgb / #rrggbb / #rrggbbaa，返回 r,g,b,a(0-255) 与是否合法。
// alpha 缺省按 255（不透明）。
func parseHexColor(s string) (r, g, b, a int, ok bool) {
	t := strings.TrimSpace(s)
	if len(t) == 0 || t[0] != '#' {
		return 0, 0, 0, 0, false
	}
	h := t[1:]
	expand := func(x string) (int, bool) {
		v, err := strconv.ParseUint(x, 16, 8)
		return int(v), err == nil
	}
	switch len(h) {
	case 3: // #rgb → #rrggbb
		rs, gs, bs := string([]byte{h[0], h[0]}), string([]byte{h[1], h[1]}), string([]byte{h[2], h[2]})
		var good bool
		r, good = expand(rs)
		if !good {
			return 0, 0, 0, 0, false
		}
		g, good = expand(gs)
		if !good {
			return 0, 0, 0, 0, false
		}
		b, good = expand(bs)
		if !good {
			return 0, 0, 0, 0, false
		}
		return r, g, b, 255, true
	case 6, 8:
		r, ok = expand(h[0:2])
		if !ok {
			return 0, 0, 0, 0, false
		}
		g, ok = expand(h[2:4])
		if !ok {
			return 0, 0, 0, 0, false
		}
		b, ok = expand(h[4:6])
		if !ok {
			return 0, 0, 0, 0, false
		}
		a = 255
		if len(h) == 8 {
			a, ok = expand(h[6:8])
			if !ok {
				return 0, 0, 0, 0, false
			}
		}
		return r, g, b, a, true
	}
	return 0, 0, 0, 0, false
}

// formatHexColor 组装成 #rrggbbaa；alpha==255 时输出更短的 #rrggbb。
func formatHexColor(r, g, b, a int) string {
	if a >= 255 {
		return fmt.Sprintf("#%02x%02x%02x", clampByte(r), clampByte(g), clampByte(b))
	}
	return fmt.Sprintf("#%02x%02x%02x%02x", clampByte(r), clampByte(g), clampByte(b), clampByte(a))
}

// relativeLuma 返回感知亮度（0-255），用于判定深色底还是浅色底。
func relativeLuma(r, g, b int) int {
	return (299*r + 587*g + 114*b) / 1000
}

// shiftHex 把颜色 RGB 通道各加 delta（钳制 0-255），alpha 原样保留。
// 非法颜色原样返回。
func shiftHex(color string, delta int) string {
	r, g, b, a, ok := parseHexColor(color)
	if !ok {
		return color
	}
	return formatHexColor(clampByte(r+delta), clampByte(g+delta), clampByte(b+delta), a)
}

// stateColor 从控件底色派生交互态颜色。
//   - hover：深色底提亮 +26，浅色底压暗 -20，确保可见反馈；
//   - active：在 hover 基础上再压暗一档（深色底 +10、浅色底 -34），表示按下。
//
// 非法颜色原样返回（后端覆盖成非法色会退化为忽略，至少不改变原底色语义）。
func stateColor(base string, active bool) string {
	r, g, b, a, ok := parseHexColor(base)
	if !ok {
		return base
	}
	luma := relativeLuma(r, g, b)
	delta := 26
	if luma > 140 {
		delta = -20
	}
	if active {
		if luma > 140 {
			delta = -34
		} else {
			delta = 10
		}
	}
	return formatHexColor(clampByte(r+delta), clampByte(g+delta), clampByte(b+delta), a)
}

// pseudoBgStyle 生成 &:hover / &:active 需要的 JSON 子表：把 bg 与 border 同步
// 设成同一交互色（实色按钮 border 与 bg 同色，避免 hover 后露出一圈旧色边框）。
// base 是任意类型（通常是 getter 返回的 string），用 fmt.Sprint 兜底取值。
func pseudoBgStyle(base any, active bool) any {
	c := stateColor(fmt.Sprint(base), active)
	if c == "" {
		return `{}`
	}
	// c 由本包生成，只含 #hex 与字母数字，无需再转义。
	return `{"bg":"` + c + `","border":"` + c + `"}`
}

// pseudoStateColor 返回控件的交互态颜色（hover/active），供 GX 的
// `style={{hover: {bg: ..., border: ...}}}` 对象字面量使用。
// 与 pseudoBgStyle 同源（stateColor），但返回纯颜色串而非 JSON 子表——
// 这样 GX 编译器能把整个 style 对象转成强类型 scene.Style，
// 由 Style.Props() 生成后端协议键 `&:hover`（gx 唯一来源，产物零手工补丁）。
func pseudoStateColor(base any, active bool) string {
	return stateColor(fmt.Sprint(base), active)
}
