package gxcore

// diagnostic_pipeline.go —— 协议无关的诊断管线（gxcore / goxlsp 共用）。
//
// 背景：gxcore.Diagnostics 与 goxlsp.Session.diagnostics 曾各自实现同一条流程：
//
//	GX 源码 → compiler.Compile → check.New/CheckAll → typecheck.Importer.Check
//	        → SourceMap 坐标回投 → 诊断列表
//
// 两者规则同源、坐标口径一致（GX 0 基行 + 0 基 UTF-8 字节列），只是最终协议
// 结构不同（gxcore.Diagnostic 协议无关 vs goxlsp.Diagnostic 带 LSP Range）。
// 差异还在于 importer 生命周期：gxcore 每次新建，goxlsp 用跨编辑持久的实例。
//
// 本文件把「编译 + GX 语义检查 + 类型检查 + 坐标回投」收敛到一处，协议结构与
// importer 生命周期交给调用方：Diagnose(...) 返回协议无关的 []Diagnostic 与
// 降级产物（GoSource/SourceMap），goxlsp 保存产物用于补全/跳转并包装成 LSP 协议。
// 桌面端 internal/lsp 的深度检查（外部 Go 构建能力）不在此管线内，保持独立。

import (
	"strings"

	"github.com/robertpanvip/gox-core/internal/check"
	"github.com/robertpanvip/gox-core/internal/typecheck"
	"github.com/robertpanvip/gox-core/pkg/compiler"
	"github.com/robertpanvip/gox-core/pkg/sourcemap"
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// PipelineResult 是诊断管线的协议无关产出：
//   - Diags：已回投到 GX 0 基坐标的诊断（含语法/GX 语义/类型三层）
//   - GoSource / SourceMap：降级产物，供调用方持久化（补全/跳转/参数提示）
type PipelineResult struct {
	Diags     []Diagnostic
	GoSource  string
	SourceMap *sourcemap.SourceMap
	InvalidGo bool // 生成 Go 语法校验失败标志（调用方据此决定是否持久化降级产物）
}

// Diagnose 运行共享诊断管线，返回协议无关诊断与降级产物。
//
// importer 由调用方注入（可为持久实例以复用 std 类型图）；nil 时跳过类型层。
// 注意：类型层是否可用还取决于 embedstd 数据是否就绪——由调用方在构造 importer
// 前判断（见 Diagnostics / goxlsp.Session.diagnostics），管线不做平台决策。
// 空源码返回空 Diags。
func Diagnose(src string, importer *typecheck.Importer) PipelineResult {
	out := PipelineResult{Diags: make([]Diagnostic, 0)}
	if strings.TrimSpace(src) == "" {
		return out
	}

	// 语法/转译层：编译期错误自带「行:列:」前缀（1 基）。
	res, err := compiler.Compile("input.gx", src)
	if err != nil {
		line, col, ok := syntaxapi.ParseErrorPos(err)
		if !ok {
			line, col = 1, 1
		}
		out.Diags = append(out.Diags, Diagnostic{
			Line: max0(line - 1), Col: max0(col - 1),
			Code: "parse", Message: err.Error(), Severity: 1,
		})
		return out
	}
	if res == nil || res.Analysis == nil {
		return out
	}
	out.GoSource = res.GoSource
	out.SourceMap = res.SourceMap
	out.InvalidGo = res.InvalidGo

	// GX 语义层（含 Analysis 诊断），坐标已是 GX 源码 1 基。
	c := check.New(res.SourceMap, res.Analysis)
	gxDiags, _ := c.CheckAll(res.GoSource)
	for _, d := range gxDiags {
		out.Diags = append(out.Diags, Diagnostic{
			Line: max0(d.Line - 1), Col: max0(d.Col - 1),
			Code: d.Code, Message: d.Code + ": " + d.Message, Severity: 1,
		})
	}

	// 类型层：调用方注入的 importer 存在时，检查生成 Go 并回投 GX 坐标。
	if importer != nil && res.GoSource != "" && !res.InvalidGo {
		tds, terr := importer.Check(res.GoSource)
		if terr == nil {
			for _, d := range tds {
				line, col := d.Line-1, d.Col-1
				if res.SourceMap != nil {
					if gp, ok := res.SourceMap.GoToGx(d.Line, d.Col); ok {
						line, col = gp.Line-1, gp.Column-1
					}
				}
				out.Diags = append(out.Diags, Diagnostic{
					Line: max0(line), Col: max0(col),
					Code: "type", Message: "type: " + d.Message, Severity: 1,
				})
			}
		}
	}
	return out
}
