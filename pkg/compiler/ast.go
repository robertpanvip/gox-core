// Package compiler 是 GX 唯一的前端：源码 → 语法树 → 语义解析 → 降级变换 →
// 从树打印 Go。历史上它曾与旧 token-transform 管线平行存在做架构验证，如今
// AST 管线已是唯一实现，CLI / module / LSP / gxcore 全部消费本包。
//
// 核心形态：
//   - 真正的树。每个语法节点持有 [From,To) token 区间与父子指针，叶节点
//     直接挂 trivia（空白/换行/注释）。降级是在树上做的一次性变换，sourcemap
//     天然从节点产出，不依赖 token 下标漂移。
//   - Parse/ParseContext 建树时一次完成强类型视图投影（View）、名字解析
//     （Node.Bind）与类型推断（InferredType）；AstAnalysis / Emitter / Diagnose
//     共享同一棵树与同一个 Resolver（见 frontend_context.go）。
//
// 设计原则：
//  1. 节点持有区间与父子关系 → 无 token 下标漂移与遮蔽补丁。
//  2. trivia 挂在叶节点 → printer 无损还原格式（Print(Parse(src))==src）。
//  3. 降级决策读节点语义，不反复扫 token → 消除「识别 N 遍」重复代码。
//
// 当前阶段：parser + printer 已能无损 round-trip；降级 passes 逐步补齐，每个 pass
// 用对拍测试（新管线 vs syntax.Compile）保证字节等价。
package compiler

import (
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// NodeKind 是语法节点类别。
type NodeKind int

const (
	NFile          NodeKind = iota // 文件根
	NPackage                       // package 子句
	NImport                        // import 声明
	NVar                           // var / sig 声明
	NFunc                          // func 声明
	NType                          // type 声明（type T struct { ... } / interface { ... }）
	NField                         // struct 字段声明
	NMethod                        // interface 方法声明（[pub] Name(params) results）
	NBlock                         // { ... }
	NReturn                        // return 语句
	NAssign                        // 赋值语句
	NExprStmt                      // 表达式语句
	NIf                            // if 语句（条件 + then 块 + else/else-if 链）
	NFor                           // for 语句（header + body 块）
	NForHeader                     // for 头部（init/cond/post 或 range，token 透传）
	NResultList                    // 函数结果列表 (T, error) / 单结果
	NTypeParams                    // 泛型参数列表 [T any, U comparable]（无损透传）
	NQuestion                      // 错误传播后缀 f()?（语句级 desugar 锚点）
	NTypeGuard                     // if 条件中的 is 守卫（x is T），语义节点
	NDestructure                   // 对象解构 { a, b } := rhs / var { a, b } = rhs（语句级 desugar 锚点）
	NEnum                          // enum 声明（enum name { members }）
	NEnumMember                    // enum 成员（name 或 name = value）
	NSliceType                     // 切片类型 []T（含 [] 两叶 + 元素类型子树）
	NPtrType                       // 指针类型 *T（含 * 叶 + 元素类型子树）
	NCompositeType                 // 复合类型 map[K]V（含 map/[K]/值类型 叶子）
	NCompositeLit                  // 复合字面量 []T{...} / T{...}（类型 + 花括号元素）
	NLambda                        // 箭头 lambda：params => body（降级为 func 字面量）
	NIdent                         // 标识符叶
	NLit                           // 字面量叶（数字/字符串/rune/模板）
	NBinary                        // 二元表达式
	NCall                          // 调用表达式
	NSelector                      // 选择器 a.b
	NParen                         // 括号表达式
	NUnion                         // 联合类型 A|B
	NTrivia                        // 空白/换行/注释叶
	NPunct                         // 标点叶（{ } ( ) , ; 等）
	NKeyword                       // 关键字叶

	// --- Go 原生语法节点族（AST 完备性：每种语法都有对应 Node）---
	// 设计原则：这些是"薄包装"语义节点，内部叶子沿用原 token，顺序与 From 不变，
	// 因此 Print 无损、按叶子序列工作的 lower pass 仍可识别（见 coverage_test.go）。
	NSwitch        // switch 语句（含 switch x.(type) 类型开关，IsTypeSwitch 标记）
	NCase          // case/default 子句（IsDefault 标记区分 default）
	NSelect        // select 语句
	NDefer         // defer 语句
	NGo            // go 语句
	NLabel         // 标签语句 `L:`
	NBranch        // break/continue/goto/fallthrough（Name 存关键字，子叶含可选 label）
	NConst         // const 声明
	NEmptyStmt     // 空语句 `;`
	NUnary         // 一元运算 - ! + & * <-（Op 存运算符叶）
	NIndex         // 索引 xs[i]
	NSliceExpr     // 切片 xs[lo:hi] / xs[:hi] / xs[lo:]
	NTypeAssert    // 类型断言 x.(T)
	NFuncLit       // 函数字面量 func(params) results { body }
	NArrayType     // 数组类型 [N]T（区别于 NSliceType 的 []T）
	NChanType      // 通道类型 chan T / <-chan T / chan<- T
	NFuncType      // 函数类型 func(params) results（作为参数/变量/字段类型）
	NStructType    // 匿名 struct 类型 struct{ fields }（变量/字段/复合字面量前缀）
	NInterfaceType // 匿名 interface 类型 interface{ methods }（变量/字段）
	NJsx           // JSX 元素（当前单 token 薄包装，后续可细化为子树）

	// NIncDec 后缀自增/自减 i++ / i--（Name 存 "++"/"--"，Children=[操作数, ++/-- 叶]）。
	// 普通语句与 ForPost 统一走此节点；emit 直接消费，不扫描相邻散叶（AST 第六轮）。
	NIncDec
)

func (k NodeKind) String() string {
	switch k {
	case NFile:
		return "file"
	case NPackage:
		return "package"
	case NImport:
		return "import"
	case NVar:
		return "var"
	case NFunc:
		return "func"
	case NType:
		return "type"
	case NField:
		return "field"
	case NMethod:
		return "method"
	case NBlock:
		return "block"
	case NReturn:
		return "return"
	case NAssign:
		return "assign"
	case NExprStmt:
		return "exprstmt"
	case NIf:
		return "if"
	case NFor:
		return "for"
	case NForHeader:
		return "forheader"
	case NResultList:
		return "resultlist"
	case NTypeParams:
		return "typeparams"
	case NQuestion:
		return "question"
	case NTypeGuard:
		return "typeguard"
	case NDestructure:
		return "destructure"
	case NEnum:
		return "enum"
	case NEnumMember:
		return "enummember"
	case NSliceType:
		return "slicetype"
	case NPtrType:
		return "ptrtype"
	case NCompositeType:
		return "compositetype"
	case NCompositeLit:
		return "compositelit"
	case NLambda:
		return "lambda"
	case NIdent:
		return "ident"
	case NLit:
		return "lit"
	case NBinary:
		return "binary"
	case NCall:
		return "call"
	case NSelector:
		return "selector"
	case NParen:
		return "paren"
	case NUnion:
		return "union"
	case NTrivia:
		return "trivia"
	case NPunct:
		return "punct"
	case NKeyword:
		return "keyword"
	case NSwitch:
		return "switch"
	case NCase:
		return "case"
	case NSelect:
		return "select"
	case NDefer:
		return "defer"
	case NGo:
		return "go"
	case NLabel:
		return "label"
	case NBranch:
		return "branch"
	case NConst:
		return "const"
	case NEmptyStmt:
		return "emptystmt"
	case NUnary:
		return "unary"
	case NIndex:
		return "index"
	case NSliceExpr:
		return "sliceexpr"
	case NTypeAssert:
		return "typeassert"
	case NFuncLit:
		return "funclit"
	case NArrayType:
		return "arraytype"
	case NChanType:
		return "chantype"
	case NFuncType:
		return "functype"
	case NStructType:
		return "structtype"
	case NInterfaceType:
		return "interfacetype"
	case NJsx:
		return "jsx"
	case NIncDec:
		return "incdec"
	}
	return "?"
}

// Node 是语法树节点。内部节点有 Children、区间 [From,To)；叶节点有 Tok。
// 降级 passes 通过改写 Text/TextOverride 或替换 Children 工作，不改原始 Tok。
type Node struct {
	Kind NodeKind

	// Tok 是叶节点对应的原始 token（内部节点为零值）。
	Tok syntaxapi.Token

	// TextOverride 非 nil 时 printer 用它替代 Tok.Text（降级改写用）。
	TextOverride *string

	// Dropped 标记该节点在打印时跳过（如 pub 关键字被消除）。
	Dropped bool

	// Children 是有序子节点；打印时按序输出，天然保留源码顺序与 trivia。
	Children []*Node

	// Parent 指向父节点，便于降级时就近定位上下文。
	Parent *Node

	// From/To 是原始 token 下标区间 [From,To)，指代该节点覆盖的源码范围。
	// 叶节点 From==Idx、To==Idx+1。区间用于降级时的邻位插入与 sourcemap。
	From, To int

	// 语义标注（降级 passes 填充，printer 消费）：
	//   Name   —— 声明/引用的标识符名
	//   IsSig  —— sig 声明（NVar）
	//   IsLet  —— let 声明（NVar），降级为短声明 / var
	//   IsPub  —— pub 声明（NFunc/NVar）
	//   IsUnion—— 含 A|B 的类型（NUnion）
	Name    string
	IsSig   bool
	IsLet   bool
	IsPub   bool
	IsUnion bool

	// TypeKind 是 NType 节点在 Parser 阶段按语法结构打下的类型类别标记：
	// "struct" / "interface" / "alias" / "other"。供 projectType 结构化判定
	// TypeView.Kind，取代对整段源码做 strings.Contains("struct"/"interface")
	// 的误判（类型名如 interfaceConfig 会被旧逻辑错认成接口）。空串表示节点
	// 未经 Parser 打标（手工构造的 AST），此时 projectType 回退旧启发式。
	TypeKind string

	// CallConverted 标记标识符已被 sig 读调用化（name → name()），避免二次包裹。
	// 用独立布尔字段而非复用 Name，防止干扰 pub/sig 按名字判定。
	CallConverted bool

	// Issues 是建树期就地捕获的形态诊断候选（只读旁挂，不进打印/生成）。
	// 目前供 NReturn 的 jsx-multi-root / jsx-return-if 使用；坐标取节点 Tok。
	Issues []DiagSeed

	// HasQuestion / QMarkFrom 标记语句带错误传播后缀 `?`（f(args)?）。
	// QMarkFrom 是 `?` 的原始 token 下标，用于生成与编译器一致的 __gx_err_N 变量名。
	HasQuestion bool
	QMarkFrom   int

	// is 守卫语义（NTypeGuard 节点填充）。Recv 复用 Name 字段。
	//   RecvToks  —— 被守卫者原始 token 文本序列（单标识符或 selector 链 b.val）
	//   GuardType —— 目标类型文本（如 int / string）
	//   GuardNegated —— 是否 !(x is T) 取反守卫
	//   GuardLead —— 守卫之前的 && 前置条件文本（空表示守卫在首位）
	//   GuardTail —— 守卫之后的 && 尾部条件文本（空表示简单守卫）
	RecvToks     []string
	GuardType    string
	GuardNegated bool
	GuardLead    string
	GuardTail    string
	// GuardPosLine/GuardPosCol 是 if 关键字 token 的行列（与 syntax.Guard.Pos
	// 一致），用于生成变量名后缀 __gx_v_<line>_<col> / __gx_ok_<line>_<col>。
	GuardPosLine int
	GuardPosCol  int

	// destructure 语义（NDestructure 节点填充）。
	//   DsNames  —— 解构字段名列表（{ name, age } → ["name","age"]）
	//   DsUseVar —— 是否 var 形态（var { a } = rhs）
	//   DsRhsFrom —— 右值首个 token 的原始下标（用于 __gx_ds_N_M 变量名）
	DsNames   []string
	DsUseVar  bool
	DsRhsFrom int

	// enum 语义（NEnum 节点填充）。
	//   EnumUnderlying —— 底层类型 int / string（默认 int）
	//   EnumMembers —— 成员名与显式值（value 空表示省略/用 iota）
	EnumUnderlying string
	EnumMembers    []EnumMemberInfo

	// lambda 语义（NLambda 节点填充）。
	//   LambdaParams  —— 参数列表（名 + 显式类型文本，类型空表示需推断）
	//   LambdaResult  —— 推断出的返回类型（lower 阶段填，空=void）
	//   LambdaBlock   —— body 是否为花括号语句块（=> { stmts }，无 return）
	//   LambdaBody    —— body 原始源码文本（推断用）
	LambdaParams []LambdaParamInfo
	LambdaResult string
	LambdaBlock  bool
	LambdaBody   string
	// LambdaParamTypes 是推断出的参数类型，与 LambdaParams 按位对应。
	// LambdaParams[i].TypeText 始终保留源码原始显式类型（空=未标注），推断结果单独放这里，
	// 以区分「源码事实」与「推断结论」（见 infer_lambda.go）。
	LambdaParamTypes []string
	// LambdaParamTypeInfos / LambdaResultType 是推断结果的结构化形态（旁挂只读，不进打印），
	// 与上面的字符串字段按位对应。下游（funcValueType）优先读它们，免去 String()→TypeOfText
	// 往返；零值（Unknown）表示尚未推断，消费方回退到字符串路径，兼容手工构造的树。
	LambdaParamTypeInfos []TypeInfo
	LambdaResultType     TypeInfo
	// LambdaBodyExpr 是 body 的结构化表达式子树（已纳入 NLambda.Children，与字段
	// 指向同一节点；复用同批 token 故 Print 无损）。由 parseLambdaTail/parseParenLambda
	// 从 body token 区间复用 parseExpr 建出，供类型推断与 emit 精确取用；block body 时为 nil。
	LambdaBodyExpr *Node

	// LambdaBodyBlock 是 block body `=> { ... }` 的结构化语句块子树（已纳入
	// NLambda.Children，与字段指向同一节点；复用同批 token 故 Print 无损）。由
	// parseLambdaTail/parseParenLambda 在 body token 区间复用 parseBlock 建出。
	// resolver 沿主树 collect 统一建作用域（body 以 adopted=true 与参数同层），
	// emit 用这棵结构化子树，使 sig 复合赋值、external、嵌套箭头等横切自动生效。
	LambdaBodyBlock *Node

	// JsxInfo 是 NJsx 单 token 的结构化旁挂（元素/属性/子节点），由 parseJsxTree 从
	// JSX 原文解析得到；不进 Children，故 Print(Parse(src)) 无损。emit 据此生成 scene opcode。
	// 建树期按 tag 名直接构造具体节点类型（*DivNode / *PathNode …，携带编译期强类型 Props）。
	JsxInfo JsxNodeI

	// 【AST P1-3】NForHeader 的结构化子句：Init / Cond / Post 指向 Children 中的
	// 子树（同一对象别名，非第二棵树），IsRange 标记 range 形式。散叶 Children 仍
	// 保留原文供无损打印；Resolver 从这些子树读取语义（如 collectForInit 的 LHS）。
	// 手工构造的树这些字段可为 nil，消费方回退旧散叶扫描口径。
	ForInit *Node
	ForCond *Node
	ForPost *Node
	IsRange bool

	// FuncNeedsReturnInfer 标记函数声明省略了返回类型（NFunc）——lower 阶段从 return 语句推断补全。
	FuncNeedsReturnInfer bool

	// IsRecv 标记 NFunc 下的 receiver 括号节点（func (p T) m(){}），
	// 与参数括号区分：返回类型推断/参数收集应跳过 receiver 括号。
	IsRecv bool

	// Gen 标记该节点由代码生成阶段注入（非源码原有），如旁路生成时补入的
	// import / 换行 trivia。打印/遍历时据此区分原始叶与注入叶。
	Gen bool

	// IsTypeSwitch 标记 NSwitch 是否为类型开关 `switch x.(type)`。
	// IsDefault 标记 NCase 是否为 default 子句（否则为 case）。
	IsTypeSwitch bool
	IsDefault    bool

	// View 是强类型视图挂载点（阶段0）。Parse 时由 annotate() 投影【一次】填入，
	// 持有指向 Children 中对应子节点的指针——视图是 Children 的「命名指针别名」，
	// 不是第二棵树，不参与打印（printer 只读 Children）。AST 只读，故视图一次投影
	// 后不再重投影、不失效。具体类型按 Kind 区分（NFunc→*FuncView 等），见 analyze_view.go。
	View any

	// Bind 是名字解析挂载点（语义地基）。Parse 时由 resolve() 填入，指向该标识符
	// 【按词法作用域】解析到的声明实体 Binding——声明名叶指向自身，引用叶指向最近的
	// 同名声明。它让「遍历到节点就知道它是什么」有事实依据，而非按名字全局猜测：
	// sig 变量被局部参数/变量遮蔽时，引用叶 Bind 指向遮蔽声明，IsSig 为 false。
	// 与 View 一样是只读旁挂，不参与打印；见 scope.go。
	Bind *Binding

	// feCtx 是本树的前端上下文旁挂（仅根节点持有）：ParseContext 建树解析一次后
	// 把 FrontendContext（含唯一 Resolver）挂到 NFile 根上，AstAnalysis / Emitter /
	// Diagnose 等消费者经 CtxOf 取同一实例，避免各自重复 Resolve。见 frontend_context.go。
	feCtx *FrontendContext

	// InferredType / HasInferredType 是建树阶段递归类型推断的回填结果。
	// HasInferredType 区分「零值」与「已推断」；与 View/Bind 一样是旁挂只读信息，
	// 不参与打印、不改 Children/Tok，故 Print(Parse(src))==src 仍成立。
	// 见 infer.go。
	InferredType    TypeInfo
	HasInferredType bool

	// NField 的结构化旁挂（parseField 填入，projectField/字段表消费）：
	//   MemberNames   —— 同行全部声明名叶（A, B int → [A,B]）
	//   MemberType    —— 类型子树；MemberTag —— 末尾结构标签字符串叶
	//   MemberDefault —— 顶层 `= expr` 的完整默认值表达式子树（如 `1 + 2`
	//                   建成 NBinary 而非散叶），供字段默认值收集直接取文本/drop
	//   IsEmbedded    —— 嵌入字段（io.Reader / *T / pkg.T，无独立字段名）
	// 与 View/Bind 一样只读旁挂，不参与打印。
	MemberNames   []*Node
	MemberType    *Node
	MemberTag     *Node
	MemberDefault *Node
	IsEmbedded    bool
}

// LambdaParamInfo 是 lambda 参数的语义（名 + 显式类型源码文本，空表示需推断）。
type LambdaParamInfo struct {
	Name     string
	TypeText string
}

// EnumMemberInfo 是 enum 成员的语义（名 + 显式值源码文本）。
type EnumMemberInfo struct {
	Name  string
	Value string
}

// Text 返回节点的输出文本（叶节点）。
func (n *Node) Text() string {
	if n.TextOverride != nil {
		return *n.TextOverride
	}
	return n.Tok.Text
}

// Add 追加子节点并设置父指针与区间。
func (n *Node) Add(c *Node) {
	if c == nil {
		return
	}
	c.Parent = n
	n.Children = append(n.Children, c)
	if len(n.Children) == 1 {
		n.From = c.From
	}
	n.To = c.To
}

// Leaf 构造叶节点。标识符叶自动带 Name，便于降级阶段按名字判定（sig/pub 引用）。
func Leaf(k NodeKind, tok syntaxapi.Token, idx int) *Node {
	n := &Node{Kind: k, Tok: tok, From: idx, To: idx + 1}
	if k == NIdent {
		n.Name = tok.Text
	}
	return n
}

// newText 返回指向 s 副本的指针，供 TextOverride 使用。
func newText(s string) *string { return &s }

// walk 前序遍历整棵树，回调 fn；fn 返回 false 时跳过子树。
func walk(n *Node, fn func(*Node) bool) {
	if n == nil || !fn(n) {
		return
	}
	for _, c := range n.Children {
		walk(c, fn)
	}
}

// --- token 构造 helper（供降级时生成子树）---

func tokIdent(s string, off int) syntaxapi.Token {
	return syntaxapi.Token{Kind: syntaxapi.Ident, Text: s, Pos: syntaxapi.Pos{Offset: off, Line: 1, Col: off + 1}}
}
func tokOp(s string, off int) syntaxapi.Token {
	return syntaxapi.Token{Kind: syntaxapi.Operator, Text: s, Pos: syntaxapi.Pos{Offset: off, Line: 1, Col: off + 1}}
}
func tokSpace(s string, off int) syntaxapi.Token {
	return syntaxapi.Token{Kind: syntaxapi.Space, Text: s, Pos: syntaxapi.Pos{Offset: off, Line: 1, Col: off + 1}}
}
func tokString(s string, off int) syntaxapi.Token {
	return syntaxapi.Token{Kind: syntaxapi.String, Text: s, Pos: syntaxapi.Pos{Offset: off, Line: 1, Col: off + 1}}
}
func tokNumber(s string, off int) syntaxapi.Token {
	return syntaxapi.Token{Kind: syntaxapi.Number, Text: s, Pos: syntaxapi.Pos{Offset: off, Line: 1, Col: off + 1}}
}
func tokNewline(off int) syntaxapi.Token {
	return syntaxapi.Token{Kind: syntaxapi.Newline, Text: "\n", Pos: syntaxapi.Pos{Offset: off, Line: 1, Col: off + 1}}
}
