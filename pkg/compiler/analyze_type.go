// typeinfo.go —— 统一类型表达式视图（AST 升级阶段2，优先级① NType 族统一）
//
// 现状：类型以三种形态混存——部分子树（NUnion/NSliceType/NPtrType/NCompositeType）、
// 部分区间透传（NTypeParams/NResultList）、部分纯文本（GuardType/TypeText/
// EnumUnderlying/LambdaParamInfo.TypeText）。这导致「判不出类型就按名字猜」的长尾。
//
// 本文件在【视图层】提供一套统一类型描述 TypeInfo：任何承载类型的节点/文本字段，
// 都能经 TypeOf 投影成结构化的 TypeInfo（Kind + Name + Pkg + Elem + Args + Members）。
// 它只读现有 Children/Tok/文本字段，不改树、不破坏 round-trip 或对拍；同时是阶段5
// TypeEnv「位置→类型查询」的基石——上层不再直接读字符串，而是读 TypeInfo。
package compiler

import (
	"strings"

	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// TypeKind 是规范化类型类别。
type TypeKind int

const (
	TUnknown   TypeKind = iota // 无法判别 / 未标注
	TNamed                     // int / Point / http.Client（Pkg 可选）
	TGeneric                   // Signal[int] / Box[T]
	TPointer                   // *T
	TSlice                     // []T
	TArray                     // [N]T（定长数组，区别于 TSlice）
	TMap                       // map[K]V
	TUnion                     // A | B
	TFunc                      // func(int) string
	TChan                      // chan T / <-chan T / chan<- T
	TStruct                    // struct { ... }
	TInterface                 // interface { ... }
	TInferred                  // 省略类型，待 TypeEnv 回填
)

func (k TypeKind) String() string {
	switch k {
	case TNamed:
		return "named"
	case TGeneric:
		return "generic"
	case TPointer:
		return "pointer"
	case TSlice:
		return "slice"
	case TArray:
		return "array"
	case TMap:
		return "map"
	case TUnion:
		return "union"
	case TFunc:
		return "func"
	case TChan:
		return "chan"
	case TStruct:
		return "struct"
	case TInterface:
		return "interface"
	case TInferred:
		return "inferred"
	}
	return "unknown"
}

// StructField 是匿名 struct 的一个结构化字段：字段名 + 字段类型。
// 仅由 inferAnonStructType 填充到 TypeInfo.Fields，供 emit 逐字段降级 pub 类型名，
// 取代对 `struct{ name T; ... }` 文本做 strings.Split("; ") 的脆弱做法（嵌套
// struct 的字段内分隔符会被误当作外层分隔符）。
type StructField struct {
	Name string
	Type TypeInfo
}

// TypeInfo 是类型的统一结构化描述。所有字段只读，由 TypeOf 投影产生。
type TypeInfo struct {
	Kind     TypeKind
	Pkg      string        // 限定包名（http.Client 的 http），无则空
	Name     string        // 类型名（int / Client / Signal），结构化类型无名字则空
	Elem     []TypeInfo    // 元素/成员类型：切片元素、指针目标、泛型实参、union 成员、map[K,V]
	Fields   []StructField // 仅 TStruct（匿名对象字面量反推）：结构化字段（名+类型）
	Text     string        // 规范化原文（去 trivia），供文本消费方过渡使用
	Unknown  bool          // true 表示判不出（TypeEnv 保守处理）
	Inferred bool          // true 表示类型由初值推断（var count = 0 → int），非显式书写
	Signal   bool          // true 表示这是响应式信号类型（sig 声明 → Signal[T]，或显式 Signal[T]）
}

// String 返回规范化类型文本。
func (t TypeInfo) String() string {
	if t.Text != "" {
		return t.Text
	}
	if t.Name == "" {
		return ""
	}
	if t.Pkg != "" {
		return t.Pkg + "." + t.Name
	}
	return t.Name
}

// TypeOf 从任意承载类型的节点投影出统一 TypeInfo。覆盖：
//   - 类型子树：NPtrType / NSliceType / NCompositeType(map) / NUnion / NSelector(包限定) / NIdent
//   - 泛型实例化：NSelector 或 NIdent 尾部带 `[...]`
//   - 声明节点：NVar / NField / NFunc(返回) 从其类型子节点投影
//   - 纯文本字段：由调用方用 TypeOfText 投影（GuardType / TypeText / EnumUnderlying 等）
func TypeOf(n *Node) TypeInfo {
	if n == nil {
		return TypeInfo{Kind: TUnknown, Unknown: true}
	}
	// 建树阶段已递归推断并回填，直接读旁挂结果（见 infer.go）。
	if n.HasInferredType {
		return n.InferredType
	}
	switch n.Kind {
	case NPtrType:
		inner := childType(n)
		return TypeInfo{Kind: TPointer, Elem: []TypeInfo{TypeOf(inner)}, Text: "*" + TypeOf(inner).String()}
	case NSliceType:
		inner := childType(n)
		return TypeInfo{Kind: TSlice, Elem: []TypeInfo{TypeOf(inner)}, Text: "[]" + TypeOf(inner).String()}
	case NArrayType:
		return typeOfArray(n)
	case NChanType:
		return typeOfChan(n)
	case NFuncType:
		return typeOfFuncType(n)
	case NCompositeType:
		return typeOfComposite(n)
	case NUnion:
		return typeOfUnion(n)
	case NStructType:
		return typeOfStructTypeNode(n)
	case NSelector:
		return typeOfSelector(n)
	case NIdent:
		t := TypeInfo{Kind: TNamed, Name: n.Name, Text: TypeText(n)}
		if t.Name == "" {
			t.Name = n.Text()
		}
		return t
	case NVar, NField:
		return typeOfDecl(n)
	case NFunc:
		if v, ok := n.View.(*FuncView); ok && v.Results != nil {
			return typeOfResultList(v.Results)
		}
		return TypeInfo{Kind: TInferred, Unknown: true}
	case NResultList:
		return typeOfResultList(n)
	}
	// 纯文本兜底（如 NLit/NPunct 承载的类型片段）。
	return TypeOfText(TypeText(n))
}

// typeOfDecl 投影声明节点的类型。核心规则（对齐 GX spec §11）：
//   - 显式类型：var x int → int；sig name string → Signal[string]（sig 是响应式包装）
//   - 无显式类型但有初值：var count = 0 → int（Inferred=true）
//   - sig 无显式类型：sig count = 0 → Signal[int]
//   - 都判不出：TInferred / Unknown，交 TypeEnv 或 go/types 兜底
func typeOfDecl(n *Node) TypeInfo {
	var explicit *Node
	inferred := false
	switch n.Kind {
	case NVar:
		if v, ok := n.View.(*VarView); ok {
			explicit = v.Type
			if explicit == nil && len(v.Values) > 0 {
				inferred = true
			}
		}
	case NField:
		if v, ok := n.View.(*FieldView); ok {
			explicit = v.Type
		}
	}
	if explicit == nil {
		// 视图没填到再从 Children 兜底找类型节点。
		for _, c := range n.Children {
			if isTypeKind(c.Kind) && c.Kind != NIdent {
				explicit = c
				break
			}
		}
	}
	var t TypeInfo
	if explicit != nil {
		t = TypeOf(explicit)
	} else if n.Kind == NVar {
		// 从初值推类型。
		var val *Node
		if v, ok := n.View.(*VarView); ok && len(v.Values) > 0 {
			val = v.Values[0]
		}
		t = inferTypeFromValue(val)
		inferred = true
	} else {
		return TypeInfo{Kind: TInferred, Unknown: true}
	}
	t.Inferred = inferred
	// sig 声明 → 包成 Signal[T]。若显式类型本身已是 Signal[...]，不重复包。
	isSig := (n.Kind == NVar && n.IsSig) || (n.Kind == NField && n.IsSig)
	if isSig && !t.Signal && !(t.Kind == TGeneric && t.Name == "Signal") {
		inner := t
		inner.Signal = false
		t = TypeInfo{
			Kind:   TGeneric,
			Name:   "Signal",
			Elem:   []TypeInfo{inner},
			Text:   "Signal[" + inner.String() + "]",
			Signal: true,
		}
	}
	return t
}

// inferTypeFromValue 从初值节点推断基础类型（受控子集：字面量 / 复合字面量）。
func inferTypeFromValue(v *Node) TypeInfo {
	if v == nil {
		return TypeInfo{Kind: TInferred, Unknown: true}
	}
	// 复合字面量 T{...} / pkg.T{...} → 类型。类型节点是首个非 trivia 子节点
	// （parser 把 composite lit 的类型建成首子，后接 '{' 与元素）。
	if v.Kind == NCompositeLit {
		// 切片字面量 []T{...}：类型部分是散叶 '[' ']' + 元素类型（tryParseCompositeLit 建的
		// NCompositeLit 首子是 '['、']'，再接类型节点）。首个 isTypeKind 子节点会是元素类型
		// （如 int），直接取会得到 int（错）——这里识别 [] 前缀并包成 TSlice。
		if t := sliceLitType(v); known(t) {
			return t
		}
		for i, c := range v.Children {
			if isTypeKind(c.Kind) {
				// 包限定名 pkg.T 在具名复合字面量里是散叶 `Ident . Ident`：
				// 首个子节点是裸 NIdent(pkg)，其后跟 '.' + NIdent(T)。
				// 若直接 TypeOf 首个裸标识符会得到 "pkg"（错），这里拼成限定类型。
				if c.Kind == NIdent && i+2 < len(v.Children) &&
					v.Children[i+1].Kind == NPunct && v.Children[i+1].Text() == "." &&
					v.Children[i+2].Kind == NIdent {
					return TypeInfo{
						Kind: TNamed, Pkg: c.Name, Name: v.Children[i+2].Name,
						Text: c.Name + "." + v.Children[i+2].Name,
					}
				}
				return TypeOf(c)
			}
		}
	}
	if v.Kind == NLit {
		tok := v.Tok
		switch tok.Kind {
		case syntaxapi.Number:
			if strings.Contains(tok.Text, ".") {
				return TypeInfo{Kind: TNamed, Name: "float64", Text: "float64", Inferred: true}
			}
			return TypeInfo{Kind: TNamed, Name: "int", Text: "int", Inferred: true}
		case syntaxapi.String:
			return TypeInfo{Kind: TNamed, Name: "string", Text: "string", Inferred: true}
		case syntaxapi.Rune:
			return TypeInfo{Kind: TNamed, Name: "rune", Text: "rune", Inferred: true}
		}
	}
	// true/false 是 NIdent 字面量。
	if v.Kind == NIdent && (v.Text() == "true" || v.Text() == "false") {
		return TypeInfo{Kind: TNamed, Name: "bool", Text: "bool", Inferred: true}
	}
	return TypeInfo{Kind: TInferred, Unknown: true}
}

// sliceLitType 识别切片字面量 []T{...} 的类型部分，返回 TSlice。
// 非切片字面量（T{} / pkg.T{} / map[K]V{}）返回 Unknown，交回常规推断。
func sliceLitType(v *Node) TypeInfo {
	if v == nil || v.Kind != NCompositeLit {
		return unknownType()
	}
	// 跳过开头 trivia，期待 '[' ']'（紧邻或含 trivia）。
	i := 0
	for i < len(v.Children) && v.Children[i].Kind == NTrivia {
		i++
	}
	if i+1 >= len(v.Children) {
		return unknownType()
	}
	c0, c1 := v.Children[i], v.Children[i+1]
	if !(c0.Kind == NPunct && c0.Text() == "[") || !(c1.Kind == NPunct && c1.Text() == "]") {
		return unknownType()
	}
	// ']' 后（跳过 trivia）是元素类型节点。
	j := i + 2
	for j < len(v.Children) && v.Children[j].Kind == NTrivia {
		j++
	}
	if j >= len(v.Children) || !isTypeKind(v.Children[j].Kind) {
		return unknownType()
	}
	elem := TypeOf(v.Children[j])
	text := "[]" + elem.String()
	return TypeInfo{Kind: TSlice, Elem: []TypeInfo{elem}, Text: text}
}

// childType 返回类型容器（指针/切片/数组/chan）中的元素类型子节点（跳过 trivia 与括号标点）。
func childType(n *Node) *Node {
	for _, c := range n.Children {
		if isTypeKind(c.Kind) && c.Kind != NFuncType {
			return c
		}
	}
	return nil
}

// typeOfArray 投影 [N]T：Elem 是元素类型，Text 保留长度。
func typeOfArray(n *Node) TypeInfo {
	inner := childType(n)
	innerT := TypeOf(inner)
	text := TypeText(n)
	if text == "" {
		text = "[" + arrayLenText(n) + "]" + innerT.String()
	}
	return TypeInfo{Kind: TArray, Elem: []TypeInfo{innerT}, Text: text}
}

// arrayLenText 取 [N]T 的长度片段（] 之前、[ 之后的内容，去 trivia）。
func arrayLenText(n *Node) string {
	var b strings.Builder
	for _, c := range n.Children {
		if c.Kind != NPunct {
			continue
		}
		t := c.Text()
		if t == "[" || t == "]" {
			continue
		}
		b.WriteString(t)
	}
	s := strings.TrimSpace(b.String())
	if s == "" {
		s = TypeText(n)
		if i := strings.Index(s, "]"); i > 1 && strings.HasPrefix(s, "[") {
			s = strings.TrimSpace(s[1:i])
		}
	}
	return s
}

// typeOfChan 投影 chan T / <-chan T / chan<- T：Elem 是元素类型，Text 保留方向。
func typeOfChan(n *Node) TypeInfo {
	inner := childType(n)
	innerT := TypeOf(inner)
	text := TypeText(n)
	// TypeText 会去掉 trivia，导致 "chan int"→"chanint"；用带空格的规范形式重建。
	dir := "chan "
	if strings.HasPrefix(text, "<-chan") {
		dir = "<-chan "
	} else if strings.Contains(text, "chan<-") {
		dir = "chan<- "
	}
	return TypeInfo{Kind: TChan, Elem: []TypeInfo{innerT}, Text: dir + innerT.String()}
}

// typeOfFuncType 投影 func(params) results：Elem 依次是参数类型与结果类型，Text 保留签名。
func typeOfFuncType(n *Node) TypeInfo {
	text := TypeText(n)
	if text == "" {
		text = "func()"
	}
	info := TypeInfo{Kind: TFunc, Text: text}
	for _, c := range n.Children {
		if c.Kind == NResultList {
			info.Elem = append(info.Elem, TypeOf(c))
		} else if isTypeKind(c.Kind) && c.Kind != NFuncType {
			info.Elem = append(info.Elem, TypeOf(c))
		}
	}
	return info
}

func typeOfComposite(n *Node) TypeInfo {
	// map[K]V：首叶是 'map'，随后 '[', K..., ']', V（V 是类型子树）。
	text := TypeText(n)
	if strings.HasPrefix(text, "map[") {
		info := TypeInfo{Kind: TMap, Text: text}
		// key/value 从叶子文本粗分（key 在 [..] 内，value 在 ] 后）。
		if i := strings.Index(text, "]"); i > 4 && i+1 < len(text) {
			info.Elem = []TypeInfo{
				TypeOfText(text[4:i]),
				TypeOfText(text[i+1:]),
			}
		}
		return info
	}
	return TypeInfo{Kind: TNamed, Text: text, Name: text}
}

// typeOfStructTypeNode 从【源码中书写的】匿名 struct 类型节点投影 TypeInfo。
// 与旧的 `TypeOfText(TypeText(n))` 兜底相比，关键差异是同时保留结构化 Fields：
//
//	旧路径只有 Text（且 TypeText 去 trivia 会把 `struct{ a Inner }` 压成
//	`struct{aInner}`，emit 反推字段类型时无法再按 pub 规则降级其中的 Inner）；
//	新路径读 NField 的 FieldView（名+类型子树），嵌套 struct 亦递归保留结构。
//
// Text 仍取 TypeText(n)，与 collectAnonymousStructs 建字段表的 typeKey 口径不变，
// 故字段绑定/对拍行为零回归。
func typeOfStructTypeNode(n *Node) TypeInfo {
	info := TypeInfo{Kind: TStruct, Text: TypeText(n)}
	var body *Node
	for _, c := range n.Children {
		if c.Kind == NBlock {
			body = c
			break
		}
	}
	if body == nil {
		return info
	}
	for _, f := range body.Children {
		if f.Kind != NField {
			continue
		}
		fv, _ := f.View.(*FieldView)
		if fv == nil || fv.Name == nil || fv.Name.Name == "" || fv.Type == nil {
			continue
		}
		info.Fields = append(info.Fields, StructField{Name: fv.Name.Name, Type: TypeOf(fv.Type)})
	}
	return info
}

func typeOfUnion(n *Node) TypeInfo {
	info := TypeInfo{Kind: TUnion, Text: TypeText(n)}
	for _, c := range n.Children {
		if isTypeKind(c.Kind) {
			info.Elem = append(info.Elem, TypeOf(c))
		}
	}
	return info
}

func typeOfSelector(n *Node) TypeInfo {
	sig := significantChildren(n)
	// 收集显著标识符（跳过 '.' 与标点）。
	var idents []string
	for _, c := range sig {
		if c.Kind == NIdent {
			idents = append(idents, c.Text())
		}
	}
	text := TypeText(n)
	// 泛型实例化：类型文本含 '['...']'。基类型名取 '[' 之前部分（可含包名限定），
	// 泛型实参放 Elem——不是把最后一个标识符（实参）当名字。
	if strings.Contains(text, "[") && strings.HasSuffix(text, "]") {
		info := TypeInfo{Kind: TGeneric, Text: text}
		base := text[:strings.Index(text, "[")]
		if dot := strings.LastIndex(base, "."); dot > 0 {
			info.Pkg = base[:dot]
			info.Name = base[dot+1:]
		} else {
			info.Name = base
		}
		for i := strings.Index(text, "["); i >= 0; {
			j := strings.Index(text[i:], "]")
			if j < 0 {
				break
			}
			arg := text[i+1 : i+j]
			info.Elem = append(info.Elem, TypeOfText(arg))
			text = text[i+j+1:]
			i = strings.Index(text, "[")
		}
		return info
	}
	if len(idents) >= 2 {
		return TypeInfo{Kind: TNamed, Pkg: idents[len(idents)-2], Name: idents[len(idents)-1], Text: TypeText(n)}
	}
	if len(idents) == 1 {
		return TypeInfo{Kind: TNamed, Name: idents[0], Text: TypeText(n)}
	}
	return TypeInfo{Kind: TNamed, Text: text, Name: text}
}

func typeOfResultList(n *Node) TypeInfo {
	// 多返回 → 用 Elem 列表承载；单返回 → 直接是其类型。
	var parts []TypeInfo
	for _, c := range n.Children {
		if isTypeKind(c.Kind) {
			parts = append(parts, TypeOf(c))
		}
	}
	text := TypeText(n)
	text = strings.Trim(text, "()")
	if len(parts) == 1 {
		p := parts[0]
		p.Text = text
		return p
	}
	return TypeInfo{Kind: TUnknown, Elem: parts, Text: text, Unknown: len(parts) == 0}
}

// TypeOfText 从纯文本投影 TypeInfo（兼容 GuardType / TypeText / EnumUnderlying 等
// 仍是字符串的过渡字段）。这是阶段2.5「字符串字段换 *Node」之前的桥接。
func TypeOfText(s string) TypeInfo {
	t := strings.TrimSpace(s)
	if t == "" {
		return TypeInfo{Kind: TInferred, Unknown: true}
	}
	if strings.HasPrefix(t, "*") {
		return TypeInfo{Kind: TPointer, Elem: []TypeInfo{TypeOfText(strings.TrimLeft(t, "* "))}, Text: t}
	}
	if strings.HasPrefix(t, "[]") {
		return TypeInfo{Kind: TSlice, Elem: []TypeInfo{TypeOfText(t[2:])}, Text: t}
	}
	if strings.HasPrefix(t, "[") {
		if i := strings.Index(t, "]"); i > 1 {
			return TypeInfo{Kind: TArray, Elem: []TypeInfo{TypeOfText(t[i+1:])}, Text: t}
		}
	}
	if strings.HasPrefix(t, "chan ") || strings.HasPrefix(t, "<-chan ") || strings.HasPrefix(t, "chan<- ") {
		at := strings.Index(t, "chan") + 4
		return TypeInfo{Kind: TChan, Elem: []TypeInfo{TypeOfText(t[at:])}, Text: t}
	}
	if strings.HasPrefix(t, "map[") {
		return TypeInfo{Kind: TMap, Text: t}
	}
	if strings.HasPrefix(t, "func(") {
		return TypeInfo{Kind: TFunc, Text: t}
	}
	if strings.HasPrefix(t, "struct{") || strings.HasPrefix(t, "struct {") {
		return TypeInfo{Kind: TStruct, Text: t}
	}
	if strings.HasPrefix(t, "interface{") || strings.HasPrefix(t, "interface {") {
		return TypeInfo{Kind: TInterface, Text: t}
	}
	if strings.Contains(t, "|") {
		parts := strings.Split(t, "|")
		info := TypeInfo{Kind: TUnion, Text: t}
		for _, p := range parts {
			info.Elem = append(info.Elem, TypeOfText(p))
		}
		return info
	}
	// 泛型 / 限定名。
	if i := strings.Index(t, "["); i > 0 && strings.HasSuffix(t, "]") {
		info := TypeInfo{Kind: TGeneric, Name: t[:i], Text: t}
		for _, arg := range strings.Split(t[i+1:len(t)-1], ",") {
			info.Elem = append(info.Elem, TypeOfText(arg))
		}
		return info
	}
	if i := strings.LastIndex(t, "."); i > 0 {
		return TypeInfo{Kind: TNamed, Pkg: t[:i], Name: t[i+1:], Text: t}
	}
	return TypeInfo{Kind: TNamed, Name: t, Text: t}
}
