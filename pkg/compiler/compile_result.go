// compile_result.go —— InvalidGo 语法闸门（对齐 syntax.Result.Validate）。
//
// GenerateGoFromTree 保持原签名（只返回 string）以兼容既有调用/测试；本文件提供
// 一个可选的包装 API：GenerateGoResult 返回 GoSource + 诊断 + InvalidGo 标志。
// 闸门用标准库 go/parser 只查语法（与 syntax.Validate 同口径），不查类型/符号；
// 语法非法时置 InvalidGo=true，但 GoSource 保留不清空（LSP parse 诊断依赖）。
// go/parser 是纯标准库，无工具链/子进程依赖，wasm 下可用。
package compiler

import (
	"fmt"
	goparser "go/parser"
	"go/token"

	"github.com/robertpanvip/gox-core/pkg/sourcemap"
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// CompileResult 是 compiler 的完整生成结果，字段与 syntax.Result 一一对应。
// 注意：生产级入口 Compile* 还会填充 File / SourceMap / Analysis；轻量包装
// GenerateGoResult 只填 GoSource / Diags / InvalidGo（兼容既有调用与测试）。
type CompileResult struct {
	File      string               // 源文件名（生产级入口填充）
	GoSource  string               // 生成的 Go 文本（语法非法时也保留）
	SourceMap *sourcemap.SourceMap // 基于 AST span 的行列映射（生产级入口填充）
	Analysis  syntaxapi.Analyzer   // GX 语义层（token/AST 实现皆可通过中立接口填充）
	Diags     []Diag               // compiler 自身只读诊断
	InvalidGo bool                 // go/parser 语法校验失败标志（对齐 syntax.Result.InvalidGo）
}

// Validate 用 Go 解析器校验生成源码的语法（不检查类型/符号），与
// syntax.Result.Validate 同口径。生产调用点从 syntax.Compile* 改为
// compiler.Compile* 后仍可调用本方法，保持一致的错误处理路径。
func (r *CompileResult) Validate() error {
	if r == nil {
		return fmt.Errorf("nil result")
	}
	_, err := goparser.ParseFile(token.NewFileSet(), r.File, r.GoSource, goparser.AllErrors)
	return err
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
