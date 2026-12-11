package gxcore

// format.go —— 协议无关的格式化门面。
//
// 设计目标（与 diagnostic.go / editorapi.go 一致）：一份格式化逻辑同时服务两个消费者——
//   - gox-lsp（VSCode 前端）：textDocument/formatting 与 `gox fmt` CLI；
//   - PSI/JNI（IDEA 前端）：经 gxcore → JNI 消费，供编辑器 Ctrl+Alt+L 格式化。
//
// 两个入口，按文件类型分流：
//   - Format(src)   格式化 GX 源码：JSX 区域按统一规则重排 + Go 片段缩进/空白规范化；
//   - FormatGo(src) 格式化纯 Go 源码：直接走标准库 go/format（完整 gofmt 语义）。
//
// 两者都只改排版不改语义，且与 VSCode LSP、CLI 同源（server.go:formatting 与
// goxlsp.Session.Format 均调 compiler.Format）。

import (
	"go/format"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// Format 格式化 GX 源码，返回排版后的源码；语义不变（幂等）。
// 底层复用 compiler.Format：JSX 重排 + Go 片段缩进/空白规范化。
// 输入为空或无可排版内容时原样返回。
func Format(src string) string {
	return compiler.Format(src)
}

// FormatGo 用标准 gofmt 格式化纯 Go 源码，返回排版后的源码。
//
// 与 Format 的区别：Format 面向 GX（含 JSX/语法糖，做保序空白规范化）；
// FormatGo 面向合法 .go 文件，直接调用 go/format.Source，得到与 `gofmt` 命令
// 完全一致的结果（含 tab 缩进、import 排序、对齐等完整语义）。
//
// 若输入不是合法 Go（语法错误 / GX 语法糖），go/format.Source 会失败：此时
// 回退到 compiler.Format 做保序空白规范化，保证「格式化永不返回空、永不破坏源码」。
func FormatGo(src string) string {
	if src == "" {
		return ""
	}
	out, err := format.Source([]byte(src))
	if err != nil {
		return compiler.Format(src)
	}
	return string(out)
}
