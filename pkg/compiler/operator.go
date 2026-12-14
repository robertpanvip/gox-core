// operator.go —— 写运算符语义的唯一权威来源。
//
// 这里集中维护"写操作/复合赋值/自增自减"的识别口径，供 Diagnose（诊断层）与
// Emitter（降级层）共用。同一种语言语义只允许一个权威定义，其他模块只能派生
// 或消费，避免多套清单随语言扩展漂移。
//
// 注意与职责不同的表区分，不要强行合并：
//   - ast_parser_expr.go 的 operatorTable.assign 是 Parser 建树用的运算符分类
//     （含 ':='、不含 '++/--'）；
//   - ast_parser_special.go 的 lambdaContinuesAfter 是 λ 跨行续行判断
//     （含 '.' '?' ':' 等非赋值符号）。
//
// 它们服务于不同阶段与语义，集合天然不同，保持各自独立。
package compiler

import "strings"

// isWriteOpText 判断一个运算符文本是否表示"写操作"：
// 简单赋值 '='、全部复合赋值、自增 '++'、自减 '--'。
//
// 这是写操作识别的唯一权威。Emitter 的复合赋值判定（isFlatCompoundOp）从此派生，
// 诊断层的跨线程 sig 写检查（checkCrossThreadSigWrite）直接消费。
func isWriteOpText(op string) bool {
	switch strings.TrimSpace(op) {
	case "=", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "<<=", ">>=", "&^=", "++", "--":
		return true
	}
	return false
}

// isFlatCompoundOp 判断 sig 复合写需展开的运算符（'=','++','--' 之外的写运算符）。
// 从权威 isWriteOpText 派生，只剔除简单赋值与自增自减，不维护独立清单。
func isFlatCompoundOp(op string) bool {
	o := strings.TrimSpace(op)
	return o != "=" && o != "++" && o != "--" && isWriteOpText(o)
}
