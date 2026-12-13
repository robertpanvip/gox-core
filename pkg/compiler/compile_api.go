// compile_api.go —— compiler 的生产级编译入口。
//
// 设计（「切换到 AST 方式」已完成的现状）：
//   - GoSource / SourceMap 完全由 compiler 的只读 AST + EmitWithMap 生成：代码生成
//     走 AST，前端经 ParseContext 只解析一次（frontend_context.go）。
//   - Analysis 由 AST 语义层 AstAnalysis 提供（符号表 / 收窄 / 诊断），与旧 token
//     语义管线的核心查询面经契约对拍严格相等；语义值全部来自只读 AST。
//   - InvalidGo 由 compiler 自己的 go/parser 闸门判定（同 compile_result.go 口径）。
//
// CLI / module / LSP 消费本入口后，res.SourceMap / res.Analysis / res.InvalidGo
// 全部保有，行为与旧管线等价。
package compiler

import (
	goparser "go/parser"
	"go/token"

	"github.com/robertpanvip/gox-core/pkg/sourcemap"
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// Compile 以默认 module 转译（生产入口族的基础形态）。
func Compile(file, src string) (*CompileResult, error) {
	return CompileWithModule(file, src, syntaxapi.DefaultModule)
}

// CompileWithModule 以指定 module 转译（runtime import 路径前缀可覆盖）。
func CompileWithModule(file, src, module string) (*CompileResult, error) {
	return CompileWithProjectContracts(file, src, module, nil, nil)
}

// CompileWithProject 携带跨文件 import 来源表（import-case 诊断用）。
func CompileWithProject(file, src, module string, imports map[string]syntaxapi.ImportInfo) (*CompileResult, error) {
	return CompileWithProjectContracts(file, src, module, imports, nil)
}

// CompileWithContracts 携带同包组件契约（跨文件组件调用命中 struct props）。
func CompileWithContracts(file, src, module string, contracts *syntaxapi.ContractSnapshot) (*CompileResult, error) {
	return CompileWithProjectContracts(file, src, module, nil, contracts)
}

// CompileWithProjectContracts 同时携带 import 来源表与同包组件契约。
// GoSource/SourceMap 走 compiler AST；Analysis 走 AST 语义层 AstAnalysis；
// 前端经 ParseContext 只解析一次，AstAnalysis / Emitter / Diagnose 共享同一 Resolver。
func CompileWithProjectContracts(file, src, module string, imports map[string]syntaxapi.ImportInfo, contracts *syntaxapi.ContractSnapshot) (*CompileResult, error) {
	// 1) 前端上下文：tokenize/parse/annotate/resolve 各一次（frontend_context.go），
	//    下面的 AstAnalysis / Emitter / Diagnose 全部共享同一棵树与同一个 Resolver。
	//    携带跨文件契约时注入快照：跨文件组件调用命中 struct props 契约 + 默认值补全。
	fe := ParseContext(src)
	root := fe.Root

	// 2) 语义层：阶段 D 起生产路径改由 AST 语义层 AstAnalysis 接管（阶段 B 契约
	//    对拍已锁定其与旧 syntax.Analysis 的核心查询面严格相等）。全部语义来自
	//    只读 AST（Node.Bind / infer / FuncView / NTypeGuard / Diagnose），不再跑
	//    token 语义管线。接口类型为 syntaxapi.Analyzer，调用点零改动。
	analysis := NewAstAnalysisWithImports(root, src, imports)

	ctx := NewEmitCtx(root)
	if contracts != nil {
		ctx = NewEmitCtxWithSnapshot(root, contracts)
	}
	gen := NewEmitter(ctx).EmitWithMap(root)
	res := &CompileResult{
		File:      file,
		GoSource:  gen.Text,
		SourceMap: spansToSourceMap(file, gen.Spans, gen.Text),
		Analysis:  analysis,
		Diags:     Diagnose(root),
	}
	res.InvalidGo = invalidGo(file, gen.Text)
	return res, nil
}

// CompileScene 保留为 Compile 的同义入口（scene 时代命名兼容）。
func CompileScene(file, src string) (*CompileResult, error) { return Compile(file, src) }

// invalidGo 用 go/parser 校验语法（与 syntax.Result.Validate 同口径）。
func invalidGo(file, goSrc string) bool {
	_, err := goparser.ParseFile(token.NewFileSet(), file, goSrc, goparser.AllErrors)
	return err != nil
}

// spansToSourceMap 把 compiler 主 Emit 路径采集的 []SourceSpan 转成 compiler 消费的
// *sourcemap.SourceMap。OutStart（输出字节偏移）换算成输出行列；SrcStart 直接用
// 源码 Pos 的行列（叶子的 Pos 由 Lexer 按字节列给出，与 compiler emit 同口径）。
func spansToSourceMap(file string, spans []SourceSpan, text string) *sourcemap.SourceMap {
	raw := make([]sourcemap.RawMapping, 0, len(spans))
	// 预计算每个输出字节偏移对应的行/列。1 基，列按字节（与 compiler emitWithCase 一致）。
	line, col := 1, 1
	cursor := 0
	lineStart := 0
	posAt := func(off int) (int, int) {
		// spans 按输出顺序递增，cursor 单调推进即可。
		for cursor < off && cursor < len(text) {
			if text[cursor] == '\n' {
				line++
				col = 1
				lineStart = cursor + 1
			} else {
				col++
			}
			cursor++
		}
		if off <= lineStart && line > 1 {
			return line - 1, 1
		}
		return line, col
	}
	for _, sp := range spans {
		if sp.Origin == nil || sp.SrcStart.Line <= 0 {
			continue
		}
		outLine, outCol := posAt(sp.OutStart)
		raw = append(raw, sourcemap.RawMapping{
			OutLine: outLine, OutCol: outCol,
			InLine: sp.SrcStart.Line, InCol: sp.SrcStart.Col,
		})
	}
	return sourcemap.Build(file, raw)
}
