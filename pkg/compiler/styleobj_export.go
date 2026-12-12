package compiler

import "strings"

// styleobj_export.go —— 把 style 对象字面量的强类型降级能力以稳定接口暴露给
// 旁路生成方（pkg/frontast）。字段映射、数字转字符串、伪状态递归、transition/
// animation lower 全部复用 styleObjToTokens 这一份真相，不另建映射表。

// LowerStyleObj 把 JSX style 属性的对象字面量文本（含两端花括号）降级成
// `<typeName>{...}` 的 Go 表达式文本。ok=false 表示文本不是可识别的对象字面量
// （未知字段/伪状态值非法等），调用方按既有退化路径处理。
//
// typeName 是 host 侧从元素属性契约声明读出的 style 字段类型名（如
// "scene.Style"）；为空时用默认 "scene.Style"。伪状态递归里的 &scene.Style{...}
// 会一并替换为同一类型名，保证整棵产物类型一致。替换是文本级的，对默认类型名
// 幂等，不触碰 compiler 内部的映射/lower 真相。
//
// 使用最小 jsxSceneCtx：不挂诊断回投口（静默）、无 sig 表（值表达式按原文输出），
// 与 frontast 自己的 pub/sig 横切互不干扰——frontast 拿到文本后再对值片段做横切。
func LowerStyleObj(raw string, typeName string) (text string, ok bool) {
	ctx := &jsxSceneCtx{}
	toks, ok := styleObjToTokens(raw, Pos{}, ctx)
	if !ok {
		return "", false
	}
	var b strings.Builder
	for _, t := range toks {
		if t.Kind == EOF {
			continue
		}
		b.WriteString(t.Text)
	}
	out := b.String()
	if typeName != "" && typeName != "scene.Style" {
		out = strings.ReplaceAll(out, "scene.Style", typeName)
	}
	return out, true
}
