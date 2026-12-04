package lsp

import (
	"context"
	"errors"
	"time"

	"github.com/robertpanvip/gox-core/internal/buildcheck"
	"github.com/robertpanvip/gox-core/internal/check"
	"github.com/robertpanvip/gox-core/pkg/compiler"
	"github.com/robertpanvip/gox-core/pkg/sourcemap"
)

// toDiagnostics 把 go build 诊断（Go 坐标，1 基）经 sourcemap 映射回 gx 坐标（0 基 LSP）。
func toDiagnostics(sm *sourcemap.SourceMap, diags []buildcheck.Diagnostic) []Diagnostic {
	out := make([]Diagnostic, 0, len(diags))
	for _, d := range diags {
		// Go 1 基 → sourcemap 查询 → gx 1 基 → LSP 0 基
		gxPos, ok := sm.GoToGx(d.Line, d.Col)
		line, col := gxPos.Line-1, gxPos.Column-1
		if !ok || line < 0 {
			line, col = d.Line-1, d.Col-1
		}
		if col < 0 {
			col = 0
		}
		p := Position{Line: line, Character: col}
		out = append(out, Diagnostic{
			Range:    Range{Start: p, End: p},
			Severity: 1,
			Source:   "gox",
			Message:  d.Message,
		})
	}
	return out
}

// toGxDiagnostics 把 GX 语义层诊断（已是 GX 坐标，1 基）转成 LSP 诊断（0 基）。
// 这些诊断由 AST + side table 规则与 token 层分析产出，无需 sourcemap 回投。
func toGxDiagnostics(ds []check.Diagnostic) []Diagnostic {
	out := make([]Diagnostic, 0, len(ds))
	for _, d := range ds {
		line, col := d.Line-1, d.Col-1
		if line < 0 {
			line = 0
		}
		if col < 0 {
			col = 0
		}
		p := Position{Line: line, Character: col}
		code := d.Code
		out = append(out, Diagnostic{
			Range:    Range{Start: p, End: p},
			Severity: 1, Source: "gox", Code: &code,
			Message: d.Code + ": " + d.Message,
		})
	}
	return out
}

// hasUnterminatedLiteral 报告 GX 源是否存在词法级未闭合诊断（字符串/块注释）。
func hasUnterminatedLiteral(res *compiler.Result) bool {
	if res == nil || res.Analysis == nil {
		return false
	}
	for _, d := range res.Analysis.Diagnostics() {
		if d.Code == "unterminated-string" || d.Code == "unterminated-comment" {
			return true
		}
	}
	return false
}

// compileAndCheck 转译 gx 源码，跑 buildcheck（go build 兜底）与 GX 语义层检查，
// 两路诊断合并后返回（均为 GX 坐标，0 基）与产物。
func compileAndCheck(gxSrc string, checker *buildcheck.Checker) ([]Diagnostic, *compiler.Result, error) {
	res, err := compiler.Compile("input.gx", gxSrc)
	if err != nil {
		// 编译期错误（? 误用 / 三元 / sig API 等）自带「行:列:」前缀（1 基），
		// 解析出来填 Range，避免诊断统一落在 0,0；解析失败回退 0,0 保持旧行为。
		line, col, ok := compiler.ParseErrorPos(err)
		l, c := 0, 0
		if ok {
			l, c = line-1, col-1 // GX 1 基 → LSP 0 基
			if l < 0 {
				l = 0
			}
			if c < 0 {
				c = 0
			}
		}
		p := Position{Line: l, Character: c}
		code := "compile"
		return []Diagnostic{{
			Range: Range{Start: p, End: p}, Severity: 1, Source: "gox",
			Code: &code, Message: err.Error(),
		}}, nil, err
	}
	// 词法级未闭合（反引号/引号/块注释没写完）时转译产物必是残缺 Go：
	// go parser/types 会产出整屏级联噪声（一个未闭合反引号能炸出 parse:
	// expected ')' / is not used / raw string not terminated 等七八条），
	// 且全部是首因的衍生错误。此时只发布精确的 GX 词法诊断，等用户写完
	// 字面量后其余诊断自然恢复。
	if hasUnterminatedLiteral(res) {
		var diags []Diagnostic
		if res.Analysis != nil {
			for _, d := range res.Analysis.Diagnostics() {
				if d.Code != "unterminated-string" && d.Code != "unterminated-comment" {
					continue
				}
				diags = append(diags, toGxDiagnostics([]check.Diagnostic{{
					Line: d.Pos.Line, Col: d.Pos.Col, Code: d.Code, Message: d.Message,
				}})...)
			}
		}
		return diags, res, nil
	}
	// 第一路：go build 诊断（Go 坐标 → sourcemap 回投）。
	// 必须带超时：checker.Check 可能卡在模块解析/网络/文件锁，LSP 主循环是同步执行的，
	// 无超时会让 hover/completion 全部无响应。超时后仍继续跑 GX 语义诊断（第二路）。
	// 60s：demo/新项目首次分析要下载模块并编译全部依赖，10s 极易误伤（结果被当成
	// "context deadline exceeded" 诊断贴到 0:0，用户一头雾水）。
	var diags []Diagnostic
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	goDiags, err := checker.Check(ctx, res.GoSource)
	if err != nil {
		// 超时/取消不算编译错误：go build 诊断暂缺而已，GX 语义诊断照常发布。
		// 把原始的 "context deadline exceeded" 当错误诊断贴到文档 0:0 是误导。
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			err = nil
		}
	} else {
		diags = append(diags, toDiagnostics(res.SourceMap, goDiags)...)
	}
	// 第二路：GX 语义层诊断（AST 规则 + token 层分析，已是 GX 坐标）
	if res.Analysis != nil {
		c := check.New(res.SourceMap, res.Analysis)
		gxDiags, _ := c.CheckAll(res.GoSource)
		diags = append(diags, toGxDiagnostics(gxDiags)...)
	}
	return diags, res, err
}
