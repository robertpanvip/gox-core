package goxlsp

// symbolmap.go —— WASM 端符号表薄适配层（跨文件复用整改阶段 1）。
//
// 符号扫描的唯一实现已下沉到 internal/gxsymbol；goxlsp 不 import internal/lsp
// （避免把 os/exec 链拖进 wasm），但可安全 import 纯 Go 的 internal/gxsymbol。
// 本文件仅保留类型别名与 BuildSymbolMap 转发，消除第二套 GX 扫描规则。

import "github.com/robertpanvip/gox-core/internal/gxsymbol"

type Symbol = gxsymbol.Symbol
type SymbolMap = gxsymbol.SymbolMap

func BuildSymbolMap(src string) *SymbolMap { return gxsymbol.BuildSymbolMap(src) }
