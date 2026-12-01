package lsp

// position_encoding.go — 在 LSP 协议边界把 Position.Character 在
// UTF-16（LSP 默认）与 UTF-8 字节列（GX 编译器内部）之间转换。
//
// 采用集中式方案：所有 handler 从 body 解析 TextDocumentPositionParams，
// 所以在 handleRequest 入口统一把 body 里的 position 转成字节列（handler 零改动）；
// 响应侧把 result / 诊断里的 Character 从字节列转回 UTF-16。
// 转换只改 Character（列），行号不受编码影响。

import (
	"encoding/json"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

// reqPositionEnvelope 请求里与位置相关的通用外壳。覆盖 TextDocumentPositionParams、
// range 类请求（rename 的 position、codeAction 的 range）等。
type reqPositionEnvelope struct {
	TextDocument struct {
		URI string `json:"uri"`
	} `json:"textDocument"`
	Position *Position `json:"position"`
	Range    *Range    `json:"range"`
}

// convertBodyPositionsToBytes 把请求 body 里的 position/range 的 Character 从 UTF-16
// 转成字节列，返回新 body。linesForURI 按 uri 提供源码行；取不到就不转换（保持原样）。
func convertBodyPositionsToBytes(body []byte, linesForURI func(uri string) []string) []byte {
	var env reqPositionEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return body
	}
	lines := linesForURI(env.TextDocument.URI)
	if len(lines) == 0 {
		return body // 无文档上下文，无法换算，保持原样（ASCII 场景等价）
	}
	changed := false
	conv := func(p *Position) {
		if p == nil || p.Line < 0 || p.Line >= len(lines) {
			return
		}
		newChar := compiler.Utf16ColToByteCol(lines[p.Line], p.Character)
		if newChar != p.Character {
			changed = true
			p.Character = newChar
		}
	}
	conv(env.Position)
	if env.Range != nil {
		conv(&env.Range.Start)
		conv(&env.Range.End)
	}
	if !changed {
		return body
	}
	out, err := json.Marshal(env)
	if err != nil {
		return body
	}
	return out
}

// convertValueCharsToUtf16 递归遍历 JSON 值，把所有 "character" 字段从字节列转成 UTF-16。
// linesForURI 按 uri 提供源码行；无 uri 上下文时用 defaultLines。
// 用 JSON round-trip，兼容 Location / Diagnostic / Range / WorkspaceEdit 等各类响应。
func convertValueCharsToUtf16(v any, defaultLines []string, linesForURI func(uri string) []string) any {
	raw, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var node any
	if err := json.Unmarshal(raw, &node); err != nil {
		return v
	}
	walkCharsUtf16(node, defaultLines, linesForURI, "")
	return node
}

// walkCharsUtf16 递归把 obj 及其子树里的 character 字段转成 UTF-16 列。
// curURI 记录最近遇到的 uri（用于选取正确的源码行）。
func walkCharsUtf16(node any, defaultLines []string, linesForURI func(uri string) []string, curURI string) {
	switch n := node.(type) {
	case map[string]any:
		if u, ok := n["uri"].(string); ok && u != "" {
			curURI = u
		}
		if line, ok := n["line"].(float64); ok {
			if ch, ok := n["character"].(float64); ok {
				lines := defaultLines
				if curURI != "" {
					if l := linesForURI(curURI); len(l) > 0 {
						lines = l
					}
				}
				li := int(line)
				if li >= 0 && li < len(lines) {
					n["character"] = compiler.ByteColToUtf16Col(lines[li], int(ch))
				}
			}
		}
		for _, val := range n {
			walkCharsUtf16(val, defaultLines, linesForURI, curURI)
		}
	case []any:
		for _, val := range n {
			walkCharsUtf16(val, defaultLines, linesForURI, curURI)
		}
	}
}
