// emitter_imports.go —— ReconcileImports 对齐：源码已有 import 别名时复用别名，
// 不重复注入默认 import，并把生成引用里的默认包名前缀改成源码别名。
//
// compiler.ReconcileImports 用 IsGen 标记的占位别名改名；frontast 是字符串旁路生成，
// 采用受控后处理：Emit 收尾时对生成文本里"标识符边界的包限定前缀"做替换，
// 跳过字符串/原始字符串字面量内容，避免误伤。只处理生成的默认前缀
// (scene/list/strconv)，源码里用户手写的引用原样保留（本就是别名）。
package frontast

import "strings"

// pkgSuffixes 是生成期默认前缀 → import path 后缀的映射（与 sortedImports 同源）。
var pkgSuffixes = map[string]string{
	"scene":   "/runtime/scene",
	"list":    "/runtime/list",
	"strconv": "/strconv",
	"fmt":     "/fmt",
}

// srcImportAlias 返回源码里 path 后缀对应的别名（导入了但用默认包名时也返回末段名）。
// 未导入返回空串。suffix 如 "/runtime/scene" / "strconv"。
func (c *EmitCtx) srcImportAlias(suffix string) string {
	if c.rootImports == nil {
		return ""
	}
	return c.rootImports[suffix]
}

// srcHasImport 判断源码是否已导入 path 后缀。
func (c *EmitCtx) srcHasImport(suffix string) bool {
	return c.srcImportAlias(suffix) != ""
}

// builtinSuffix 返回包名对应的已知 import path 后缀（scene/list/strconv/fmt）；未知返回空。
func builtinSuffix(pkg string) string {
	return pkgSuffixes[pkg]
}

// reconcileImportPrefixes 把生成文本里的默认包前缀（scene. / list. / strconv. / fmt.）
// 替换为源码实际别名。跳过字符串字面量，只在标识符边界替换。
func reconcileImportPrefixes(body string, aliases map[string]string) string {
	if len(aliases) == 0 {
		return body
	}
	var b strings.Builder
	b.Grow(len(body))
	i := 0
	n := len(body)
	for i < n {
		ch := body[i]
		// 字符串字面量：整体跳过（"'\"`）。
		if ch == '"' || ch == '\'' || ch == '`' {
			quote := ch
			b.WriteByte(ch)
			i++
			for i < n {
				c := body[i]
				b.WriteByte(c)
				i++
				if c == '\\' && quote != '`' && i < n {
					b.WriteByte(body[i])
					i++
					continue
				}
				if c == quote {
					break
				}
			}
			continue
		}
		// 标识符起点：尝试匹配已知默认前缀 + '.'，且左边界不是标识符字符。
		if isIdentStartByte(ch) && (i == 0 || !isIdentPartByte(body[i-1]) && body[i-1] != '.') {
			matched := false
			for prefix, alias := range aliases {
				if alias == prefix || alias == "" {
					continue
				}
				if strings.HasPrefix(body[i:], prefix+".") {
					b.WriteString(alias)
					b.WriteByte('.')
					i += len(prefix) + 1
					matched = true
					break
				}
			}
			if matched {
				continue
			}
		}
		b.WriteByte(ch)
		i++
	}
	return b.String()
}

func isIdentStartByte(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isIdentPartByte(c byte) bool {
	return isIdentStartByte(c) || (c >= '0' && c <= '9')
}
