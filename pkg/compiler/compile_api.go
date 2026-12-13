// compile_api.go —— compiler 的生产级编译入口（对齐 syntax.Result 契约）。
//
// 设计（用户钦定「切换到 AST 方式」的落地）：
//   - GoSource / SourceMap 完全由 compiler 的只读 AST + EmitWithMap 生成——这是切换的
//     核心：代码生成走 AST，不再走 compiler 的 token 流 desugar。
//   - Analysis 复用 syntax 的权威语义层（符号表 / 收窄 / 诊断）。Analysis 表达的是
//     GX 源码语义，坐标基于源码，与「用哪条管线生成 Go」无关，可安全复用；且 compiler
//     本就复用 syntax.Lexer / Oracle，不重复造语义状态机。
//   - InvalidGo 由 compiler 自己的 go/parser 闸门判定（同 compile_result.go 口径）。
//
// 这样 CLI / module / LSP 切到 compiler 后，res.SourceMap / res.Analysis / res.InvalidGo
// 全部保有，行为与旧管线等价，唯独 GoSource 的生成引擎换成了 AST。
package compiler

import (
	goparser "go/parser"
	"go/token"

	"github.com/robertpanvip/gox-core/pkg/sourcemap"
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// Compile 以默认 module 转译，签名/语义对齐 syntax.Compile。
func Compile(file, src string) (*CompileResult, error) {
	return CompileWithModule(file, src, syntaxapi.DefaultModule)
}

// CompileWithModule 以指定 module 转译，对齐 syntax.CompileWithModule。
func CompileWithModule(file, src, module string) (*CompileResult, error) {
	return CompileWithProjectContracts(file, src, module, nil, nil)
}

// CompileWithProject 携带跨文件 import 来源表，对齐 syntax.CompileWithProject。
func CompileWithProject(file, src, module string, imports map[string]syntaxapi.ImportInfo) (*CompileResult, error) {
	return CompileWithProjectContracts(file, src, module, imports, nil)
}

// CompileWithContracts 携带同包组件契约，对齐 syntax.CompileWithContracts。
func CompileWithContracts(file, src, module string, contracts *syntaxapi.ContractSnapshot) (*CompileResult, error) {
	return CompileWithProjectContracts(file, src, module, nil, contracts)
}

// CompileWithProjectContracts 同时携带 import 来源表与同包组件契约，对齐
// syntax.CompileWithProjectContracts。GoSource/SourceMap 走 compiler AST；
// Analysis 走 compiler 权威语义层。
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

// CompileScene 保留为 Compile 的同义入口，对齐 syntax.CompileScene。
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
