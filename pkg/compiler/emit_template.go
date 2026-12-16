// emit_template.go —— GX 模板字符串插值降级（对齐 syntax.transformTemplates）。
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
package compiler

import (
	goparser "go/parser"
	"strconv"
	"strings"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// fmtImportLine / strconvImportLine 是模板插值所需注入的 import。
const (
	fmtImportLine     = `import "fmt"`
	strconvImportLine = `import "strconv"`
)

// isValidGoExpr 判断文本是否为合法 Go 表达式。用于识别 raw string 里
// 非表达式的 ${...} 片段（如 "${/}"、"${:}"），避免误降级为字符串拼接。
func isValidGoExpr(s string) bool {
	if s == "" {
		return false
	}
	_, err := goparser.ParseExpr(s)
	return err == nil
}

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
			// 一次 tokenize 同时得到改写文本与 int 判定（原先 templateExprText /
			// templateExprIsInt 对同一文本各词法化一遍）。
			expr, isInt := e.emitTemplateExpr(p.text, n)
			// 插值内容必须是合法 Go 表达式。Go raw string 中 "${/}"、"${:}" 之类
			// 是普通文本（如 cmd/go script 测试模板里的占位符），并非 JS 模板插值；
			// 若当作表达式会生成 fmt.Sprint(/) 等非法 Go（scriptreadme_test.go 踩中）。
			// 改写后仍是非法表达式时，把整个 ${...} 作为字面文本原样输出。
			if expr == "" || !isValidGoExpr(expr) {
				segs = append(segs, strconv.Quote("${"+p.text+"}"))
				continue
			}
			if isInt {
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

// emitTemplateExpr 把插值表达式降级为 Go 文本，一次 tokenize 同时给出是否可静态判为 int。
// 逐 token 输出：标识符按主树绑定做 sig 读补 () 与 pub 改名、importAlias.member 按 external
// 口径还原大写（对齐 syntax.rewriteSignalReadsInTemplateExpr），其余原样（保序无损）。
// isInt 对齐 syntax.exprIsInt：单个整数字面量，或单个标识符且绑定类型为 int。
func (e *Emitter) emitTemplateExpr(text string, ctxNode *Node) (string, bool) {
	toks := syntaxapi.New(text).AllTokens()
	// 显著 token（跳过 trivia），供 int 判定复用，避免二次词法化。
	sig := make([]syntaxapi.Token, 0, len(toks))
	var sb strings.Builder
	// 记录最近两个显著 token 文本，用于识别 `pkg.Member` 形态（external 大小写还原）。
	var prev1, prev2 string
	for _, t := range toks {
		if t.Kind == syntaxapi.EOF || t.Kind == syntaxapi.Space || t.Kind == syntaxapi.Newline || t.Kind == syntaxapi.Comment {
			continue
		}
		sig = append(sig, t)
		if t.Kind == syntaxapi.Ident {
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
	return sb.String(), templateSigIsInt(e, sig, ctxNode)
}

// templateSigIsInt 从已收集的显著 token 判断是否可静态判为 int（对齐 syntax.exprIsInt）。
// 多 token 保守不特化；单 token 为整数字面量或 int 类型标识符时返回 true。
func templateSigIsInt(e *Emitter, sig []syntaxapi.Token, ctxNode *Node) bool {
	if len(sig) != 1 {
		return false
	}
	t := sig[0]
	if t.Kind == syntaxapi.Number {
		return !strings.ContainsAny(t.Text, ".eEpP")
	}
	if t.Kind == syntaxapi.Ident && t.Text != "true" && t.Text != "false" && t.Text != "nil" {
		if b := e.ctx.resolver.LookupFrom(ctxNode, t.Text); b != nil {
			return b.Type.Kind == TNamed && b.Type.Name == "int"
		}
	}
	return false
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
