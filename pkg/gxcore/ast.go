// Package gxcore 提供 GX(.gx) 语言的统一结构核心。
//
// 设计目标（见 remote-psi/docs/24 §2.1）：一份层级 AST 同时服务两个消费者——
//   - gox-lsp：语义查询的 by-id 锚点；
//   - remote-psi-framework：投影为 Snapshot → byId PSI → idea-plugin。
//
// 边界：
//   - 本包只做「结构」——Token 流 → 带稳定 nodeId 的层级树，不重复 compiler 的
//     转译/类型检查语义。语义（定义/引用/悬停）在 semantics.go 中复用 compiler.Analysis
//     与 internal/typecheck，不在这里重新实现。
//   - AST 节点用扁平切片 + 索引导航（Children/Parent 存索引），与 framework 的
//     []NodeRecord 同构，P2 可直接投影，无需二次建树。
//   - 对外身份是 NodeID(uint64)，由结构路径 FNV-1a 决定；索引只在本 AST 内有效。
//     与 framework 约定一致：index 仅内部用，边界只传 NodeID。
package gxcore

import "fmt"

// NodeID 是节点的稳定身份。0 保留为 null（对齐 framework 的 NULL_ID）。
type NodeID uint64

// NullNodeID 表示「无节点」，与 ABI 的 MaxUint64 null 语义对齐由消费方转换。
const NullNodeID NodeID = 0

// NodeKind 是结构节点类别。命名对齐 JetBrains Go 插件 PSI 与 docs/24 §3.3 的期望树。
// 数值稳定，作为 languageId=6 内的 typeId 基础（P2 会做偏移映射）。
type NodeKind uint16

const (
	NFile NodeKind = iota + 1
	NPackageClause
	NImportList
	NImportSpec
	NPubModifier
	NFunctionDecl
	NMethodDecl
	NReceiver
	NSignature
	NParameterList
	NParameter
	NResultList
	NTypeSpec
	NTypeDecl
	NEnumDecl
	NEnumMember
	NStructType
	NInterfaceType
	NFieldDecl
	NBlock
	NVarDecl
	NConstDecl
	NSignalDecl // sig
	NLetDecl    // let
	NAssignment
	NShortVarDecl // :=
	NCallExpr
	NIdentExpr
	NSelectorExpr
	NLambdaExpr // =>
	NTemplateExpr
	NInterpolation
	NJSXElement
	NJSXAttribute
	NJSXText
	NJSXFor
	NIfStmt
	NForStmt
	NTypeGuard // is
	NErrorProp // ?
	NUnionType
	NExpr
	NLiteral
	NOperator
	NComment
	NErrorElement // 容错节点，不崩
)

var nodeKindNames = map[NodeKind]string{
	NFile: "FILE", NPackageClause: "PACKAGE_CLAUSE", NImportList: "IMPORT_LIST",
	NImportSpec: "IMPORT_SPEC", NPubModifier: "PUB_MODIFIER",
	NFunctionDecl: "FUNCTION_DECL", NMethodDecl: "METHOD_DECL", NReceiver: "RECEIVER",
	NSignature: "SIGNATURE", NParameterList: "PARAMETER_LIST", NParameter: "PARAMETER",
	NResultList: "RESULT_LIST", NTypeSpec: "TYPE_SPEC", NTypeDecl: "TYPE_DECL",
	NEnumDecl: "ENUM_DECL", NEnumMember: "ENUM_MEMBER", NStructType: "STRUCT_TYPE",
	NInterfaceType: "INTERFACE_TYPE", NFieldDecl: "FIELD_DECL", NBlock: "BLOCK",
	NVarDecl: "VAR_DECL", NConstDecl: "CONST_DECL", NSignalDecl: "SIGNAL_DECL",
	NLetDecl: "LET_DECL", NAssignment: "ASSIGNMENT", NShortVarDecl: "SHORT_VAR_DECL",
	NCallExpr: "CALL_EXPR", NIdentExpr: "IDENT_EXPR", NSelectorExpr: "SELECTOR_EXPR",
	NLambdaExpr: "LAMBDA_EXPR", NTemplateExpr: "TEMPLATE_EXPR", NInterpolation: "INTERPOLATION",
	NJSXElement: "JSX_ELEMENT", NJSXAttribute: "JSX_ATTRIBUTE", NJSXText: "JSX_TEXT",
	NJSXFor: "JSX_FOR", NIfStmt: "IF_STATEMENT", NForStmt: "FOR_STATEMENT",
	NTypeGuard: "TYPE_GUARD", NErrorProp: "ERROR_PROP_EXPR", NUnionType: "UNION_TYPE",
	NExpr: "EXPR", NLiteral: "LITERAL", NOperator: "OPERATOR", NComment: "COMMENT",
	NErrorElement: "ERROR_ELEMENT",
}

func (k NodeKind) String() string {
	if s, ok := nodeKindNames[k]; ok {
		return s
	}
	return fmt.Sprintf("NODE_%d", uint16(k))
}

// Node 是一个结构节点。索引字段只在单个 AST 内有效；跨边界只传 NodeID。
type Node struct {
	ID       NodeID
	Kind     NodeKind
	Name     string // 声明名/标识符文本，非命名节点为空
	Start    int    // UTF-8 字节偏移（半开区间）
	End      int
	StartUTF16 int // UTF-16 code unit 偏移（PSI/LSP 消费）
	EndUTF16   int
	Parent   int // 父索引，-1 为根
	Children []int
	// Named 表示这是一个可跳转的声明或可解析的引用锚点。
	Named bool
	// IsDeclaration 区分声明与引用（P1 精确边需要）。
	IsDeclaration bool
}

// AST 是一棵扁平存储的层级树。Nodes[0] 恒为根节点（NFile）。
type AST struct {
	Nodes   []Node
	byID    map[NodeID]int // NodeID → 索引，O(1) 导航
	byStart map[int]int    // Start(byte offset) → 索引，供语义层按 DeclPos.Offset 反查节点
	Src     string        // 原始源码，便于 Name/文本回溯
}

// NodeAtOffset 按字节偏移取"从该偏移开始"的节点（语义层把 compiler.Binding.DeclPos
// 映射回 AST 节点用）。同一偏移可能有多个节点（如 PARAMETER 与其 IDENT_EXPR），
// 返回最内层（最后加入、区间最短）的那个。
func (a *AST) NodeAtOffset(off int) *Node {
	if a == nil {
		return nil
	}
	i, ok := a.byStart[off]
	if !ok {
		return nil
	}
	return &a.Nodes[i]
}

// NodeByID 按稳定身份取节点，O(1)。不存在返回 nil。
func (a *AST) NodeByID(id NodeID) *Node {
	if a == nil {
		return nil
	}
	i, ok := a.byID[id]
	if !ok {
		return nil
	}
	return &a.Nodes[i]
}

// Parent 返回父节点，根或不存在返回 nil。
func (a *AST) Parent(id NodeID) *Node {
	n := a.NodeByID(id)
	if n == nil || n.Parent < 0 {
		return nil
	}
	return &a.Nodes[n.Parent]
}

// Children 返回直接子节点（按源码顺序）。不存在返回 nil。
func (a *AST) Children(id NodeID) []*Node {
	n := a.NodeByID(id)
	if n == nil {
		return nil
	}
	out := make([]*Node, 0, len(n.Children))
	for _, ci := range n.Children {
		out = append(out, &a.Nodes[ci])
	}
	return out
}

// Root 返回文件根节点。
func (a *AST) Root() *Node {
	if a == nil || len(a.Nodes) == 0 {
		return nil
	}
	return &a.Nodes[0]
}

// Size 返回节点数。
func (a *AST) Size() int {
	if a == nil {
		return 0
	}
	return len(a.Nodes)
}
