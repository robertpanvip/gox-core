// compile_result.go —— InvalidGo 语法闸门（对齐 compiler.Result.Validate）。
//
// GenerateGoFromTree 保持原签名（只返回 string）以兼容既有调用/测试；本文件提供
// 一个可选的包装 API：GenerateGoResult 返回 GoSource + 诊断 + InvalidGo 标志。
// 闸门用标准库 go/parser 只查语法（与 compiler.Validate 同口径），不查类型/符号；
// 语法非法时置 InvalidGo=true，但 GoSource 保留不清空（LSP parse 诊断依赖）。
// go/parser 是纯标准库，无工具链/子进程依赖，wasm 下可用。
package frontast

import (
	goparser "go/parser"
	"go/token"
)

// CompileResult 是 frontast 的完整生成结果（带诊断与语法闸门）。
type CompileResult struct {
	GoSource  string // 生成的 Go 文本（语法非法时也保留）
	Diags     []Diag // 诊断列表（含 jsx-comp-undeclared / for-not-list / sig 安全等）
	InvalidGo bool   // go/parser 语法校验失败标志（对齐 compiler.Result.InvalidGo）
}

// GenerateGoResult 从只读树生成 Go 并做只读诊断 + InvalidGo 语法闸门。
// 这是 GenerateGoFromTree 的增强包装：产物字符串完全一致，额外给出诊断与闸门标志。
func GenerateGoResult(root *Node) CompileResult {
	goSrc := GenerateGoFromTree(root)
	diags := Diagnose(root)
	res := CompileResult{GoSource: goSrc, Diags: diags}
	if _, err := goparser.ParseFile(token.NewFileSet(), "in.gx", goSrc, goparser.AllErrors); err != nil {
		res.InvalidGo = true
	}
	return res
}
