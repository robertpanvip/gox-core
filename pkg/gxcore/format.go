package gxcore

// format.go —— 协议无关的格式化门面。
//
// 设计目标（与 diagnostic.go / editorapi.go 一致）：一份格式化逻辑同时服务两个消费者——
//   - gox-lsp（VSCode 前端）：textDocument/formatting 与 `gox fmt` CLI；
//   - PSI/JNI（IDEA 前端）：经 gxcore → JNI 消费，供编辑器 Ctrl+Alt+L 格式化。
//
// 底层直接复用 compiler.Format（GX 源码 = Go 语法 + 内嵌 JSX：Go 片段原样保留，
// JSX 区域按统一规则重排），不在这里重造规则。注意：本函数只负责排版，
// 保持与 VSCode LSP、CLI 完全一致的格式化语义（server.go:formatting 与
// goxlsp.Session.Format 均调 compiler.Format）。

import "github.com/robertpanvip/gox-core/pkg/compiler"

// Format 格式化 GX 源码，返回排版后的源码；语义不变（幂等）。
// 输入为空或无可排版内容时原样返回。
func Format(src string) string {
	return compiler.Format(src)
}
