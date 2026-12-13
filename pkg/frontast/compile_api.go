// compile_api.go —— frontast 的生产级编译入口（对齐 compiler.Result 契约）。
//
// 设计（用户钦定「切换到 AST 方式」的落地）：
//   - GoSource / SourceMap 完全由 frontast 的只读 AST + EmitWithMap 生成——这是切换的
//     核心：代码生成走 AST，不再走 compiler 的 token 流 desugar。
//   - Analysis 复用 compiler 的权威语义层（符号表 / 收窄 / 诊断）。Analysis 表达的是
//     GX 源码语义，坐标基于源码，与「用哪条管线生成 Go」无关，可安全复用；且 frontast
//     本就复用 compiler.Lexer / Oracle，不重复造语义状态机。
//   - InvalidGo 由 frontast 自己的 go/parser 闸门判定（同 compile_result.go 口径）。
//
// 这样 CLI / module / LSP 切到 frontast 后，res.SourceMap / res.Analysis / res.InvalidGo
// 全部保有，行为与旧管线等价，唯独 GoSource 的生成引擎换成了 AST。
package frontast

import (
	goparser "go/parser"
	"go/token"
	"os"

	"github.com/robertpanvip/gox-core/pkg/compiler"
	"github.com/robertpanvip/gox-core/pkg/sourcemap"
)

// InstallDefaultFrontend 把 AST 前端装为生产默认，供 CLI / LSP / CABI 等入口在
// 初始化阶段调用一次。默认走 AST；设置 GOX_FRONTEND=compiler（或 token/legacy）
// 时回退到旧 token 流管线，作为灰度回滚开关。
func InstallDefaultFrontend() {
	switch os.Getenv("GOX_FRONTEND") {
	case "compiler", "token", "legacy":
		return
	default:
		InstallAsCompilerFrontend()
	}
}

// Compile 以默认 module 转译，签名/语义对齐 compiler.Compile。
func Compile(file, src string) (*CompileResult, error) {
	return CompileWithModule(file, src, compiler.DefaultModule)
}

// CompileWithModule 以指定 module 转译，对齐 compiler.CompileWithModule。
func CompileWithModule(file, src, module string) (*CompileResult, error) {
	return CompileWithProjectContracts(file, src, module, nil, nil)
}

// CompileWithProject 携带跨文件 import 来源表，对齐 compiler.CompileWithProject。
func CompileWithProject(file, src, module string, imports map[string]compiler.ImportInfo) (*CompileResult, error) {
	return CompileWithProjectContracts(file, src, module, imports, nil)
}

// CompileWithContracts 携带同包组件契约，对齐 compiler.CompileWithContracts。
func CompileWithContracts(file, src, module string, contracts *compiler.PackageContracts) (*CompileResult, error) {
	return CompileWithProjectContracts(file, src, module, nil, contracts)
}

// CompileWithProjectContracts 同时携带 import 来源表与同包组件契约，对齐
// compiler.CompileWithProjectContracts。GoSource/SourceMap 走 frontast AST；
// Analysis 走 compiler 权威语义层。
func CompileWithProjectContracts(file, src, module string, imports map[string]compiler.ImportInfo, contracts *compiler.PackageContracts) (*CompileResult, error) {
	// 1) 语义层：用精简语义入口 compiler.AnalyzeSemantics 构建权威语义查询
	//    （符号 / 收窄 / 函数签名 / 命名类型），不再跑完整 token 管线。
	//    实证见 compiler/zz_light_analysis_spike_test：语义字段只在 Analyze +
	//    返回类型推断中写入，后续 desugar/emit 只产出将被丢弃的 GoSource。
	//    结构诊断（signal-deep-write / style-unknown-prop 等）改由 AST 侧 Diagnose
	//    提供并经 InstallAsCompilerFrontend 的 MergeDiags 合入。
	analysis := compiler.AnalyzeSemantics(src)

	// 2) AST 生成：GoSource + 主 Emit 路径采集的 sourcemap。
	//    携带跨文件契约时注入快照：跨文件组件调用命中 struct props 契约 + 默认值补全。
	root := Parse(src)
	ctx := NewEmitCtx(root)
	if contracts != nil {
		ctx = NewEmitCtxWithSnapshot(root, contracts.Snapshot())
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

// CompileScene 保留为 Compile 的同义入口，对齐 compiler.CompileScene。
func CompileScene(file, src string) (*CompileResult, error) { return Compile(file, src) }

// invalidGo 用 go/parser 校验语法（与 compiler.Result.Validate 同口径）。
func invalidGo(file, goSrc string) bool {
	_, err := goparser.ParseFile(token.NewFileSet(), file, goSrc, goparser.AllErrors)
	return err != nil
}

// spansToSourceMap 把 frontast 主 Emit 路径采集的 []SourceSpan 转成 compiler 消费的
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

// InstallAsCompilerFrontend 把 frontast 安装为 compiler 的编译前端。安装后所有
// compiler.Compile* 调用点（CLI/module/LSP/cabi，无需改动）都会走 frontast AST 生成：
// GoSource/SourceMap 由 AST 产出，Analysis 仍复用 compiler 语义层。
// 生产入口经 InstallDefaultFrontend 默认安装；库直用/测试不调用则保持旧管线。
func InstallAsCompilerFrontend() {
	compiler.SetFrontend(func(file, src, module string, imports map[string]compiler.ImportInfo, contracts *compiler.PackageContracts) (*compiler.Result, error) {
		res, err := CompileWithProjectContracts(file, src, module, imports, contracts)
		if err != nil {
			return nil, err
		}
		// frontast 独有诊断（jsx-comp-undeclared / no-raw-signal-api /
		// no-explicit-sig-call / stranded-is …）合入 Analysis，避免切换后丢失。
		// MergeDiags 按 Code 去重，与 compiler 语义层已有的重合码不重复上报。
		if len(res.Diags) > 0 {
			ext := make([]compiler.GXDiagnostic, 0, len(res.Diags))
			for _, d := range res.Diags {
				ext = append(ext, compiler.GXDiagnostic{Pos: d.Pos, Code: d.Code, Message: d.Message})
			}
			res.Analysis.MergeDiags(ext)
		}
		return &compiler.Result{
			File:      res.File,
			GoSource:  res.GoSource,
			SourceMap: res.SourceMap,
			Analysis:  res.Analysis,
			InvalidGo: res.InvalidGo,
		}, nil
	})
}
