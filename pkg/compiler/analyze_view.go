// view.go —— 强类型视图层（AST 升级阶段0/1）
//
// 设计铁律（AST 只读 + 旁路生成，用户钦定方向）：
//  1. Parse 产出的 AST 从头到尾【不可变】：没有人改它的 Children/Tok/Text/指针。
//     Print(Parse(src)) == src 逐字节往返，且这个性质在代码生成之后依然成立。
//  2. 视图是 Children 的「命名指针别名」，不是第二棵树：每个视图字段都指向宿主节点
//     Children 里已存在的子节点。annotate() 在 Parse 时投影【一次】，此后永不重投影、
//     永不失效——因为树不变。
//  3. 代码生成在【旁路】进行：generate.go / emitter.go 只读 AST + 视图，另建输出
//     并产出 Go 文本，绝不修改输入树。旧 lower.go（原地改树的对拍管线）已删除，
//     全部走只读树旁路生成。
//
// 为什么要有这一层：当前的降级决策散落在 lower.go 的十几个函数里，靠叶子文本 +
// offset + 名字猜类型（见批次7 的判据收敛）。视图把「这个函数的名字节点是哪一个、
// 参数列表是哪一个、返回类型节点是哪一个」结构化地暴露出来，为「基于只读 AST 生成
// Go、AST 级检查、位置→类型查询」提供稳定挂载点。
package compiler

import (
	"strings"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// ---------------------------------------------------------------------------
// 位置透出（阶段1）
// ---------------------------------------------------------------------------

// Start 返回节点覆盖源码的起始位置。内部节点取首个非 trivia 叶的 Tok.Pos，
// 叶节点取自身 Tok.Pos。若整棵子树都是 trivia，退化为首个叶的 Tok.Pos。
func (n *Node) Start() syntaxapi.Pos {
	if n == nil {
		return syntaxapi.NoPos
	}
	if len(n.Children) == 0 {
		return n.Tok.Pos
	}
	for _, c := range n.Children {
		if c.Kind != NTrivia {
			return c.Start()
		}
	}
	return n.Children[0].Start()
}

// End 返回节点覆盖源码的结束位置（最后一个叶的 Tok.Pos）。trivia 也计入，
// 使 [Start,End] 覆盖节点原文的全部字节范围。
func (n *Node) End() syntaxapi.Pos {
	if n == nil {
		return syntaxapi.NoPos
	}
	if len(n.Children) == 0 {
		return n.Tok.Pos
	}
	return n.Children[len(n.Children)-1].End()
}

// File 沿 Parent 链找到所属 NFile 节点。
func (n *Node) File() *Node {
	for p := n; p != nil; p = p.Parent {
		if p.Kind == NFile {
			return p
		}
	}
	return nil
}

// Source 返回节点所属文件的源码文本（由 Parse 注入 NFile 视图的 Source 字段）。
func (n *Node) Source() string {
	f := n.File()
	if f == nil {
		return ""
	}
	if v, ok := f.View.(*FileView); ok {
		return v.Source
	}
	return ""
}

// ---------------------------------------------------------------------------
// 类型文本 helper（阶段2 的 TypeOf 前身：从类型节点取规范化文本）
// ---------------------------------------------------------------------------

// TypeText 返回类型节点的规范化源码文本（无空白、无 trivia），供位置→类型查询消费。
// 对叶子取 Tok.Text，对内部节点递归拼接非 trivia 叶。降级改过 TextOverride 的节点
// 取改写后的文本，因此 lower 后的 TypeText 反映的是生成 Go 的类型。
func TypeText(n *Node) string {
	if n == nil {
		return ""
	}
	if len(n.Children) == 0 {
		return n.Text()
	}
	var b strings.Builder
	walk(n, func(c *Node) bool {
		if c.Kind == NTrivia {
			return false
		}
		if len(c.Children) == 0 {
			b.WriteString(c.Text())
		}
		return true
	})
	return b.String()
}

// ---------------------------------------------------------------------------
// 强类型视图（均为 Children 的命名指针别名，只读）
// ---------------------------------------------------------------------------

// ParamView 是单个函数参数的结构化视图（Children 的命名指针别名）。
// Name/Type/Default 均指向参数括号 Children 里的节点；IsVariadic 标记 ...T。
type ParamView struct {
	Name       *Node
	Type       *Node
	Default    *Node
	IsVariadic bool
}

// TypeParamView 是单个泛型参数 [T any] 的结构化视图。
type TypeParamView struct {
	Name       *Node
	Constraint *Node
}

// FuncView 是 NFunc 的视图。Recv 为方法接收者括号（普通函数 nil）；Name 为函数名叶；
// TypeParams 为泛型参数节点；Params 为参数括号；Results 为结果列表（可空）；
// Body 为函数体块（可空，如接口方法/无体声明）。
// ParamsList/TypeParamsList 是进一步结构化的参数/泛型参数列表（阶段②）。
type FuncView struct {
	Name           *Node
	Recv           *Node
	TypeParams     *Node
	Params         *Node
	Results        *Node
	Body           *Node
	ParamsList     []ParamView
	TypeParamsList []TypeParamView

	// InferredReturn 是省略返回类型时由递归推断补出的返回类型。
	// 仅当节点 FuncNeedsReturnInfer 为 true 时有意义；与 View 其余字段一样是旁挂信息。
	InferredReturn TypeInfo
}

// VarView 是 NVar/NLet 的视图。Names 为声明名叶（var a, b int 多名字）；
// Type 为类型节点；Values 为初始化表达式节点（可多个）。
type VarView struct {
	Names  []*Node
	Type   *Node
	Values []*Node
}

// FieldView 是 NField 的视图。
// Name 为首个字段名（兼容既有单名字访问）；Names 为同行全部名字（A, B int → [A,B]）；
// Type 为类型子树；Tag 为末尾结构标签字符串叶（`json:"x"`）；IsEmbedded 标记嵌入字段
// （io.Reader / *Embedded / pkg.T，无独立字段名）。
type FieldView struct {
	Name       *Node
	Names      []*Node
	Type       *Node
	Tag        *Node
	Default    *Node // 顶层 `= expr` 的完整默认值子树（parseField 填入）
	IsEmbedded bool
}

// TypeView 是 NType 的视图。Kind 为 struct/interface/alias；Name 为类型名叶；
// TypeParams 为泛型参数；Fields/Methods 为成员节点；Underlying 为别名底层类型节点。
type TypeView struct {
	Name       *Node
	TypeParams *Node
	Fields     []*Node
	Methods    []*Node
	Underlying *Node
	Kind       string // struct / interface / alias / other
}

// LambdaView 是 NLambda 的视图。Params 为参数信息（保留语义字段，兼容现有 lower）；
// Body 为表达式子树；Block 为花括号语句块（表达式体时 nil）。
type LambdaView struct {
	Params []LambdaParamInfo
	Body   *Node
	Block  *Node
}

// CallView 是 NCall 的视图。Callee 为被调用表达式，Args 为实参括号内的表达式节点。
type CallView struct {
	Callee *Node
	Paren  *Node
	Args   []*Node
}

// ReturnView 是 NReturn 的视图。Values 按源码顺序持有每个返回值表达式节点；
// `return a, b` → [a, b]。逗号与 trivia 不作为表达式，但仍挂在 Children 中保 round-trip。
type ReturnView struct {
	Values []*Node
}

// BinaryView 是 NBinary 的视图。
type BinaryView struct {
	Left  *Node
	Op    *Node
	Right *Node
}

// AssignView 是 NAssign 的视图。
type AssignView struct {
	LHS []*Node
	Op  *Node
	RHS []*Node
}

// SelectorView 是 NSelector 的视图。
type SelectorView struct {
	Base  *Node
	Field *Node
}

// FileView 是 NFile 的视图。Source 保存 Parse 的原始源码，供位置查询/切片使用。
type FileView struct {
	Source string
}

// ---------------------------------------------------------------------------
// annotate 投影 pass（阶段0.2：Parse 后一次性投影，不改树）
// ---------------------------------------------------------------------------

// annotate 为整棵树的节点投影强类型视图，写入 Node.View。它只读取 Children 结构、
// 建立指向现有子节点的指针，不修改任何节点内容，因此天然满足 round-trip 无损。
func annotate(root *Node) {
	if root == nil {
		return
	}
	walk(root, func(n *Node) bool {
		n.View = projectView(n)
		return true
	})
}

// projectView 按节点 Kind 把 Children 投影成对应视图。判别基于 Kind 与子节点结构，
// 与 lower pass 使用的规则一致；判别不出时返回 nil（视图可缺省）。
func projectView(n *Node) any {
	switch n.Kind {
	case NFile:
		// Source 由 Parse 注入（annotate 前），这里保留已有 FileView。
		if v, ok := n.View.(*FileView); ok {
			return v
		}
		return &FileView{}
	case NFunc:
		return projectFunc(n)
	case NVar:
		return projectVar(n)
	case NField:
		return projectField(n)
	case NType:
		return projectType(n)
	case NLambda:
		return projectLambda(n)
	case NCall:
		return projectCall(n)
	case NReturn:
		return projectReturn(n)
	case NBinary:
		return projectBinary(n)
	case NAssign:
		return projectAssign(n)
	case NSelector:
		return projectSelector(n)
	}
	return nil
}

// significantChildren 返回非 trivia 子节点。
func significantChildren(n *Node) []*Node {
	var out []*Node
	for _, c := range n.Children {
		if c.Kind != NTrivia {
			out = append(out, c)
		}
	}
	return out
}

func projectFunc(n *Node) *FuncView {
	v := &FuncView{}
	for _, c := range n.Children {
		switch {
		case c.Kind == NIdent && v.Name == nil:
			v.Name = c
		case c.Kind == NParen && c.IsRecv:
			v.Recv = c
		case c.Kind == NTypeParams:
			v.TypeParams = c
		case c.Kind == NParen && !c.IsRecv && v.Params == nil && v.Recv != nil:
			// 方法的参数括号（recv 已出现）
			v.Params = c
		case c.Kind == NParen && !c.IsRecv && v.Params == nil && v.Name != nil && v.Recv == nil:
			// 普通函数的参数括号
			v.Params = c
		case c.Kind == NResultList:
			v.Results = c
		case c.Kind == NBlock:
			v.Body = c
		}
	}
	// 无 receiver 的方法参数（recv==nil 情形已由上面普通函数分支覆盖）。
	if v.Params == nil {
		for _, c := range n.Children {
			if c.Kind == NParen && !c.IsRecv {
				v.Params = c
				break
			}
		}
	}
	// 阶段②：进一步结构化参数与泛型参数。
	if v.Params != nil {
		v.ParamsList = projectParams(v.Params)
	}
	if v.TypeParams != nil {
		v.TypeParamsList = projectTypeParams(v.TypeParams)
	}
	return v
}

// projectParams 把参数括号按顶层逗号切成 ParamView 列表。
// 每段形如 `name Type [= Default]` 或 `name, name2 Type`（共享类型）。
// 共享类型场景（func f(a, b string|int)）逗号切段后 a 段无类型、b 段带类型；
// compiler 为每个名字都做守卫/类型判定，故把无类型段回填后面最近一段的类型
// （仍指向同一类型节点指针，不改树、不自造节点）。
func projectParams(paren *Node) []ParamView {
	var out []ParamView
	segs := splitTopParenSegs(paren)
	for _, seg := range segs {
		p := ParamView{}
		i := 0
		// 参数名（首个 NIdent）。
		if i < len(seg) && seg[i].Kind == NIdent {
			p.Name = seg[i]
			i++
		}
		// 剩余：类型节点 + 可选 '= Default'。
		for ; i < len(seg); i++ {
			c := seg[i]
			if c.Kind == NPunct && c.Text() == "=" {
				if i+1 < len(seg) {
					p.Default = seg[i+1]
				}
				break
			}
			if p.Type == nil && isTypeKind(c.Kind) {
				p.Type = c
			}
		}
		if p.Name != nil {
			out = append(out, p)
		}
	}
	// 共享类型回填：从后往前，无类型段继承右侧最近的非空类型。
	for i := len(out) - 2; i >= 0; i-- {
		if out[i].Type == nil {
			out[i].Type = out[i+1].Type
		}
	}
	return out
}

// projectTypeParams 把泛型参数 [T any, U comparable] 切成 TypeParamView 列表。
func projectTypeParams(tp *Node) []TypeParamView {
	var out []TypeParamView
	segs := splitTopParenSegs(tp)
	for _, seg := range segs {
		v := TypeParamView{}
		if len(seg) > 0 && seg[0].Kind == NIdent {
			v.Name = seg[0]
		}
		if len(seg) > 1 && isTypeKind(seg[1].Kind) {
			v.Constraint = seg[1]
		}
		if v.Name != nil {
			out = append(out, v)
		}
	}
	return out
}

// splitTopParenSegs 按顶层逗号把括号节点的显著子节点切段（不跨嵌套括号/方括号/花括号）。
// 容器自身的首尾 '(' ')' 不计入嵌套深度。
func splitTopParenSegs(paren *Node) [][]*Node {
	var sig []*Node
	for _, c := range paren.Children {
		if c.Kind != NTrivia {
			sig = append(sig, c)
		}
	}
	// 去掉容器自身的首尾括号（圆括号参数列表或方括号泛型列表）。
	if len(sig) > 0 && (sig[0].Text() == "(" || sig[0].Text() == "[") {
		sig = sig[1:]
	}
	if len(sig) > 0 && (sig[len(sig)-1].Text() == ")" || sig[len(sig)-1].Text() == "]") {
		sig = sig[:len(sig)-1]
	}
	var segs [][]*Node
	var cur []*Node
	depth := 0
	for _, c := range sig {
		t := c.Text()
		switch t {
		case "(", "[", "{":
			depth++
			cur = append(cur, c)
			continue
		case ")", "]", "}":
			if depth > 0 {
				depth--
			}
			cur = append(cur, c)
			continue
		case ",":
			if depth == 0 {
				segs = append(segs, cur)
				cur = nil
				continue
			}
		}
		cur = append(cur, c)
	}
	if len(cur) > 0 {
		segs = append(segs, cur)
	}
	return segs
}

func projectVar(n *Node) *VarView {
	v := &VarView{}
	sig := significantChildren(n)
	// 跳过前置关键字：var/sig/let，以及 pub 修饰符（pub sig / pub var / pub let）。
	// pub 也是 NKeyword，若只跳过一个，pub sig 会把 sig 当名字导致 Names 为空、
	// emitSigDecl fallback 成原样 emit（sig 残留、语法闸门失败）。
	i := 0
	for i < len(sig) && sig[i].Kind == NKeyword {
		i++
	}
	// 名字：关键字后的 NIdent。多名字用逗号分隔（var a, b int），
	// 逗号之后的下一个 NIdent 才是类型（var x int 的 int），不能一并当名字。
	if i < len(sig) && sig[i].Kind == NIdent {
		v.Names = append(v.Names, sig[i])
		i++
		for i+1 < len(sig) && sig[i].Kind == NPunct && sig[i].Text() == "," && sig[i+1].Kind == NIdent {
			v.Names = append(v.Names, sig[i+1])
			i += 2
		}
	}
	// 类型：名字后、'=' 前的类型节点。
	if i < len(sig) && sig[i].Kind != NPunct && sig[i].Text() != "=" {
		if isTypeKind(sig[i].Kind) {
			v.Type = sig[i]
			i++
		}
	}
	// 跳过 '=' 与 trivia，余下是初始化表达式。
	if i < len(sig) && sig[i].Text() == "=" {
		i++
	}
	for ; i < len(sig); i++ {
		if isExprKind(sig[i].Kind) || sig[i].Kind == NIdent {
			v.Values = append(v.Values, sig[i])
		}
	}
	return v
}

func projectField(n *Node) *FieldView {
	v := &FieldView{IsEmbedded: n.IsEmbedded}
	// 优先用 parseField 填入的结构化旁挂（多名字/嵌入/tag 场景），缺失时回退
	// 到旧的 significantChildren 探测（兼容手工构造的节点）。
	if mf := n.MemberNames; len(mf) > 0 {
		v.Names = mf
		v.Name = mf[0]
	}
	if n.MemberType != nil {
		v.Type = n.MemberType
	}
	if n.MemberTag != nil {
		v.Tag = n.MemberTag
	}
	if n.MemberDefault != nil {
		v.Default = n.MemberDefault
	}
	if v.Name != nil && v.Type != nil {
		return v
	}
	sig := significantChildren(n)
	// 跳过 pub/sig 关键字前缀。
	i := 0
	for i < len(sig) && sig[i].Kind == NKeyword {
		i++
	}
	// 字段名。
	if i < len(sig) && sig[i].Kind == NIdent {
		v.Name = sig[i]
		if len(v.Names) == 0 {
			v.Names = []*Node{sig[i]}
		}
		i++
	}
	// 字段类型。
	if i < len(sig) && isTypeKind(sig[i].Kind) {
		v.Type = sig[i]
	}
	return v
}

func projectType(n *Node) *TypeView {
	v := &TypeView{Kind: "other"}
	// 判别 struct/interface/alias 先于成员收集（body 节点按 kind 下钻）。
	// 首选 Parser 在 parseTypeDecl 按语法结构打下的 n.TypeKind——这是唯一可靠的
	// 分类来源，避免对整段源码做 strings.Contains 时把类型名 interfaceConfig /
	// structuralData 误判成 interface/struct（评审第 5 轮 P1-2）。
	if n.TypeKind != "" {
		v.Kind = n.TypeKind
	} else {
		// 兼容兜底：仅限未经 Parser 打标的手工构造 AST（如测试里直接 new 的树）。
		// 正常解析路径永远不会走到这里。判据收窄为「关键字开头的声明形态」，
		// 用子节点 token 而非全段子串，降低误判面。
		text := nodeFlatText(n)
		if strings.Contains(text, "interface") {
			v.Kind = "interface"
		} else if strings.Contains(text, "struct") {
			v.Kind = "struct"
		} else if strings.Contains(text, "=") {
			v.Kind = "alias"
		}
	}
	for _, c := range n.Children {
		switch c.Kind {
		case NIdent:
			if v.Name == nil {
				v.Name = c
			} else if v.Underlying == nil && v.Kind != "struct" && v.Kind != "interface" {
				// `type T BaseType` / `type T = BaseType`：名字之后的第一个类型标识符
				// 即底层类型（如 type ID int 的 int）。供 comparable 递归判定查底层声明。
				v.Underlying = c
			}
		case NSliceType, NPtrType, NCompositeType, NChanType, NArrayType,
			NFuncType, NStructType, NInterfaceType, NUnion, NSelector:
			// 复合底层类型（type IDs []int / type M map[K]V / type N pkg.T）。
			if v.Underlying == nil && v.Kind != "struct" && v.Kind != "interface" {
				v.Underlying = c
			}
		case NTypeParams:
			v.TypeParams = c
		case NField:
			v.Fields = append(v.Fields, c)
		case NMethod:
			v.Methods = append(v.Methods, c)
		case NBlock:
			// struct/interface body 是嵌套 NBlock，字段/方法是其子节点。
			for _, m := range c.Children {
				if m.Kind == NField {
					v.Fields = append(v.Fields, m)
				} else if m.Kind == NMethod {
					v.Methods = append(v.Methods, m)
				}
			}
		}
	}
	return v
}

func projectLambda(n *Node) *LambdaView {
	v := &LambdaView{Params: n.LambdaParams}
	for _, c := range n.Children {
		if c.Kind == NBlock {
			v.Block = c
		}
	}
	// 表达式体：' =>' 之后的第一个非 trivia、非标点子节点。
	if v.Block == nil {
		arrow := -1
		for i, c := range n.Children {
			if c.Kind == NPunct && c.Text() == "=>" {
				arrow = i
				break
			}
		}
		if arrow >= 0 {
			for _, c := range n.Children[arrow+1:] {
				if c.Kind != NTrivia && !(c.Kind == NPunct && (c.Text() == "(" || c.Text() == ")")) {
					v.Body = c
					break
				}
			}
		}
	}
	return v
}

func projectCall(n *Node) *CallView {
	v := &CallView{}
	for _, c := range n.Children {
		if c.Kind == NParen && v.Paren == nil {
			v.Paren = c
		} else if v.Paren == nil {
			v.Callee = c
		}
	}
	if v.Paren != nil {
		for _, c := range v.Paren.Children {
			if isExprKind(c.Kind) {
				v.Args = append(v.Args, c)
			}
		}
	}
	return v
}

// projectReturn 把 NReturn 的显著表达式子节点投影成返回值列表。
// 跳过关键字（return）、逗号标点与 trivia；这些叶仍在 Children 里供 printer 无损输出。
func projectReturn(n *Node) *ReturnView {
	v := &ReturnView{}
	for _, c := range n.Children {
		if c.Kind == NTrivia || c.Kind == NKeyword || c.Kind == NPunct {
			continue
		}
		v.Values = append(v.Values, c)
	}
	return v
}

func projectBinary(n *Node) *BinaryView {
	v := &BinaryView{}
	sig := significantChildren(n)
	if len(sig) >= 3 {
		v.Left, v.Op, v.Right = sig[0], sig[1], sig[2]
	} else if len(sig) == 1 {
		v.Left = sig[0]
	}
	return v
}

func projectAssign(n *Node) *AssignView {
	v := &AssignView{}
	sig := significantChildren(n)
	// 找赋值运算符位置。parseExprStmt 把运算符建成 NAssign kind（不是 NPunct），
	// 两种都要认，否则 AssignView 全空（AST 完备性 bug）。
	opIdx := -1
	for i, c := range sig {
		if (c.Kind == NPunct || c.Kind == NAssign) && isAssignOp(c.Text()) {
			opIdx = i
			break
		}
	}
	if opIdx < 0 {
		return v
	}
	v.Op = sig[opIdx]
	v.LHS, v.RHS = sig[:opIdx], sig[opIdx+1:]
	return v
}

func projectSelector(n *Node) *SelectorView {
	v := &SelectorView{}
	sig := significantChildren(n)
	if len(sig) >= 2 {
		v.Base = sig[0]
		v.Field = sig[len(sig)-1]
	}
	return v
}

// isTypeKind 判断节点是否属于类型节点（用于投影 Type 字段）。
func isTypeKind(k NodeKind) bool {
	switch k {
	case NIdent, NSliceType, NPtrType, NCompositeType, NUnion, NTypeParams, NSelector,
		NArrayType, NChanType, NFuncType, NStructType, NInterfaceType:
		// NSelector 承载包限定类型（http.Client）与泛型实例化（Signal[int]），
		// parser 的 parseTypeAtom 把它们建成 selector 容器。
		// NArrayType/NChanType/NFuncType 是 AST 完备性补全新增的类型节点，
		// 必须纳入类型判据，否则 VarView.Type/TypeOf 会把它们当散叶漏掉。
		return true
	}
	return false
}

// isExprKind 判断节点是否属于表达式节点（用于投影 Args/Values 字段）。
func isExprKind(k NodeKind) bool {
	switch k {
	case NIdent, NLit, NBinary, NCall, NSelector, NParen, NCompositeLit, NLambda,
		NFuncLit: // Go 风格 func(...) {...} 字面量也是合法实参/右值（如 nums.filter(func(s string) bool {...})）
		return true
	}
	return false
}

// nodeFlatText 拼接节点子树的原文 token 文本（从 lower.go 迁入的公共工具）。
// 只读遍历，不改树；叶子取原始 Tok.Text，递归拼出整棵子树的源码文本。
func nodeFlatText(n *Node) string {
	if n == nil {
		return ""
	}
	if len(n.Children) == 0 {
		return n.Text()
	}
	var b strings.Builder
	for _, c := range n.Children {
		b.WriteString(nodeFlatText(c))
	}
	return b.String()
}
