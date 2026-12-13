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
	"strings"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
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
//
// 关键：必须在**原 JSON 树上原地改写** character，不能用 reqPositionEnvelope 这类
// 只含 textDocument/position/range 的精简结构 Unmarshal→Marshal 重建整个 body——
// 那样会丢掉 rename.newName、codeAction/completion.context、formatting.options 等
// 所有其它请求字段。此前实现在含中文/emoji 的行上（触发列换算）静默丢弃这些字段：
// rename 报 "empty newName"、基于诊断的 quickfix 全失效。改用通用 map[string]any
// 树只替换 character 数值，其余字段逐字节保真（code review P1，守门测试覆盖）。
func convertBodyPositionsToBytes(body []byte, linesForURI func(uri string) []string) []byte {
	var root any
	if err := json.Unmarshal(body, &root); err != nil {
		return body
	}
	obj, ok := root.(map[string]any)
	if !ok {
		return body
	}
	// 取 textDocument.uri（LSP 请求里 uri 一定在 params 顶层；取不到则不换算）。
	uri := ""
	if td, ok := obj["textDocument"].(map[string]any); ok {
		uri, _ = td["uri"].(string)
	}
	lines := linesForURI(uri)
	if len(lines) == 0 {
		return body // 无文档上下文，无法换算，保持原样（ASCII 场景等价）
	}
	changed := false
	// 只定点改写 params 顶层的 position / range —— 这正是原 envelope 覆盖的范围，
	// 不扩大到 context.diagnostics 里的 range（客户端已用 UTF-16 报告的诊断列，
	// 不应被当作本端产物二次换算）。用 map[string]any 保留其它所有兄弟字段。
	convPos := func(v any) {
		p, ok := v.(map[string]any)
		if !ok {
			return
		}
		line, ok1 := p["line"].(float64)
		ch, ok2 := p["character"].(float64)
		if !ok1 || !ok2 {
			return
		}
		li := int(line)
		if li < 0 || li >= len(lines) {
			return
		}
		newCh := float64(syntaxapi.Utf16ColToByteCol(lines[li], int(ch)))
		if newCh != ch {
			p["character"] = newCh
			changed = true
		}
	}
	convPos(obj["position"])
	if rng, ok := obj["range"].(map[string]any); ok {
		convPos(rng["start"])
		convPos(rng["end"])
	}
	if !changed {
		return body
	}
	out, err := json.Marshal(obj)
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
					n["character"] = syntaxapi.ByteColToUtf16Col(lines[li], int(ch))
				}
			}
		}
		for key, val := range n {
			// WorkspaceEdit.Changes 是 map[uri][]TextEdit：URI 作为 key，TextEdit
			// 内部没有 uri 字段。若不用 key 更新 curURI，跨文件 rename 的目标文件
			// 编辑会用请求文档的行做字节列→UTF-16 换算——目标文件含中文/emoji 时
			// 编辑列整体偏移（code review P1）。识别 scheme:// 形状的 key 即视作 URI。
			nextURI := curURI
			if isURIKey(key) {
				nextURI = key
			}
			walkCharsUtf16(val, defaultLines, linesForURI, nextURI)
		}
	case []any:
		for _, val := range n {
			walkCharsUtf16(val, defaultLines, linesForURI, curURI)
		}
	}
}

// isURIKey 判断 map key 是否为文档 URI（含 scheme://，如 file:///x.gx、
// untitled:、git: 等）。WorkspaceEdit.Changes 用它做 key。保守判定：必须含 "://"，
// 避免把普通字符串 key 误当 URI。
func isURIKey(key string) bool {
	return strings.Contains(key, "://")
}
