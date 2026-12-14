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
	"github.com/robertpanvip/gox-core/internal/typecheck"
	"github.com/robertpanvip/gox-core/internal/typecheck/embedstd"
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
// 与 goxlsp.Session.diagnostics 共用 Diagnose 管线，规则与坐标口径完全一致；
// IDEA 侧经 gxcore → JNI 消费同一结果，保证 VSCode 与 IDEA 两个前端报红一致。
// 空源码返回空切片。类型层（embedstd 就绪时）用临时 importer。
func Diagnostics(src string) []Diagnostic {
	var imp *typecheck.Importer
	if lk := embedstd.Lookup(); lk != nil {
		imp = typecheck.NewImporter(lk)
	}
	return Diagnose(src, imp).Diags
}

func max0(v int) int {
	if v < 0 {
		return 0
	}
	return v
}
