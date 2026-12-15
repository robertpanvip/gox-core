// jsx_tree.go —— JSX 语义树类型定义 + 条件指令聚合 + 解析入口。
//
// 语法解析已统一到 syntaxapi.ParseJSX（唯一语法权威，纯语法保留原文/Pos）。
// compiler 侧只保留语义：本文件定义 JsxNodeI 强类型树、条件指令 fold；
// 统一 AST → 语义树的投影在 jsx_project.go。不承载格式化。
//
// 类型真相在 runtime/scene 的 *Props 声明里，不在 compiler 手写。
// 严格只读：JsxInfo 是旁挂视图，不进 Children、不改 Tok，故 Print(Parse(src))==src。
package compiler

import (
	"strings"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// JsxAttrKind 属性形态：布尔 / 字符串字面量 / {expr} 表达式。
type JsxAttrKind int

const (
	JsxAttrBool JsxAttrKind = iota
	JsxAttrString
	JsxAttrExpr
)

// JsxAttr 是一个 JSX 属性。Value 对 String 是含引号原文、对 Expr 是 { } 内源码。
type JsxAttr struct {
	Name     string
	Value    string
	Kind     JsxAttrKind
	Optional bool // name?={expr}：值为空/nil 时不写入

	// ValueType 是建树时从元素 Props 契约声明读出的属性期望类型（如
	// style→"scene.Style"、fill→"string"、onClick→"func(scene.EventContext)"）。
	// 空串表示该属性未在契约声明，按弱类型透传。类型真相在 runtime/scene 的
	// *Props 结构体声明里，不在 compiler 手写。
	ValueType string
}

// JsxChildKind 子节点形态：文本 / {expr} / 子元素。
type JsxChildKind int

const (
	JsxChildText JsxChildKind = iota
	JsxChildExpr
	JsxChildElement
	JsxChildCond // if/else-if/else 属性指令聚合出的条件分支（旁挂，不进打印）
)

// JsxChild 是一个 JSX 子节点。Text 对 Text/Expr 是原文，Node 对 Element 是子元素。
// Cond 仅对 JsxChildCond 有效，承载条件分支结构。
type JsxChild struct {
	Kind JsxChildKind
	Text string
	Node JsxNodeI
	Cond *JsxCond
}

// JsxCondBranch 是条件分支的一支：test 为空表示 else 兜底；Children 是该支子树。
type JsxCondBranch struct {
	Test     string
	Children []JsxChild
}

// JsxCond 是 if/else-if/else 属性指令聚合出的条件结构（只读旁挂）。
type JsxCond struct {
	Branches []JsxCondBranch
}

// JsxNode 是一个 JSX 元素（首标签 + 属性 + 子节点）。
type JsxNode struct {
	Name      string
	Attrs     []JsxAttr
	Children  []JsxChild
	Component bool // 大写开头或含 '.' 的复合组件名
	SelfClose bool

	// ContractType 是建树时识别出的元素属性契约类型名（如 "DivProps"、
	// "PathProps"）；空串表示无声明契约的自定义 tag。类型真相在 runtime/scene。
	ContractType string

	// Issues 是建树期就地捕获的形态诊断候选（只读旁挂，不进 Children/打印）。
	// 判定只依赖节点自身信息（属性名/值、子节点文本），与 compiler 的 token 流
	// 诊断同口径；收集时由 Diagnose 补 NJsx token 坐标（块内无独立 Pos）。
	Issues []DiagSeed
}

// jsxCondDirective 返回元素上的条件指令名（if/else-if/else）；无则返回空串。
// 一个元素多个指令只取第一个。
func jsxCondDirective(node JsxNodeI) string {
	if node == nil {
		return ""
	}
	for _, a := range node.ElemAttrs() {
		switch a.Name {
		case "if", "else-if", "else":
			return a.Name
		}
	}
	return ""
}

// jsxCondBranchFromElem 把一个带指令属性的元素转成条件分支，并剔除指令属性。
// if/else-if 取表达式，else 的 test 为空（兜底）。
// 注意 JsxAttr 是值类型切片，剔除指令需重建 Attrs 切片；通过 ElemBase() 修改。
func jsxCondBranchFromElem(node JsxNodeI) JsxCondBranch {
	test := ""
	base := node.ElemBase()
	kept := make([]JsxAttr, 0, len(base.Attrs))
	for _, a := range base.Attrs {
		switch a.Name {
		case "if", "else-if":
			test = a.Value
		case "else":
			test = ""
		default:
			kept = append(kept, a)
		}
	}
	base.Attrs = kept // 指令属性绝不作为普通属性/Props 传递
	return JsxCondBranch{
		Test:     test,
		Children: []JsxChild{{Kind: JsxChildElement, Node: node}},
	}
}

// foldJsxConds 扫描一层 children，把带条件指令的连续兄弟元素聚合成一个 JsxChildCond。
// 链中间的纯空白被丢弃；遇非条件兄弟则链结束。
func foldJsxConds(children []JsxChild) []JsxChild {
	var out []JsxChild
	for i := 0; i < len(children); {
		c := children[i]
		if c.Kind != JsxChildElement || jsxCondDirective(c.Node) == "" {
			out = append(out, c)
			i++
			continue
		}
		cond := &JsxCond{}
		cond.Branches = append(cond.Branches, jsxCondBranchFromElem(c.Node))
		i++
		for i < len(children) {
			// 窥视：跳过分支间的纯空白排版残留，只有确认下一兄弟是指令才消费。
			k := i
			for k < len(children) && children[k].Kind == JsxChildText && strings.TrimSpace(children[k].Text) == "" {
				k++
			}
			if k >= len(children) || children[k].Kind != JsxChildElement ||
				jsxCondDirective(children[k].Node) == "" {
				break
			}
			dir := jsxCondDirective(children[k].Node)
			cond.Branches = append(cond.Branches, jsxCondBranchFromElem(children[k].Node))
			i = k + 1
			if dir == "else" {
				break
			}
		}
		out = append(out, JsxChild{Kind: JsxChildCond, Cond: cond})
	}
	return out
}

// parseJsxTree 从 JSX token 原文解析出语义树。失败（空/非 < 开头）返回 nil。
func parseJsxTree(raw string) JsxNodeI {
	// 语法解析统一走 syntaxapi.ParseJSX（唯一语法权威，纯语法保留原文/Pos）；
	// compiler 只做语义投影（契约/类型/诊断/fold/NormalizeText）。
	return buildCompilerJsxNode(syntaxapi.ParseJSX(raw, syntaxapi.NoPos))
}
