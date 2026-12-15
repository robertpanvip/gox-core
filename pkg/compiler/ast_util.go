// astutil.go —— 从 lower.go 迁移的公共 AST 工具函数（删除旧管线后保留）。
// 这些函数只依赖 Node/compiler 基础能力，不依赖任何 lower pass，可独立存在。

package compiler

import (
	"strings"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// upperFirst 委托 syntaxapi.UpperFirst（Unicode 无条件大写权威）。
// 原实现用 strings.ToUpper 处理单 rune，与 unicode.ToUpper 行为等价，零差异。
func upperFirst(s string) string { return syntaxapi.UpperFirst(s) }

// --- importPackageName ---
func importPackageName(n *Node) string {
	alias := ""
	path := ""
	for _, c := range n.Children {
		if c.Kind == NIdent && c.Name != "" && alias == "" {
			alias = c.Name
		}
		if c.Kind == NLit && strings.HasPrefix(c.Text(), "\"") {
			path = strings.Trim(c.Text(), "\"`")
		}
	}
	if alias != "" {
		return alias
	}
	if path == "" {
		return ""
	}
	seg := path
	if i := strings.LastIndex(seg, "/"); i >= 0 {
		seg = seg[i+1:]
	}
	return seg
}

// --- collectImportPaths ---
func collectImportPaths(root *Node) map[string]bool {
	out := map[string]bool{}
	walk(root, func(n *Node) bool {
		if n.Kind == NImport {
			if p := importPackageName(n); p != "" {
				out[p] = true
			}
		}
		return true
	})
	return out
}

// --- tplPart ---
type tplPart struct {
	text   string
	isExpr bool
}

// --- splitTemplateParts ---
func splitTemplateParts(body string) []tplPart {
	var parts []tplPart
	var lit strings.Builder
	for i := 0; i < len(body); {
		if body[i] == '$' && i+1 < len(body) && body[i+1] == '{' {
			parts = append(parts, tplPart{text: lit.String()})
			lit.Reset()
			exprStart := i + 2
			j := exprStart
			depth := 1
			for j < len(body) && depth > 0 {
				c := body[j]
				switch c {
				case '"', '\'', '`':
					q := c
					j++
					for j < len(body) {
						if q != '`' && body[j] == '\\' {
							j += 2
							continue
						}
						if body[j] == q {
							j++
							break
						}
						j++
					}
					continue
				case '{':
					depth++
				case '}':
					depth--
				}
				j++
			}
			if depth == 0 {
				parts = append(parts, tplPart{text: body[exprStart : j-1], isExpr: true})
				i = j
			} else {
				lit.WriteString(body[i:])
				i = len(body)
			}
			continue
		}
		lit.WriteByte(body[i])
		i++
	}
	parts = append(parts, tplPart{text: lit.String()})
	return parts
}
