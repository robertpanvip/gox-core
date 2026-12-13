package gxcore

// diagnostic.go —— 协议无关的诊断门面。
//
// 设计目标（与 editorapi.go / query.go 一致）：一份诊断逻辑同时服务两个消费者——
//   - gox-lsp（VSCode 前端）：把本门面结果包装成 LSP publishDiagnostics；
//   - PSI/JNI（IDEA 前端）：把本门面结果编码成 UTF-16 区间供 annotator 报红。
//
// 底层复用 syntax.Compile + internal/check（GX 语义检查）+ internal/typecheck
// （类型层，embedstd 就绪时），不在这里重新实现任何诊断规则。坐标统一为
// GX 源码 0 基行 + 0 基 UTF-8 字节列（与 Query.Loc / FileLoc 一致），
// 不含 LSP/PSI 协议类型。

import (
	"strings"

	"github.com/robertpanvip/gox-core/internal/check"
	"github.com/robertpanvip/gox-core/internal/typecheck"
	"github.com/robertpanvip/gox-core/internal/typecheck/embedstd"
	"github.com/robertpanvip/gox-core/pkg/compiler"
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// Diagnostic 是一条协议无关的 GX 诊断。
type Diagnostic struct {
	Line     int    // 0 基行（GX 源码）
	Col      int    // 0 基 UTF-8 字节列（GX 源码）
	Code     string // 诊断码，如 "parse" / GX 规则码 / "type"
	Message  string // 可读消息（含 code 前缀）
	Severity int    // 1 = Error，2 = Warning
}

// Diagnostics 对一份 GX 源码跑编译器 + GX 语义检查，返回协议无关诊断。
//
// 与 goxlsp.Session.diagnostics 同源同规则；IDEA 侧经 gxcore → JNI 消费同一结果，
// 保证 VSCode 与 IDEA 两个前端报红一致。空源码返回空切片。
func Diagnostics(src string) []Diagnostic {
	out := make([]Diagnostic, 0)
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
		out = append(out, Diagnostic{
			Line: max0(line - 1), Col: max0(col - 1),
			Code: "parse", Message: err.Error(), Severity: 1,
		})
		return out
	}
	if res == nil || res.Analysis == nil {
		return out
	}

	// GX 语义层（含 Analysis 诊断），坐标已是 GX 源码 1 基。
	c := check.New(res.SourceMap, res.Analysis)
	gxDiags, _ := c.CheckAll(res.GoSource)
	for _, d := range gxDiags {
		out = append(out, Diagnostic{
			Line: max0(d.Line - 1), Col: max0(d.Col - 1),
			Code: d.Code, Message: d.Code + ": " + d.Message, Severity: 1,
		})
	}

	// 类型层（embedstd 就绪时）：Go 类型检查，坐标经 sourcemap 回投 GX。
	if res.GoSource != "" && !res.InvalidGo {
		if lk := embedstd.Lookup(); lk != nil {
			imp := typecheck.NewImporter(lk)
			tds, terr := imp.Check(res.GoSource)
			if terr == nil {
				for _, d := range tds {
					line, col := d.Line-1, d.Col-1
					if res.SourceMap != nil {
						if gp, ok := res.SourceMap.GoToGx(d.Line, d.Col); ok {
							line, col = gp.Line-1, gp.Column-1
						}
					}
					out = append(out, Diagnostic{
						Line: max0(line), Col: max0(col),
						Code: "type", Message: "type: " + d.Message, Severity: 1,
					})
				}
			}
		}
	}
	return out
}

func max0(v int) int {
	if v < 0 {
		return 0
	}
	return v
}
