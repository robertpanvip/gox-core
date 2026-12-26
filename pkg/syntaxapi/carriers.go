package syntaxapi

// carriers.go — 从 pkg/syntax 迁入的对外数据载体。
//
// 这些类型在 gxcore/compiler/module 的生产路径里仅作数据消费（读字段/构造字面量/作 map key），
// 不依赖 token 流或 desugar/emit 管线。迁入中立包后，生产代码可零依赖 pkg/syntax。
// 算法侧（Bk*/BindingKind/String）随载体一并迁入，保持行为逐字一致。

// DefaultModule 是 GX 默认模块路径。
const DefaultModule = "github.com/robertpanvip/gox-core"

// CompletionDummy 是 LSP 点号补全的占位符前缀（typecheck.Complete 使用）。
const CompletionDummy = "GxCompleteX_"

// ImportOrigin 标记一条 import 的来源。
type ImportOrigin uint8

const (
	ImportGo ImportOrigin = iota
	ImportGX
)

// ImportInfo 是单条 import 的解析结果。
type ImportInfo struct {
	Pkg     string
	Path    string
	Origin  ImportOrigin
	Exports map[string]string
}

// BindingKind 是一个名字被声明的语义类别。
type BindingKind uint8

const (
	BkParam BindingKind = iota
	BkReceiver
	BkLocal
	BkVar
	BkConst
	BkFunc
	BkType
	BkField
	BkEnumMember
	BkSignal
	BkComputed
	BkImport
	BkRangeVar
	BkLabel
)

func (k BindingKind) String() string {
	switch k {
	case BkParam:
		return "param"
	case BkReceiver:
		return "receiver"
	case BkLocal:
		return "local"
	case BkVar:
		return "var"
	case BkConst:
		return "const"
	case BkFunc:
		return "func"
	case BkType:
		return "type"
	case BkField:
		return "field"
	case BkEnumMember:
		return "enum"
	case BkSignal:
		return "sig"
	case BkComputed:
		return "computed"
	case BkImport:
		return "import"
	case BkRangeVar:
		return "range"
	case BkLabel:
		return "label"
	}
	return "?"
}

// ScopeKind 区分作用域种类。
type ScopeKind uint8

const (
	SkGlobal ScopeKind = iota
	SkFunc
	SkBlock
	SkStruct
	SkFor
	SkIf
	SkSwitch
	SkSelect
)

// BindScope 是词法作用域树的一个节点。边界用 Pos.Offset 表示。
type BindScope struct {
	ID       int
	Kind     ScopeKind
	Parent   *BindScope
	Children []*BindScope
	From, To Pos
	Bindings map[string][]*Binding
}

// Binding 是一个声明的规范化表示。DeclPos 是它在原始源码中的稳定身份。
type Binding struct {
	ID          int
	Name        string
	Kind        BindingKind
	Type        string
	DeclPos     Pos
	Scope       *BindScope
	IsPub       bool
	PubName     string
	VisibleFrom Pos
	ImportPath  string
}

// FuncSigRaw 是函数/方法声明的原始文本签名。
type FuncSigRaw struct {
	Name       string
	ParamTypes []string
	ResultType string
	IsVoid     bool
}

// ContractSnapshot 是同包兄弟文件预扫描出的组件契约快照（只读）。
//
// Comps 的 key 语义（P0-B 起约定）：完整组件身份——
//   - 同包兄弟文件注入的快照：裸组件名（Card），本地同包组件按短名命中；
//   - 经 QualifyImportedSnapshot 转换的跨包依赖快照：`alias.组件名`（widgetsA.Card），
//     调用点按书写的限定名精确命中，不同包同名组件互不覆盖。
//
// Structs / SigFields / AllFields / Defaults 的 key 同理：同包为裸类型名，
// 跨包为 `alias.类型名`（widgetsA.CardProps）。
type ContractSnapshot struct {
	Comps     map[string]string
	Structs   map[string]*ContractStruct
	SigFields map[string]map[string]string
	AllFields map[string]map[string]string
	Defaults  map[string]map[string]ContractFieldDefault
	// PackageSigs 是同包兄弟文件的【包级 sig 变量】名清单。
	// Go 同包所有文件共享符号表，sig 降级为包级 var，理应跨文件可见并读调用化。
	// emit 的 isSigRef 在本文件 Bind 解析不到（Bind==nil，即该名字由兄弟文件声明）时
	// 查此清单补 ()；本文件有声明（含遮蔽的局部 var/param）时 Bind 优先，零回归。
	PackageSigs map[string]bool
	// NameCase 是同包兄弟文件【顶层声明】的书写名→产物名改名映射（p_ 前缀/大小写还原）。
	// 跨文件引用大写开头的 const/var/func（如 C_BG → p_C_BG）时，本文件看不到声明，
	// buildNameCase 收集不到，需从此表兜底。本文件声明优先（buildNameCase 先写入）。
	NameCase map[string]string
	// PackageVoidFuncs 是同包所有文件【无返回值顶层函数】的书写名清单。
	// JSX 插值里的箭头函数（onClick={() => setThreads(4)}）由 emit 期单独 parse 的
	// fragment 推断返回类型；fragment 的 inferEngine 看不到宿主/兄弟文件的函数声明，
	// 会把无返回值函数调用误推成有返回值（如把参数字面量 4 推成 int），生成非法的
	// `func() int {return setThreads(4)}`。据此清单把这类 lambda 校正为 void。
	PackageVoidFuncs map[string]bool
	// PubFields 是同包兄弟文件 struct 的 pub 字段名集合（struct 名 → 字段名 → true）。
	// 跨文件 JSX 组件契约输出字面量字段名时，只有 pub 字段需 upperFirst 到 Go 导出名，
	// 私有字段保持源码书写名（产物不导出）。
	PubFields map[string]map[string]bool
	// PrivateMembers 是同包所有文件【私有 struct 字段 + 私有方法】的书写名集合。
	// selector 右侧成员的 external 大小写还原须豁免包内私有符号：Go 真实拼写的
	// 私有成员引用（col.playerFrames / c.url）跨文件时本文件 privateFields 收集不到，
	// 会被误 upperFirst 成导出名导致产物编译失败。本文件声明优先（收集口径同
	// collectExternalPrivateFields：非 pub 字段名 + 非 pub 接收者方法名）。
	PrivateMembers map[string]bool
}

// ContractStruct 是一个具名 struct 的字段结构与声明顺序。
type ContractStruct struct {
	Name   string
	Fields map[string]string
	Order  []string
}

// ContractFieldDefault 是一个字段的默认值信息。
type ContractFieldDefault struct {
	Expr  string
	IsSig bool
}

// IsEmpty 报告契约快照是否为空（无任何组件签名）。
func (s *ContractSnapshot) IsEmpty() bool {
	return s == nil || len(s.Comps) == 0
}
