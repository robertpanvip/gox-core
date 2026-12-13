package lsp

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/robertpanvip/gox-core/internal/buildcheck"
	"github.com/robertpanvip/gox-core/internal/check"
	"github.com/robertpanvip/gox-core/pkg/frontast"
	"github.com/robertpanvip/gox-core/pkg/sourcemap"
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// normalizeGoMessage 把 go build / go/parser 的英文诊断归一化为 GX 术语。
//
// 背景：GX = Go 语法糖，降级产物里的标识符（scene.Render、__gx 前缀等）用户
// 从未写过。把 "expected ';', found scene" 原样贴给用户只会制造困惑——这条
// 错误的真实含义是 GX 层的语法问题。这里对常见 Go 文案做模式化翻译；未识别
// 的消息保留原文（避免误译造成的误导）。
//
// 只做识别度高的模式匹配，不追求穷尽 Go 的全部诊断文案（那既不现实也会
// 因 Go 版本变化而失效）。GX 专有错误应由 compiler/check 层报 GX 码诊断，
// 本函数是「Go 兜底消息」的可读化，不是替代。
func normalizeGoMessage(msg string) string {
	m := strings.TrimSpace(msg)

	// 语法类：降级产物里的 found <tok> 多为内部标识符，不暴露给用户。
	if strings.HasPrefix(m, "expected ';', found ") {
		return "语法问题：此处需要语句分隔，请检查 GX 语法"
	}
	if strings.HasPrefix(m, "expected declaration, found ") {
		tok := strings.TrimPrefix(m, "expected declaration, found ")
		if tok != "" {
			return "语法问题：" + tok + " 不能用于此处声明，请检查 GX 语法"
		}
		return "语法问题：此处的声明写法不被 GX 支持"
	}
	if strings.HasPrefix(m, "expected '}', found ") {
		return "语法问题：缺少闭合的 }"
	}
	if strings.HasPrefix(m, "expected ')', found ") {
		return "语法问题：缺少闭合的 )"
	}
	if strings.HasPrefix(m, "syntax error: unexpected ") {
		tok := strings.TrimPrefix(m, "syntax error: unexpected ")
		return "语法问题：出现了多余的 " + tok
	}

	// 类型/名称类：保留用户可理解的标识符与类型名。
	if strings.HasPrefix(m, "undefined: ") {
		return "未定义标识符 " + strings.TrimPrefix(m, "undefined: ")
	}
	if strings.HasPrefix(m, "declared and not used: ") {
		return "变量 " + strings.TrimPrefix(m, "declared and not used: ") + " 声明后未使用"
	}
	if strings.HasSuffix(m, " declared and not used") {
		return "变量 " + strings.TrimSuffix(m, " declared and not used") + " 声明后未使用"
	}
	if strings.HasPrefix(m, "cannot use ") {
		if hits := reCannotUse.FindStringSubmatch(m); hits != nil {
			return "类型不匹配：不能把 " + hits[1] + " 用作 " + hits[2]
		}
		if hits := reCannotUseUntyped.FindStringSubmatch(m); hits != nil {
			return "类型不匹配：不能把 " + hits[1] + " 用作 " + hits[2]
		}
	}

	return m
}

// reCannotUse 匹配 Go 的 "cannot use X (variable of type T) as U value ..." 形态。
// 捕获组：1=源类型 T，2=目标类型 U。
var reCannotUse = regexp.MustCompile(`cannot use .*?\(variable of type ([^)]+)\) as (?:value of type )?([^ ]+) value`)

// reCannotUseUntyped 匹配无类型常量的形态：
//
//	"cannot use 42 (untyped int constant) as string value in variable declaration"
//	"cannot use "x" (untyped string constant) as int value in ..."
//
// 括号里是 "(untyped <type> constant)"，与 variable-of-type 形态不同。
// 捕获组：1=源类型（如 int/string），2=目标类型。
var reCannotUseUntyped = regexp.MustCompile(`cannot use .*?\(untyped ([^ ]+) constant\) as (?:value of type )?([^ ]+) value`)

// gxDiagnosticsFromAnalysis 从降级产物的 Analysis 层提取 GX 原生诊断
// （编译期 desugar 阶段产出，如 jsx-multi-root / jsx-return-if / infer-return-*）。
// 这些诊断已是 GX 源码坐标（1 基），且带 GX 码，直接转 check.Diagnostic 走统一出口。
//
// InvalidGo 场景下这是「唯一可信」的诊断来源——GX 层已经识别了错误，
// go build / go/parser 对非法降级产物的报错全是首因的衍生噪声，必须过滤。
func gxDiagnosticsFromAnalysis(res *frontast.CompileResult) []check.Diagnostic {
	if res == nil || res.Analysis == nil {
		return nil
	}
	src := res.Analysis.Diagnostics()
	out := make([]check.Diagnostic, 0, len(src))
	for _, d := range src {
		out = append(out, check.Diagnostic{
			Line: d.Pos.Line, Col: d.Pos.Col,
			Code: d.Code, Message: d.Message,
		})
	}
	return out
}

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
			Message:  normalizeGoMessage(d.Message),
		})
	}
	return out
}

// toGxDiagnostics 把 GX 语义层诊断（已是 GX 坐标，1 基）转成 LSP 诊断（0 基）。
// 这些诊断由 AST + side table 规则与 token 层分析产出，无需 sourcemap 回投。
//
// parse 码诊断来自 go/parser 对降级产物的兜底解析，消息是 Go 原文（含用户
// 从未写过的内部标识符）；统一出口处做可读化归一化，GX 原生诊断（中文、
// 带 GX 码）不动。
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
		msg := d.Message
		if d.Code == "parse" {
			msg = normalizeGoMessage(msg)
		}
		out = append(out, Diagnostic{
			Range:    Range{Start: p, End: p},
			Severity: 1, Source: "gox", Code: &code,
			Message: d.Code + ": " + msg,
		})
	}
	return out
}

// hasUnterminatedLiteral 报告 GX 源是否存在词法级未闭合诊断（字符串/块注释）。
func hasUnterminatedLiteral(res *frontast.CompileResult) bool {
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

// compileAndCheckFast 只做转译 + GX 语义/词法检查，不启动 go build。
// 用于 didChange 的同步快路径：用户敲键后立刻看到诊断，昂贵的构建兜底异步补。
//
// 转译走 queryCompileCache 而非直接 Compile：编辑器在 didChange 后往往紧接着
// hover/completion/definition，这些查询编译的是同一份源码。共享缓存让这份源码
// 只转译一次（命中时省一次 ~80ms 的整篇转译）；查询缓存的 key 也是源码全文，
// 签名一致。Result 对下游只读（SourceMap/Analysis/GoSource 从不改写），共享安全。
func compileAndCheckFast(gxSrc string) ([]Diagnostic, *frontast.CompileResult, error) {
	res, err := queryCompileCache.compile(gxSrc)
	if err != nil {
		return compileErrorDiagnostics(err), nil, err
	}
	if hasUnterminatedLiteral(res) {
		return lexicalDiagnostics(res), res, nil
	}
	// InvalidGo 闸门：产物非法时只发布 GX 诊断（或 parse 兜底），不叠 Go 噪声。
	if res.InvalidGo {
		if invalidGoHasFatalGxDiag(res) {
			return invalidGoDiagnostics(res), nil, nil // 源码语义闸门错误：无产物
		}
		return invalidGoDiagnostics(res), res, nil
	}
	var diags []Diagnostic
	if res.Analysis != nil {
		c := check.New(res.SourceMap, res.Analysis)
		gxDiags, _ := c.CheckAll(res.GoSource)
		diags = append(diags, toGxDiagnostics(gxDiags)...)
	}
	return diags, res, nil
}

// invalidGoDiagnostics 是 InvalidGo（降级产物非法）时的统一诊断出口。
//
// 此时 go build / go/parser 对产物的报错全是首因的衍生噪声（如
// "expected ';', found scene"——scene 是降级产物里的内部标识符，用户没写过）。
// 策略：
//   - GX 层已有原生诊断（jsx-multi-root / infer-return-* 等编译期 desugar 码）
//     → 只发布这些 GX 诊断，不叠 parse、不跑 go build；
//   - GX 层无原生诊断（如 signal 被误当声明关键字，pipeline 注释里的边界场景）
//     → 保留 go/parser 的 parse 诊断作兜底（消息经 toGxDiagnostics 归一化），
//     否则用户会看到零诊断，掩盖「这里确实有错」的事实。
//
// invalidGoHasFatalGxDiag 判断 InvalidGo 产物的 GX 诊断里是否含「源码语义闸门
// 错误」码（如 stranded-is：GX 语法本身不支持，产物本不该存在）。对齐 token
// 管线对这些形态返回 Compile error（无产物）的语义——LSP 据此返回 nil result。
// 与之相对，jsx-multi-root / signal 关键字等属于「源码可降级但产物语法非法」，
// 保留 result（InvalidGo）供展示。
func invalidGoHasFatalGxDiag(res *frontast.CompileResult) bool {
	if res == nil || res.Analysis == nil {
		return false
	}
	for _, d := range res.Analysis.Diagnostics() {
		if d.Code == "stranded-is" {
			return true
		}
	}
	return false
}

func invalidGoDiagnostics(res *frontast.CompileResult) []Diagnostic {
	gxOwn := gxDiagnosticsFromAnalysis(res)
	if len(gxOwn) > 0 {
		return toGxDiagnostics(gxOwn)
	}
	// 无 GX 原生诊断：走 check.CheckAll 拿 go/parser 的 parse 兜底。
	// 只保留 parse 码——此时 AST 规则诊断（union-* 等）依赖可解析的 AST，
	// 而产物语法非法时这些规则无意义，留着只会制造噪声。
	if res == nil || res.Analysis == nil {
		return nil
	}
	c := check.New(res.SourceMap, res.Analysis)
	all, _ := c.CheckAll(res.GoSource)
	fallback := make([]check.Diagnostic, 0, len(all))
	for _, d := range all {
		if d.Code == "parse" {
			fallback = append(fallback, d)
		}
	}
	return toGxDiagnostics(fallback)
}

// mergeDiagnostics 合并 go build 路（goLSP，Code=nil）与 GX 语义路（gxLSP，
// 带 GX Code）的诊断，并做同位置抑制：某位置上若有 GX 诊断，则压掉同一位置的
// Go 诊断。
//
// 依据：GX 是 Go 的语法糖，降级后产物里的 Go 类型错常是 GX 特有语义错的衍生
// 表现（如未收窄的 int|string 降级为 any，go build 报 "mismatched types any"，
// 而 any 用户源码里根本没写）。GX 诊断（如 union-operand）已在同一位置精确
// 描述了根因且可读，Go 那条只会让用户困惑。抑制严格限定「同一 Start 坐标」，
// 不误伤邻近位置或 GX 未覆盖的纯 Go 类型错（那些位置无 GX 诊断，照常保留）。
func mergeDiagnostics(goLSP, gxLSP []Diagnostic) []Diagnostic {
	// GX 诊断占用的位置集合（只取带 Code 的，parse 兜底虽带 Code 但不在
	// 本路径出现——InvalidGo 已提前返回；这里兼容性地也纳入）。
	gxAt := make(map[Position]bool, len(gxLSP))
	for _, d := range gxLSP {
		gxAt[d.Range.Start] = true
	}
	out := make([]Diagnostic, 0, len(goLSP)+len(gxLSP))
	for _, d := range goLSP {
		if gxAt[d.Range.Start] {
			continue // 同位置已有 GX 诊断，压掉 Go 派生诊断
		}
		out = append(out, d)
	}
	out = append(out, gxLSP...)
	return out
}

func compileErrorDiagnostics(err error) []Diagnostic {
	line, col, ok := syntaxapi.ParseErrorPos(err)
	l, c := 0, 0
	if ok {
		l, c = line-1, col-1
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
	}}
}

func lexicalDiagnostics(res *frontast.CompileResult) []Diagnostic {
	var diags []Diagnostic
	if res == nil || res.Analysis == nil {
		return diags
	}
	for _, d := range res.Analysis.Diagnostics() {
		if d.Code != "unterminated-string" && d.Code != "unterminated-comment" {
			continue
		}
		diags = append(diags, toGxDiagnostics([]check.Diagnostic{{
			Line: d.Pos.Line, Col: d.Pos.Col, Code: d.Code, Message: d.Message,
		}})...)
	}
	return diags
}

// compileAndCheck 转译 gx 源码，跑 buildcheck（go build 兜底）与 GX 语义层检查，
// 两路诊断合并后返回（均为 GX 坐标，0 基）与产物。
func compileAndCheck(gxSrc string, checker *buildcheck.Checker) ([]Diagnostic, *frontast.CompileResult, error) {
	return compileAndCheckCtx(context.Background(), gxSrc, checker)
}

// compileAndCheckCtx 是 compileAndCheck 的可取消版本，供后台诊断 worker 使用。
func compileAndCheckCtx(parent context.Context, gxSrc string, checker *buildcheck.Checker) ([]Diagnostic, *frontast.CompileResult, error) {
	res, err := frontast.Compile("input.gx", gxSrc)
	if err != nil {
		// 编译期错误自带「行:列:」前缀（1 基），解析失败回退 0,0。
		return compileErrorDiagnostics(err), nil, err
	}
	// 词法级未闭合（反引号/引号/块注释没写完）时转译产物必是残缺 Go：
	// go parser/types 会产出整屏级联噪声（一个未闭合反引号能炸出 parse:
	// expected ')' / is not used / raw string not terminated 等七八条），
	// 且全部是首因的衍生错误。此时只发布精确的 GX 词法诊断，等用户写完
	// 字面量后其余诊断自然恢复。
	if hasUnterminatedLiteral(res) {
		return lexicalDiagnostics(res), res, nil
	}
	// InvalidGo 闸门：降级产物已被 Go 解析器判非法。此时跑 go build 只会拿到
	// 对残缺产物的语法报错（首因的衍生噪声），且 CheckAll 会叠一遍 parse 诊断，
	// 把真正的 GX 诊断淹没。统一走 invalidGoDiagnostics：有 GX 诊断就只发 GX，
	// 没有就保留 parse 兜底（归一化后），绝不启动昂贵的 go build。
	if res.InvalidGo {
		if invalidGoHasFatalGxDiag(res) {
			return invalidGoDiagnostics(res), nil, nil // 源码语义闸门错误：无产物
		}
		return invalidGoDiagnostics(res), res, nil
	}
	// 第一路：go build 诊断（Go 坐标 → sourcemap 回投）。
	// 必须带超时：checker.Check 可能卡在模块解析/网络/文件锁，LSP 主循环是同步执行的，
	// 无超时会让 hover/completion 全部无响应。超时后仍继续跑 GX 语义诊断（第二路）。
	// 60s：demo/新项目首次分析要下载模块并编译全部依赖，10s 极易误伤（结果被当成
	// "context deadline exceeded" 诊断贴到 0:0，用户一头雾水）。
	// 两路分开收集，最后统一合并：GX 诊断在同位置可压掉 Go 派生诊断（P1-1）。
	var goLSP, gxLSP []Diagnostic
	ctx, cancel := context.WithTimeout(parent, 60*time.Second)
	defer cancel()
	goDiags, err := checker.Check(ctx, res.GoSource)
	if err != nil {
		// 超时/取消不算编译错误：go build 诊断暂缺而已，GX 语义诊断照常发布。
		// 把原始的 "context deadline exceeded" 当错误诊断贴到文档 0:0 是误导。
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			err = nil
		}
	} else {
		goLSP = toDiagnostics(res.SourceMap, goDiags)
	}
	// 第二路：GX 语义层诊断（AST 规则 + token 层分析，已是 GX 坐标）
	if res.Analysis != nil {
		c := check.New(res.SourceMap, res.Analysis)
		gxDiags, _ := c.CheckAll(res.GoSource)
		gxLSP = toGxDiagnostics(gxDiags)
	}
	return mergeDiagnostics(goLSP, gxLSP), res, err
}
