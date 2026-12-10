package lsp

// symbolmap.go —— 桌面端符号表薄适配层（跨文件复用整改阶段 1）。
//
// 符号扫描的唯一实现已下沉到 internal/gxsymbol。本文件仅保留类型别名与函数转发，
// 让包内历史调用点（server.go 的 rename 等）零改动；不再维护第二套 GX 扫描规则。

import "github.com/robertpanvip/gox-core/internal/gxsymbol"

type Symbol = gxsymbol.Symbol
type SymbolMap = gxsymbol.SymbolMap

func BuildSymbolMap(src string) *SymbolMap { return gxsymbol.BuildSymbolMap(src) }

// 以下 helper 被本包 server.go（rename 流程）引用，薄转发到共享实现。
func splitLines(s string) []string          { return gxsymbol.SplitLines(s) }
func isIdentByte(c byte) bool               { return gxsymbol.IdentByte(c) }
func isIdentStart(c byte) bool              { return gxsymbol.IdentStart(c) }
func isBuiltinIdent(s string) bool          { return gxsymbol.IsBuiltinIdent(s) }
func isBuiltinTypeName(s string) bool       { return gxsymbol.IsBuiltinTypeName(s) }
func isGoKeywordLocal(s string) bool        { return gxsymbol.IsGoKeyword(s) }
func upperFirstLocal(s string) string       { return gxsymbol.UpperFirst(s) }
func lowerFirstLocal(s string) string       { return gxsymbol.LowerFirst(s) }
