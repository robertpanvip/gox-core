// emitter_template.go —— GX 模板字符串插值降级（对齐 syntax.transformTemplates）。
//
// 含 ${expr} 的模板降级为字符串拼接：
//
//	`hello ${name}` → "hello " + fmt.Sprint(name)
//	`a${x}b${y}c`   → "a" + fmt.Sprint(x) + "b" + fmt.Sprint(y) + "c"
//	`${1}`          → strconv.Itoa(1)   （整数字面量特化，避免 fmt.Sprint 装箱）
//	`plain text`    → 原样保留（无插值时不降级，compiler 门控一致）
//
// 静态段用 strconv.Quote 转成带引号 Go 字符串；插值段用 syntax.Lexer tokenize
// 后逐 token 输出（保序无损），整数字面量走 strconv.Itoa、其余 fmt.Sprint。
package frontast

import (
	"strconv"
	"strings"

	"github.com/robertpanvip/gox-core/pkg/syntax"
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// fmtImportLine / strconvImportLine 是模板插值所需注入的 import。
const (
	fmtImportLine     = `import "fmt"`
	strconvImportLine = `import "strconv"`
)

// isTemplateLit 判断叶子是否为反引号模板字面量。
func isTemplateLit(n *Node) bool {
	if n == nil || n.Kind != NLit || n.Tok.Text == "" {
		return false
	}
	t := n.Tok.Text
	return len(t) >= 2 && t[0] == '`' && t[len(t)-1] == '`'
}

// emitTemplate 展开单个模板 token（含 ${...}）。无插值时调用方应原样透传、不调本函数。
func (e *Emitter) emitTemplate(n *Node, b *strings.Builder) {
	body := n.Tok.Text[1 : len(n.Tok.Text)-1] // 去首尾反引号
	parts := splitTemplateParts(body)
	var segs []string
	for _, p := range parts {
		if p.isExpr {
			expr := e.templateExprText(p.text, n)
			if expr == "" {
				continue
			}
			if e.templateExprIsInt(p.text, n, expr) {
				e.ctx.needTplImport("strconv", strconvImportLine)
				segs = append(segs, "strconv.Itoa("+expr+")")
			} else {
				e.ctx.needTplImport("fmt", fmtImportLine)
				segs = append(segs, "fmt.Sprint("+expr+")")
			}
		} else if p.text != "" {
			segs = append(segs, strconv.Quote(p.text))
		}
	}
	if len(segs) == 0 {
		b.WriteString(`""`)
		return
	}
	b.WriteString(strings.Join(segs, "+"))
}

// templateExprText 把插值表达式 tokenize，逐 token 输出：标识符按主树绑定做 sig 读补 ()
// 与 pub 改名（对齐 syntax.rewriteSignalReadsInTemplateExpr），其余原样（保序无损）。
func (e *Emitter) templateExprText(text string, ctxNode *Node) string {
	toks := syntaxapi.New(text).AllTokens()
	var sb strings.Builder
	// 记录最近两个显著 token 文本，用于识别 `pkg.Member` 形态（external 大小写还原）。
	var prev1, prev2 string
	for _, t := range toks {
		if t.Kind == syntax.EOF || t.Kind == syntax.Space || t.Kind == syntax.Newline || t.Kind == syntax.Comment {
			continue
		}
		if t.Kind == syntax.Ident {
			// `importAlias.member`：成员按 external 口径还原大写（对齐 syntax.transformExternal）。
			if prev1 == "." && e.ctx.isImportAlias(prev2) && isLowerStartFront(t.Text) {
				sb.WriteString(upperFirstSimple(t.Text))
				prev2, prev1 = prev1, t.Text
				continue
			}
			// 按模板所在作用域查绑定，决定 sig 读与 pub 改名。
			if b := e.ctx.resolver.LookupFrom(ctxNode, t.Text); b != nil {
				mapped := t.Text
				if m, ok := e.ctx.nameCase[t.Text]; ok {
					mapped = m
				}
				sb.WriteString(mapped)
				if b.IsSig() {
					sb.WriteString("()")
				}
				prev2, prev1 = prev1, t.Text
				continue
			}
		}
		sb.WriteString(t.Text)
		prev2, prev1 = prev1, t.Text
	}
	return sb.String()
}

// isImportAlias 判断名字是否为源码 import 的别名（external 大小写还原用）。
func (c *EmitCtx) isImportAlias(name string) bool {
	for _, alias := range c.rootImports {
		if alias == name {
			return true
		}
	}
	return false
}

// templateExprIsInt 判断插值表达式是否可静态判为 int（对齐 syntax.exprIsInt）：
// 单个整数字面量，或单个标识符且其绑定类型是 int。
func (e *Emitter) templateExprIsInt(text string, ctxNode *Node, generated string) bool {
	if text == "" {
		return false
	}
	toks := syntaxapi.New(text).AllTokens()
	sig := []syntax.Token{}
	for _, t := range toks {
		if t.Kind == syntax.EOF || t.Kind == syntax.Space || t.Kind == syntax.Newline || t.Kind == syntax.Comment {
			continue
		}
		sig = append(sig, t)
	}
	if len(sig) != 1 {
		return false // 多 token 表达式保守不特化
	}
	t := sig[0]
	if t.Kind == syntax.Number {
		return !strings.ContainsAny(t.Text, ".eEpP")
	}
	if t.Kind == syntax.Ident {
		if t.Text == "true" || t.Text == "false" || t.Text == "nil" {
			return false
		}
		if b := e.ctx.resolver.LookupFrom(ctxNode, t.Text); b != nil {
			return b.Type.Kind == TNamed && b.Type.Name == "int"
		}
	}
	return false
}
