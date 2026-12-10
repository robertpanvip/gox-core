package lsp

// gc_tuning.go —— LSP 长驻进程的 GC 调优。
//
// 背景：GX 编译器在编辑期是分配密集型负载——2000 行源码单次 Compile 约分配
// 124 MB / 8.8 万次 malloc（管线近 30 趟 transform，每趟产出新 token slice）。
// CPU profile 显示热点是 memmove / GC 扫描 / 写屏障，而非某个业务算法。
// 实测（本机 Go 1.27.4，2000 行，warm，12 次平均）：
//
//	GOGC=100（默认）  ~87 ms/次
//	GOGC=400          ~57 ms/次（约 -35%）
//	GOGC=off          ~165 ms/次（堆暴涨，反而更慢）
//
// 取 400 作为甜点值：用适度增大的堆换更低的中止延迟，契合 LSP「编辑期短命
// 分配多、期望响应快」的特征。只在 LSP 可执行入口调用，不影响 CLI 单次命令
// （进程短命、调优无意义）、单元测试（避免全局副作用）与 WASM 端（GC 由宿主管）。
// 用户显式设置 GOGC 时完全尊重，不覆盖。

import (
	"os"
	"runtime/debug"
)

// defaultLSPGCPercent 是 LSP 进程未显式设置 GOGC 时采用的 GC 目标百分比。
const defaultLSPGCPercent = 400

// lspGCPercent 返回给定 GOGC 环境变量下应设置的百分比。
// 返回 -1 表示不干预（用户已显式配置）。
func lspGCPercent(gcEnv string) int {
	if gcEnv != "" {
		return -1
	}
	return defaultLSPGCPercent
}

// TuneGCForLSP 在 LSP 进程启动时调高 GC 目标以降低编辑期编译的中止延迟。
// 仅由可执行入口调用；用户显式设置 GOGC 时不做任何改动。
func TuneGCForLSP() {
	if p := lspGCPercent(os.Getenv("GOGC")); p > 0 {
		debug.SetGCPercent(p)
	}
}
