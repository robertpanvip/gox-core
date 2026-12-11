package compiler

import (
	"fmt"
	"strings"
)

// fieldmethod.go — 同名字段/方法调用歧义诊断。
//
// GX 规则：同一 struct 类型内，当字段名与方法名（源码书写名，大小写敏感）完全
// 相同、且字段本身是「函数类型」时禁止。理由：
//   - 字段是函数类型时，调用点 s.name(...) 无法区分「调用同名字段函数」与
//     「调用同名方法」，编译器只能靠大小写/pub 状态猜，猜错即产出语义错误的代码；
//   - 若字段是普通值（如 string / int），s.name 读字段、s.name() 调方法，靠括号
//     天然区分，允许同名——Go 侧靠 pub 大小写错开 emit 名即可共存。
//
// 大小写不同的同名（字段 onOutput / 方法 OnOutput）天然无歧义，不报。

// checkFieldMethodNameCollision 扫描原始 token 流，对每个方法声明解析其 receiver
// 类型与方法名，若该类型存在「同名的函数类型字段」则追加一条诊断。
//
// 必须在任何 transform 之前调用（此刻方法名、字段名都是源码书写名，未被 pub
// 提升或大小写降级）。receiver 类型剥指针 '*' 与泛型实参 '[T]' 后与 structScopes
// 的 key 对齐（key 是不带指针/实参的类型名）。
func checkFieldMethodNameCollision(toks []Token, b *Bindings) []GXDiagnostic {
	var diags []GXDiagnostic
	if b == nil {
		return diags
	}
	// 字段类型文本表（字段名 → 类型）：判定同名字段是否为函数类型。
	structs := collectStructTypes(toks)
	for i := 0; i < len(toks); i++ {
		if !toks[i].is("func") {
			continue
		}
		ro, rc, ok := funcReceiverParens(toks, i)
		if !ok {
			continue // 普通函数，无 receiver
		}
		ni := funcNameAt(toks, i)
		if ni < 0 || ni >= len(toks) {
			continue
		}
		methodName := toks[ni].Text
		recvType := recvTypeNameFromParams(toks, ro, rc)
		if recvType == "" || methodName == "" {
			continue
		}
		fs := b.structScopes[recvType]
		if fs == nil {
			continue
		}
		// 确认存在同名字段声明（Binding 视角，大小写敏感）。
		isField := false
		for _, bd := range fs.Bindings[methodName] {
			if bd.Kind == BkField {
				isField = true
				break
			}
		}
		if !isField {
			continue
		}
		// 只有「函数类型字段」才与方法构成调用歧义；普通值字段允许同名。
		info := structs[recvType]
		if info == nil || !isFuncTypeText(info.fields[methodName]) {
			continue
		}
		diags = append(diags, GXDiagnostic{
			Pos:  toks[ni].Pos,
			Code: "field-method-call-ambiguity",
			Message: fmt.Sprintf(
				"结构体 %s 的函数字段 %q 与方法 %q 同名，调用点 s.%s(...) 无法区分是调用字段还是方法；请将字段或方法改名用大小写区分（如字段 %s / 方法 %s）",
				recvType, methodName, methodName, methodName, methodName, upperFirst(methodName)),
		})
	}
	return diags
}

// isFuncTypeText 判断类型文本是否为函数类型（func(...) 形态），剥前导 '*'。
// 用于区分「函数字段」（与方法调用构成歧义）与普通值字段（允许同名）。
func isFuncTypeText(typ string) bool {
	t := strings.TrimSpace(typ)
	t = strings.TrimPrefix(t, "*")
	return strings.HasPrefix(strings.TrimSpace(t), "func(")
}

// recvTypeNameFromParams 从 receiver 参数括号 [ro,rc) 提取类型基座名：
//   - (s *T)     → "T"
//   - (s T)      → "T"
//   - (s *T[P])  → "T"（剥泛型实参）
func recvTypeNameFromParams(toks []Token, ro, rc int) string {
	pbs := parseParamBindings(toks, ro, rc)
	if len(pbs) == 0 {
		return ""
	}
	typ := paramsTypeText(toks, ro, rc, pbs[0])
	typ = strings.TrimSpace(typ)
	typ = strings.TrimPrefix(typ, "*")
	// 泛型实参：T[P] / T[P, Q] → T
	if idx := strings.IndexAny(typ, "["); idx >= 0 {
		typ = typ[:idx]
	}
	return strings.TrimSpace(typ)
}
