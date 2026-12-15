// jsx_project.go —— 统一 JSX 语法树 → compiler 语义树的投影层。
//
// 语法解析由 syntaxapi.ParseJSX 唯一负责（纯语法、保留原文/Pos）。本文件把
// 统一 AST 投影为 compiler 的 JsxNodeI 强类型树，并在此阶段附加所有编译语义：
//   - 元素具体节点类型（newElemNode：div→*DivNode …）
//   - 元素属性契约（ElemContractName）与属性类型（ElemAttrType）
//   - 建树期诊断（attrIssues / jsxControlStmtIssue / jsxBlockCommentIssue）
//   - 条件指令聚合（foldJsxConds）
//   - 文本规范化（syntaxapi.NormalizeText）
//
// 依赖方向：compiler → syntaxapi（语法），syntaxapi 不依赖 compiler。
package compiler

import (
	"strings"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
	"github.com/robertpanvip/gox-core/runtime/scene"
)

// buildCompilerJsxNode 把统一语法树投影为 compiler 语义树。
func buildCompilerJsxNode(s *syntaxapi.JSXNode) JsxNodeI {
	if s == nil {
		return nil
	}
	n := &JsxNode{
		Name:      s.Name,
		Component: s.Component,
		SelfClose: s.SelfClose,
	}
	if !n.Component {
		n.ContractType = scene.ElemContractName(n.Name)
	}
	// 属性：投影时附加类型 + 建树期诊断（对齐原 p.newAttr）。
	for _, sa := range s.Attrs {
		a := JsxAttr{
			Name:     sa.Name,
			Value:    sa.Value,
			Kind:     JsxAttrKind(sa.Kind),
			Optional: sa.Optional,
		}
		if n.ContractType != "" {
			a.ValueType = scene.ElemAttrType(n.Name, sa.Name)
		}
		n.Attrs = append(n.Attrs, a)
		n.Issues = append(n.Issues, attrIssues(sa.Name, sa.Value, JsxAttrKind(sa.Kind))...)
	}
	// 元素级子节点：NormalizeText + 块注释丢弃 + 控制语句诊断（原 parseChildren 口径）。
	n.Children = foldJsxConds(projectElemChildren(s.Children, n))
	return newElemNode(n)
}

// projectElemChildren 投影元素子节点（原 parseChildren 语义）。
func projectElemChildren(in []syntaxapi.JSXChild, owner *JsxNode) []JsxChild {
	var out []JsxChild
	for _, c := range in {
		switch c.Kind {
		case syntaxapi.JSXChildElement:
			out = append(out, JsxChild{Kind: JsxChildElement, Node: buildCompilerJsxNode(c.Node)})
		case syntaxapi.JSXChildExpr:
			// 对齐原 parseChildren：{/* ... */} 整块丢弃 + 诊断。
			if strings.HasPrefix(strings.TrimSpace(c.Text), "/*") {
				owner.Issues = append(owner.Issues, jsxBlockCommentIssue())
				continue
			}
			out = append(out, JsxChild{Kind: JsxChildExpr, Text: c.Text})
		case syntaxapi.JSXChildCond:
			out = append(out, JsxChild{Kind: JsxChildCond, Cond: projectJsxCond(c.Cond)})
		case syntaxapi.JSXChildText:
			txt := syntaxapi.NormalizeText(c.Text)
			if txt != "" {
				if s := jsxControlStmtIssue(txt); s.Code != "" {
					owner.Issues = append(owner.Issues, s)
				}
				out = append(out, JsxChild{Kind: JsxChildText, Text: txt})
			}
		}
	}
	return out
}

// projectJsxCond 投影条件块（if/else-if/else 块语法）。
func projectJsxCond(s *syntaxapi.JSXCond) *JsxCond {
	if s == nil {
		return nil
	}
	c := &JsxCond{}
	for _, br := range s.Branches {
		// 条件块内子节点走原 parseCondBlock 口径：文本保留原文（非 NormalizeText），
		// expr 不丢弃块注释、不收集诊断；元素仍递归完整投影。
		c.Branches = append(c.Branches, JsxCondBranch{
			Test:     br.Test,
			Children: foldJsxConds(projectCondChildren(br.Children)),
		})
	}
	return c
}

// projectCondChildren 投影条件块内子节点（原 parseCondBlock 语义：文本原文保留）。
func projectCondChildren(in []syntaxapi.JSXChild) []JsxChild {
	var out []JsxChild
	for _, c := range in {
		switch c.Kind {
		case syntaxapi.JSXChildElement:
			out = append(out, JsxChild{Kind: JsxChildElement, Node: buildCompilerJsxNode(c.Node)})
		case syntaxapi.JSXChildExpr:
			out = append(out, JsxChild{Kind: JsxChildExpr, Text: c.Text})
		case syntaxapi.JSXChildCond:
			out = append(out, JsxChild{Kind: JsxChildCond, Cond: projectJsxCond(c.Cond)})
		case syntaxapi.JSXChildText:
			// 原 parseCondBlock：TrimSpace 非空则保留原文。
			if strings.TrimSpace(c.Text) != "" {
				out = append(out, JsxChild{Kind: JsxChildText, Text: c.Text})
			}
		}
	}
	return out
}
