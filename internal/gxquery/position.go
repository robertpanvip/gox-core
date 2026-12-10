// Package gxquery 是 GX IDE 查询的**协议无关共享逻辑层**（跨文件复用整改阶段 3）。
//
// 它抽离桌面 LSP 与 WASM LSP 真正相同、且与数据源/协议生命周期无关的核心算法：
// GX→Go 光标映射、标识符边界、方法 hover 文本。两端的文档快照（临时编译产物 vs
// Session 持久 goSrc）、Importer 数据源（GOROOT 磁盘 vs embedstd）、返回 DTO
// （LSP Location vs WASM DefinitionResult）差异巨大，强行统一会制造第三套抽象，
// 故保留在各自适配层；本包只收口"同一套语义"的部分。
package gxquery

import (
	"github.com/robertpanvip/gox-core/internal/typecheck"
	"github.com/robertpanvip/gox-core/pkg/sourcemap"
)

// IdentByte 标识符字节判定统一入口（复用 gxsymbol 的规则，避免第四套实现）。
// 以函数参数注入是为了让本包不依赖 gxsymbol 包路径细节，同时两端传同一实现。
type IdentPred func(byte) bool

// GoOffset 把 .gx 的 (line, 1 基 col) 经 SourceMap 映射到生成 Go 源码的字节偏移。
// line/col 约定与 compiler.SourceMap.GxToGo 一致（line 1 基，col 指向光标后一字符）。
// 映射失败、偏移越界、偏移处非标识符字符时返回 false。
//
// 这是桌面 typedCursor 与 WASM typedCursorPosRaw 的共享核心算法。
func GoOffset(smap *sourcemap.SourceMap, goSrc string, line, col int, isIdent IdentPred) (int, bool) {
	if smap == nil || col <= 0 {
		return 0, false
	}
	gp, ok := smap.GxToGo(line+1, col)
	if !ok {
		return 0, false
	}
	off := typecheck.ByteOffset(goSrc, gp.Line, gp.Column)
	if off < 0 || off >= len(goSrc) || !isIdent(goSrc[off]) {
		return 0, false
	}
	return off, true
}

// IdentBounds 返回 goSrc 中 off 所在标识符的字节区间 [start, end)。
// 两端 hover 都要取完整标识符（左右扩到边界），统一到此避免光标落名字中间时
// 只显示半截符号。
func IdentBounds(goSrc string, off int, isIdent IdentPred) (int, int) {
	if off < 0 || off >= len(goSrc) {
		return off, off
	}
	start := off
	for start > 0 && isIdent(goSrc[start-1]) {
		start--
	}
	end := off + 1
	for end < len(goSrc) && isIdent(goSrc[end]) {
		end++
	}
	return start, end
}

// MethodHoverValue 组装方法调用 hover 的 markdown 文本。
// name 是完整标识符，sig 是 go/types 真实签名，where 是可选声明位置提示。
func MethodHoverValue(name, sig, where string) string {
	value := "**" + name + "** — `" + sig + "`"
	if where != "" {
		value += "\n\n_" + where + "_"
	}
	return value
}
