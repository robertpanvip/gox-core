package syntaxapi

// jsxast.go —— 统一的 JSX 语法树（唯一语法解析权威）。
//
// 本文件定义纯语法层的公共 AST 与 ParseJSX 入口。它只负责把 JSX 原文解析成
// 统一的语法结构，保留原始文本、源码位置与自闭合形态；**不**做语义转换：
//   - 不聚合 if/else-if/else 属性指令（保留原始属性形态）；
//   - 不做文本 NormalizeText（保留原始文本，含空白/换行）；
//   - 不查元素契约 / 属性类型 / 诊断（这些是 compiler 投影层职责）。
//
// 依赖方向：本文件只依赖 syntaxapi 内部词法/解析，绝不依赖 compiler 或
// runtime/scene。compiler 复用本 AST 后自行做语义投影；格式化器复用本 AST
// 后自行做排版。这样两边共享"同一套 JSX 语法规则"，但互不耦合语义。
//
// 解析内核复用 format.go 的 jsxParser（与词法层 scanJSX 同源），设
// noFoldAttrCond=true 以保留原始指令形态。

// JSXAttrKind 属性形态：布尔 / 字符串字面量 / {expr} 表达式。
type JSXAttrKind int

const (
	JSXAttrBool JSXAttrKind = iota
	JSXAttrString
	JSXAttrExpr
)

// JSXChildKind 子节点形态：文本 / {expr} / 子元素 / 条件块。
type JSXChildKind int

const (
	JSXChildText JSXChildKind = iota
	JSXChildExpr
	JSXChildElement
	JSXChildCond
)

// JSXAttr 是一个 JSX 属性。Value 对 String 是含引号原文、对 Expr 是 {} 内源码。
type JSXAttr struct {
	Name     string
	Value    string
	Kind     JSXAttrKind
	Optional bool // name?={expr}：值为空/nil 时不写入
	Pos      Pos
}

// JSXCondBranch 是条件分支的一支：Test 为空表示 else 兜底。
type JSXCondBranch struct {
	Test     string
	Children []JSXChild
	Pos      Pos
}

// JSXCond 描述 if / else-if / else 条件块（块语法，非属性指令）。
type JSXCond struct {
	Branches []JSXCondBranch
	Pos      Pos
}

// JSXChild 是一个 JSX 子节点。Text 对 Text/Expr 是原文，Node 对 Element 是子元素，
// Cond 仅对 JSXChildCond 有效。
type JSXChild struct {
	Kind JSXChildKind
	Text string
	Node *JSXNode
	Cond *JSXCond
	Pos  Pos
}

// JSXNode 是一个 JSX 元素（首标签 + 属性 + 子节点）。
// Component 表示大写开头或含 '.' 的复合组件名；SelfClose 表示 '/>' 自闭合。
type JSXNode struct {
	Name      string
	Attrs     []JSXAttr
	Children  []JSXChild
	Component bool
	SelfClose bool
	Pos       Pos
}

// ParseJSX 解析一段 JSX 原文为统一语法树。raw 应是词法层产出的单个 JSX token
// 原文（以 '<' 开头）；base 用于位置锚点（NoPos 表示不追踪）。
// 失败（空 / 非 '<' 开头 / 孤立闭合残片）返回 nil。
//
// 注意：本函数保留原始语法结构——不 fold 条件指令、不规范化文本。语义投影由
// 消费方（compiler）在自己的阶段完成。
func ParseJSX(raw string, base Pos) *JSXNode {
	if raw == "" || raw[0] != '<' {
		return nil
	}
	if len(raw) >= 2 && raw[1] == '/' && (len(raw) < 3 || raw[2] != '>') {
		return nil
	}
	p := newJSXParser(raw, base)
	p.noFoldAttrCond = true // 保留 if/else-if/else 原始属性形态
	n := p.parseElement()
	if n == nil {
		return nil
	}
	return exportJSXNode(n)
}

// ---- 内部私有结构 → 导出统一 AST 的转换 ----

func exportJSXAttrs(in []jsxAttr) []JSXAttr {
	if in == nil {
		return nil
	}
	out := make([]JSXAttr, len(in))
	for i, a := range in {
		out[i] = JSXAttr{Name: a.name, Value: a.value, Kind: JSXAttrKind(a.kind), Optional: a.optional, Pos: a.pos}
	}
	return out
}

func exportJSXConds(in *jsxCond) *JSXCond {
	if in == nil {
		return nil
	}
	out := &JSXCond{Pos: in.pos}
	out.Branches = make([]JSXCondBranch, len(in.branches))
	for i, br := range in.branches {
		out.Branches[i] = JSXCondBranch{
			Test:     br.test,
			Children: exportJSXChildren(br.children),
			Pos:      br.pos,
		}
	}
	return out
}

func exportJSXChildren(in []jsxChild) []JSXChild {
	if in == nil {
		return nil
	}
	out := make([]JSXChild, len(in))
	for i, c := range in {
		out[i] = JSXChild{
			Kind: JSXChildKind(c.kind),
			Text: c.text,
			Node: exportJSXNode(c.node),
			Cond: exportJSXConds(c.cond),
			Pos:  c.pos,
		}
	}
	return out
}

func exportJSXNode(n *jsxNode) *JSXNode {
	if n == nil {
		return nil
	}
	return &JSXNode{
		Name:      n.name,
		Attrs:     exportJSXAttrs(n.attrs),
		Children:  exportJSXChildren(n.children),
		Component: n.component,
		SelfClose: n.selfClose,
		Pos:       n.pos,
	}
}
