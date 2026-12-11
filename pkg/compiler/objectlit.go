package compiler

import (
	"fmt"
	"strconv"
	"strings"
)

// objectlit.go — GX 对象字面量 → Go 匿名结构体 / 期望类型补全。
//
// GX 写法：{ name: "x", age: 1 }
//
// 两种情况：
//  1. 无期望类型（x := { ... }）：从值反推字段类型，生成匿名结构体：
//     x := struct{ name string; age int }{ name: "x", age: 1 }
//  2. 有期望类型（var p point = { ... } / f({ ... }) / return { ... } / p = { ... }）：
//     省略结构体类型名，用期望类型补全：point{ name: "x", age: 1 }，并校验字段名与类型。
//
// 期望类型来自「明确标注了参数类型或返回类型」的上下文：
//   - 变量声明：var p point = {...} / var p = point{...}（后者已是 Go 原生，不处理）
//   - 函数实参：f({...})，f 形参类型已知（具名 struct 或匿名 struct）
//   - 赋值：p = {...}，p 声明类型已知
//   - return：return {...}，函数返回类型已知
//
// 校验失败（未知字段 / 缺字段 / 类型不兼容）→ 编译报错，位置为对象字面量的 GX 坐标。

// structInfo 是一个具名 struct 类型的字段结构。
type structInfo struct {
	name     string
	fields   map[string]string        // 字段名 → 类型文本
	order    []string                 // 字段声明顺序
	defaults map[string]*fieldDefault // 字段名 → 默认值（nil map 表示无默认值字段）
}

// objectLit 是一个对象字面量的 token 区间与解析出的字段。
type objectLit struct {
	open      int // '{' 下标
	close     int // '}' 下标
	pos       Pos
	fields    []objField
	expectTyp string // 推断出的期望类型名（空表示无期望类型）
}

type objField struct {
	name    string
	pos     Pos
	valFrom int // 值表达式 token 区间 [valFrom, valTo)
	valTo   int
	valType string // 反推的值类型（延迟填充）
}

// collectStructTypes 扫描所有 `type X struct { ... }` 声明，建立 struct 字段结构表。
// 同时记录匿名 struct 类型文本 → 字段表（用于 `var p struct{...} = {...}`）。
func collectStructTypes(toks []Token) map[string]*structInfo {
	out := map[string]*structInfo{}
	for i := 0; i < len(toks); i++ {
		if !toks[i].is("type") {
			continue
		}
		j := nextSig(toks, i+1)
		if j < 0 || toks[j].Kind != Ident {
			continue
		}
		name := toks[j].Text
		k := nextSig(toks, j+1)
		if k < 0 || !toks[k].is("struct") {
			continue
		}
		open := nextSig(toks, k+1)
		if open < 0 || toks[open].Text != "{" {
			continue
		}
		close := matchDelimSkipSpace(toks, open, "{", "}")
		if close <= open {
			continue
		}
		info := &structInfo{name: name, fields: map[string]string{}}
		// 逐行解析字段：name type
		for _, seg := range splitStructFields(toks, open+1, close) {
			fname, ftype := parseStructField(toks, seg[0], seg[1])
			if fname == "" || ftype == "" {
				continue
			}
			if _, exists := info.fields[fname]; !exists {
				info.order = append(info.order, fname)
			}
			info.fields[fname] = ftype
		}
		out[name] = info
	}
	return out
}

// splitStructFields 按换行或分号把 struct 体切成字段段。
func splitStructFields(toks []Token, start, end int) [][2]int {
	var segs [][2]int
	depth := 0
	segStart := start
	for i := start; i < end; i++ {
		t := toks[i]
		switch t.Text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			if depth > 0 {
				depth--
			}
		case ";":
			if depth == 0 {
				segs = append(segs, [2]int{segStart, i})
				segStart = i + 1
			}
		}
		if t.Kind == Newline && depth == 0 {
			if segStart < i {
				segs = append(segs, [2]int{segStart, i})
			}
			segStart = i + 1
		}
	}
	if segStart < end {
		segs = append(segs, [2]int{segStart, end})
	}
	return segs
}

// parseStructField 从字段段 [start,end) 解析出「字段名 类型」。
// 支持 name type、name1, name2 type（取第一个名字）。
func parseStructField(toks []Token, start, end int) (string, string) {
	first := nextSigIn(toks, start, end)
	if first < 0 || toks[first].Kind != Ident {
		return "", ""
	}
	// struct 字段可带 pub 修饰符（`pub Field Type`）：字段名是其后的标识符。
	// 某些调用点传入的是 transformPub 之前的 token 流，pub 尚未被消费；跳过它，
	// 否则会把 "pub" 误当成字段名（表现为对象字面量报「未知字段」）。
	if toks[first].Text == "pub" {
		first = nextSigIn(toks, first+1, end)
		if first < 0 || toks[first].Kind != Ident {
			return "", ""
		}
	}
	second := nextSigIn(toks, first+1, end)
	if second < 0 || !isTypeStartTok(toks[second]) {
		return "", ""
	}
	te := typeRangeEnd(toks, second)
	if te > end {
		te = end
	}
	return toks[first].Text, exprText(toks, second, te)
}

// detectObjectLits 扫描 token 流里的对象字面量。
// 消歧：'{' 出现在表达式起始位置，且 '{' 后第一个有效 token 是 Ident 后跟 ':'。
func detectObjectLits(toks []Token) []objectLit {
	var out []objectLit
	for i := 0; i < len(toks); i++ {
		if toks[i].Text != "{" || toks[i].Kind != Operator {
			continue
		}
		// 前一个有效 token 必须表明这是表达式位置
		p := prevSig(toks, i-1)
		if p < 0 || !exprStartBefore(toks, p) {
			continue
		}
		first := nextSig(toks, i+1)
		if first < 0 {
			continue
		}
		close := matchDelimSkipSpace(toks, i, "{", "}")
		if close <= i {
			continue
		}
		// 空字面量 '{}' 也必须在表达式起始位置识别：JSX 全空属性 <C/>
		// 会生成裸 C({})，若不补全会留下非法 Go 实参，且 sig 零值/默认值
		// 全部丢失。此处仅放宽「无字段」这一种形态；非空仍要求 Ident+':'。
		// 类型名后（T{}、map[K]V{}、scene.Props{}、func(){}...）不满足
		// exprStartBefore，不会被误识别。
		if toks[first].Text != "}" {
			if toks[first].Kind != Ident || isGoKeyword(toks[first].Text) {
				continue
			}
			colon := nextSig(toks, first+1)
			if colon < 0 || toks[colon].Text != ":" {
				continue
			}
		}
		lit := objectLit{open: i, close: close, pos: toks[i].Pos}
		// 解析字段：顶层逗号切段
		for _, seg := range splitTopLevelSegs(toks, i+1, close) {
			colonIdx := -1
			depth := 0
			for k := seg[0]; k < seg[1]; k++ {
				switch toks[k].Text {
				case "(", "[", "{":
					depth++
				case ")", "]", "}":
					if depth > 0 {
						depth--
					}
				case ":":
					if depth == 0 {
						colonIdx = k
					}
				}
			}
			if colonIdx < 0 {
				continue
			}
			nameIdx := nextSigIn(toks, seg[0], colonIdx)
			if nameIdx < 0 || toks[nameIdx].Kind != Ident {
				continue
			}
			valFrom := nextSigIn(toks, colonIdx+1, seg[1])
			if valFrom < 0 {
				continue
			}
			lit.fields = append(lit.fields, objField{
				name:    toks[nameIdx].Text,
				pos:     toks[nameIdx].Pos,
				valFrom: valFrom,
				valTo:   seg[1],
			})
		}
		out = append(out, lit)
	}
	return out
}

// exprStartBefore 判断 toks[p] 是否是「表达式起始」的前缀 token，
// 即其后的 '{' 可解释为对象字面量而非代码块/复合类型。
func exprStartBefore(toks []Token, p int) bool {
	t := toks[p]
	switch t.Text {
	case ":=", "=", ",", "(", "[", "return", ":", "&":
		// '&'：省略类型名的取址字面量 &{...}（第八轮 P2-1）。补全时 ptrPrefix
		// 已生成 '&'，这里的源码 '&' 会被替换区间覆盖，最终仍是单个 '&T{...}'。
		return true
	}
	// '{' 作为外层对象字面量的字段值起点（嵌套对象）也允许
	if t.Text == "{" {
		return true
	}
	return false
}

// inferValueType 从值表达式 token 区间反推类型文本。
func inferValueType(toks []Token, from, to int, b *Bindings) string {
	if from >= to {
		return "any"
	}
	// 嵌套对象字面量：递归生成匿名 struct 类型
	if toks[from].Text == "{" && toks[from].Kind == Operator {
		close := matchDelimSkipSpace(toks, from, "{", "}")
		if close > from && close <= to {
			return buildAnonymousStructType(toks, from, close, b)
		}
	}
	// 单有效 token 的值（允许前后空白）：字面量常量 / 标识符。
	// 值区间常含尾随空白（如 `a: age `），不能用 to-from==1 判断。
	firstSig := nextSigIn(toks, from, to)
	if firstSig >= 0 {
		lastSig := prevSigIn(toks, to-1, from)
		if lastSig == firstSig {
			switch toks[firstSig].Kind {
			case String, Template:
				return "string"
			case Rune:
				return "rune"
			case Number:
				if strings.ContainsAny(toks[firstSig].Text, ".eEpP") {
					return "float64"
				}
				return "int"
			case Ident:
				// 标识符（循环变量 i / 函数参数 / var 变量）：从声明推断类型。
				if t := lookupIdentType(b, toks, toks[firstSig].Text, firstSig); t != "" {
					return t
				}
			}
		}
	}
	// 已是展开后的复合字面量（嵌套对象被内层替换后的形态）：
	//   - struct{...}{...} → 返回完整匿名 struct 类型文本；
	//   - Inner{...}       → 返回具名类型名 Inner（P2-D：内层补全后的形态）。
	// 必须先于 bool/字符串扫描：值里可能含 true/false/字符串，不能误判为基础类型。
	if firstSig >= 0 && toks[firstSig].Kind == Ident {
		open := nextSigIn(toks, firstSig+1, to)
		if open >= 0 && toks[open].Text == "{" {
			close := matchDelimSkipSpace(toks, open, "{", "}")
			if close > open && close <= to {
				if toks[firstSig].is("struct") {
					return exprText(toks, firstSig, close+1)
				}
				if !isGoKeyword(toks[firstSig].Text) {
					return toks[firstSig].Text
				}
			}
		}
	}
	// 函数调用返回类型（跨函数调用）：值区间以 `name(...)` 形态出现时，
	// 从 Bindings.funcSigs 取该函数的声明返回类型文本。签名索引在管线早期
	// （Bind→prescanFuncSigs）收集，故函数定义出现在调用点之后同样可解析。
	// 必须先于 bool/字符串/数字扫描：实参里可能含这些字面量，不能误判为基础类型。
	if firstSig >= 0 {
		if t := inferCallResultType(toks, firstSig, to, b); t != "" {
			return t
		}
	}
	// bool 字面量（值区间可能含尾随空白，不能只判单 token）
	for i := from; i < to; i++ {
		if toks[i].is("true") || toks[i].is("false") {
			return "bool"
		}
	}
	// 含字符串字面量的拼接 → string
	for i := from; i < to; i++ {
		if toks[i].Kind == String || toks[i].Kind == Template {
			return "string"
		}
	}
	// 浮点字面量 → float64，整数字面量 → int
	for i := from; i < to; i++ {
		if toks[i].Kind == Number && strings.ContainsAny(toks[i].Text, ".eEpP") {
			return "float64"
		}
	}
	for i := from; i < to; i++ {
		if toks[i].Kind == Number {
			return "int"
		}
	}
	return "any"
}

// inferCallResultType 识别 [from,to) 是否为一次具名函数调用 `name(...)`，
// 返回其声明的返回类型文本（保留指针/包限定等原始形态）。
//
// 用于对象字面量字段值是工厂/工具函数调用的场景（如 `{ inner: makeInner() }`
// → 字段类型取 makeInner 的返回类型 Inner），解决「推断不出跨函数调用返回类型」。
// 依赖 Bindings.funcSigs（prescanFuncSigs 在管线早期收集，先于 transformObjectLits），
// 因此函数定义出现在调用点之后同样可解析。
//
// 保守策略：只认值区间起始就是 ident(...) 且实参括号在值区间内闭合的形态；
// 无条件时返回 ""（交回调用方按基础类型扫描 / 降级 any）。多值返回仅取首个，
// 与方法链 / 运算表达式等复杂形态一并交回调用方降级。
func inferCallResultType(toks []Token, from, to int, b *Bindings) string {
	if b == nil || from < 0 || from >= to || toks[from].Kind != Ident || isGoKeyword(toks[from].Text) {
		return ""
	}
	lp := nextSigIn(toks, from+1, to)
	if lp < 0 || toks[lp].Text != "(" {
		return ""
	}
	rp := matchDelim(toks, lp, "(", ")")
	if rp < 0 || rp >= to {
		return ""
	}
	// 调用必须是整个值表达式：')' 之后到 to 之间不能有有效 token。
	// 否则形如 mk().v / mk() + 1 的表达式会被误判为裸返回类型。
	// 这类复合形态交回调用方降级（any），由后续字段校验 / Go 编译器兜底。
	if nextSigIn(toks, rp+1, to) >= 0 {
		return ""
	}
	rt := b.FuncResult(toks[from].Text)
	if rt == "" {
		return ""
	}
	return strings.TrimSpace(rt)
}

// buildAnonymousStructType 为 [open,close) 内的对象字面量生成 `struct{ name T; ... }` 类型文本。
func buildAnonymousStructType(toks []Token, open, close int, b *Bindings) string {
	var parts []string
	for _, seg := range splitTopLevelSegs(toks, open+1, close) {
		colonIdx := -1
		depth := 0
		for k := seg[0]; k < seg[1]; k++ {
			switch toks[k].Text {
			case "(", "[", "{":
				depth++
			case ")", "]", "}":
				if depth > 0 {
					depth--
				}
			case ":":
				if depth == 0 {
					colonIdx = k
				}
			}
		}
		if colonIdx < 0 {
			continue
		}
		nameIdx := nextSigIn(toks, seg[0], colonIdx)
		if nameIdx < 0 {
			continue
		}
		valFrom := nextSigIn(toks, colonIdx+1, seg[1])
		parts = append(parts, toks[nameIdx].Text+" "+inferValueType(toks, valFrom, seg[1], b))
	}
	return "struct{ " + strings.Join(parts, "; ") + " }"
}

// objectLitError 是对象字面量校验失败的错误，携带 GX 坐标。
type objectLitError struct {
	pos Pos
	msg string
}

func (e *objectLitError) Error() string {
	return fmt.Sprintf("%d:%d: %s", e.pos.Line, e.pos.Col, e.msg)
}

// ---------- 期望类型解析 ----------

// resolveExpectType 为对象字面量解析期望类型名。
// 返回类型名（具名 struct 或匿名 struct 文本）与「该类型是否已知为 struct」。
// an 可为 nil；structs 是 collectStructTypes 的结果。
// resolveExpectType 返回对象字面量的期望类型名；返回空串表示「无有效期望类型」，
// 此时调用方按匿名结构体处理。
//
// 规则（用户补充）：any / interface{} 虽然是一个「期望类型」，但它不携带任何
// 字段结构信息，无法用于补全结构体类型名（生成 any{...} 是非法 Go）。因此在
// 这里显式归一为空串，让对象字面量按匿名结构体编译。具名 struct 则保留，
// 交给 validateObjectLit 补全 + 校验。
func resolveExpectType(toks []Token, lit *objectLit, an *Analysis, structs map[string]*structInfo, b *Bindings) string {
	typ := resolveExpectTypeRaw(toks, lit, an, structs, b)
	if isAnyLikeType(typ) {
		return ""
	}
	return typ
}

// containerElemTypeBefore 从容器内「省略类型名的元素字面量」的 '{' 往前定位
// 容器字面量（map[K]V{...} / []T{...} / [N]T{...}），返回元素类型文本（V 或 T）。
// 用于 map[string]P{"k": {a: n}} / []P{{a: n}} 这类内层字面量的期望类型下推（P2-2）。
// 无法确定返回空串（调用方退化为匿名 struct）。
func containerElemTypeBefore(toks []Token, open int) string {
	// 逐层往外找「带类型前缀的容器 '{'」（如 map[K]V{ / []T{）。
	// 省略类型名的容器字面量（map value 位的 '{'、嵌套容器元素 '{'）记为 skips，
	// 每往外一层 skips++。找到带类型的容器后提取其完整类型，再剥 skips+1 次元素类型。
	cur := open
	skips := 0
	for {
		// 找 cur 前面 depth==0 的 '{'（跳过已闭合的内层字面量）。
		depth := 0
		parent := -1
		for i := cur - 1; i >= 0; i-- {
			switch toks[i].Text {
			case "}", ")":
				depth++
			case "{", "(":
				if depth > 0 {
					depth--
				} else if toks[i].Text == "{" {
					parent = i
				}
			}
			if parent >= 0 {
				break
			}
		}
		if parent < 0 {
			return ""
		}
		// 从 parent 往前找最近的 ']'（容器类型片段的结尾）。
		cb := -1
		for i := parent - 1; i >= 0; i-- {
			if toks[i].Text == "]" {
				cb = i
				break
			}
		}
		if cb < 0 {
			return ""
		}
		// 若 cb 与 parent 之间夹着 '{' / '}' / ':' / 字符串，说明 parent 是
		// map value 位的省略类型字面量（中间是 map key），继续往外找。
		clean := true
		for i := cb + 1; i < parent; i++ {
			switch toks[i].Kind {
			case String, Rune:
				clean = false
			}
			if toks[i].Text == "{" || toks[i].Text == "}" || toks[i].Text == ":" {
				clean = false
			}
		}
		if !clean {
			skips++
			cur = parent
			continue
		}
		// 从 ']' 往前括号平衡找匹配的 '['，再纳入 map / list.List 前缀。
		typeStart := -1
		d := 0
		for i := cb; i >= 0; i-- {
			switch toks[i].Text {
			case "]":
				d++
			case "[":
				d--
				if d == 0 {
					typeStart = i
				}
			}
			if typeStart >= 0 {
				break
			}
		}
		if typeStart < 0 {
			return ""
		}
		begin := typeStart
		if pb := prevSig(toks, typeStart-1); pb >= 0 {
			if toks[pb].Text == "map" {
				begin = pb
			} else if toks[pb].Text == "List" || toks[pb].Text == "list" {
				begin = pb
				if pp := prevSig(toks, pb-1); pp >= 0 && toks[pp].Text == "." {
					begin = pp
					if pq := prevSig(toks, pp-1); pq >= 0 && toks[pq].Kind == Ident {
						begin = pq
					}
				}
			}
		}
		typ := strings.TrimSpace(exprText(toks, begin, parent))
		if typ == "" {
			return ""
		}
		// 剥 skips+1 次：容器→元素（+ 每个省略层再剥一次）。
		elem := typ
		for k := 0; k <= skips; k++ {
			elem = containerElemType(elem)
			if elem == "" {
				return ""
			}
		}
		return elem
	}
}

// isAnyLikeType 判断类型文本是否为 any / interface{}（含带空格写法 interface { }）。
func isAnyLikeType(s string) bool {
	s = strings.TrimSpace(s)
	if s == "any" {
		return true
	}
	// interface{} / interface { } 去掉所有空白后比较
	return strings.Join(strings.Fields(s), "") == "interface{}"
}

// structFieldValueExpectType 处理 `field: {...}` 形态的对象字面量字段值（P2-D）：
// 从字段名往外找最近的祖先对象字面量（如 &{...} / T{...}），递归求其期望类型 owner，
// 再从 structs 表查 owner.field 的声明类型作为内层字面量的期望类型。
// depth 防递归过深（对象嵌套层数有限，8 层足够）。
func structFieldValueExpectType(toks []Token, open, colon int, an *Analysis, structs map[string]*structInfo, b *Bindings) string {
	// 合法形态 `field: {` 中 colon 必在 open 之前；调用方已保证。
	// 字段名：':' 前最近的标识符。
	fieldIdx := prevSig(toks, colon-1)
	if fieldIdx < 0 || toks[fieldIdx].Kind != Ident {
		return ""
	}
	field := toks[fieldIdx].Text
	// 从 colon 往前做括号平衡，找最近的祖先 '{'（其配对 '}' 包住 colon）。
	depth := 0
	ancestorOpen := -1
	for i := colon - 1; i >= 0; i-- {
		switch toks[i].Text {
		case "}", ")":
			depth++
		case "{", "(":
			if depth > 0 {
				depth--
			} else if toks[i].Text == "{" {
				ancestorOpen = i
			}
		}
		if ancestorOpen >= 0 {
			break
		}
	}
	if ancestorOpen < 0 {
		return ""
	}
	// 求祖先类型：'{' 前若是显式类型名（Out{ / &Out{），直接用；
	// 若是省略类型（&{ / {），递归求期望类型。
	ownerType := ""
	prev := prevSig(toks, ancestorOpen-1)
	if prev >= 0 && toks[prev].Kind == Ident && !isGoKeyword(toks[prev].Text) {
		ownerType = toks[prev].Text // Out{...}
	} else if prev >= 0 && toks[prev].Text == "&" {
		pp := prevSig(toks, prev-1)
		if pp >= 0 && toks[pp].Kind == Ident && !isGoKeyword(toks[pp].Text) {
			ownerType = toks[pp].Text // &Out{...}
		} else {
			// &{...}：递归求祖先期望类型。
			owner := objectLit{open: ancestorOpen, close: matchDelimSkipSpace(toks, ancestorOpen, "{", "}"), pos: toks[ancestorOpen].Pos}
			ownerType = resolveExpectTypeRaw(toks, &owner, an, structs, b)
		}
	} else {
		owner := objectLit{open: ancestorOpen, close: matchDelimSkipSpace(toks, ancestorOpen, "{", "}"), pos: toks[ancestorOpen].Pos}
		ownerType = resolveExpectTypeRaw(toks, &owner, an, structs, b)
	}
	if ownerType == "" {
		return ""
	}
	ownerType = strings.TrimSpace(strings.TrimPrefix(ownerType, "*"))
	if dot := strings.LastIndex(ownerType, "."); dot >= 0 {
		ownerType = ownerType[dot+1:] // 包前缀
	}
	info := structs[ownerType]
	if info == nil {
		return ""
	}
	ft := info.fields[field]
	// 第十轮 P2-1：sig 字段的 info.fields 是降级后的 Signal.Signal[T]；
	// 省略类型字面量 `inner: {v:"x"}` 要补全为 T{...}，须先剥掉 Signal[...] 包装，
	// 否则生成非法的 Signal.Signal[Inner]{V:"x"}。
	if inner := bareFieldType(ft); strings.Contains(ft, "Signal") && inner != "" {
		return inner
	}
	return ft
}

func resolveExpectTypeRaw(toks []Token, lit *objectLit, an *Analysis, structs map[string]*structInfo, b *Bindings) string {
	open := lit.open
	p := prevSig(toks, open-1)
	// 省略类型名的取址字面量 &{...}：'&' 只是取址前缀，期望类型由它之前的
	// 上下文决定（实参 / 赋值 / return 等）。跳过 '&' 继续向前判定（第八轮 P2-1）。
	if p >= 0 && toks[p].Text == "&" {
		p = prevSig(toks, p-1)
	}
	if p < 0 {
		return ""
	}
	// 0) 容器内省略类型名的元素字面量：map[K]V{"k": {...}} / []T{{...}, {...}}。
	// 前缀是 ':'（map value）/ '{'（外层字面量开）/ ','（后续元素）时，
	// 往前找容器字面量类型，取其元素类型作为期望类型（第八轮 P2-2）。
	switch toks[p].Text {
	case ":", "{", ",":
		if et := containerElemTypeBefore(toks, open); et != "" {
			return et
		}
		// P2-D：struct 字段值字面量 `{v: "x"}` 处于 `field: {...}` 位置——
		// 往外找祖先对象字面量（如 &{...}）的期望类型，查该字段的声明类型。
		if toks[p].Text == ":" {
			if et := structFieldValueExpectType(toks, open, p, an, structs, b); et != "" {
				return et
			}
		}
	}
	// 1) var p point = {...}：'=' 前是类型名（var 声明带显式类型）
	if toks[p].Text == "=" {
		// 往前找紧邻 '=' 的类型 token（var name TYPE = 里的 TYPE）
		typeIdx := prevSig(toks, p-1)
		if typeIdx >= 0 && isTypeStartTok(toks[typeIdx]) {
			// 确认它属于 var 声明：往前找 var name TYPE 结构
			if typ := lookupVarTypeAtEq(toks, p); typ != "" {
				return typ
			}
		}
		// 赋值场景 p = {...}：变量名声明类型已知
		if nameIdx := prevSig(toks, p-1); nameIdx >= 0 && toks[nameIdx].Kind == Ident {
			if typ := lookupVarType(toks, nameIdx, b); typ != "" {
				return typ
			}
		}
		return ""
	}
	// 2) f({...})：找调用的函数名与实参序号
	if toks[p].Text == "(" || toks[p].Text == "," {
		return inferArgExpectType(toks, open, an, b)
	}
	// 3) return {...}
	if toks[p].is("return") {
		return inferReturnExpectType(toks, open, an, b)
	}
	return ""
}

// lookupVarTypeAtEq 处理 `var name TYPE = {`：'=' 前的 TYPE 即期望类型。
// eqIdx 是 '=' 的下标；TYPE 是它前面紧邻的有效 token 区间。
func lookupVarTypeAtEq(toks []Token, eqIdx int) string {
	typeIdx := prevSig(toks, eqIdx-1)
	if typeIdx < 0 || !isTypeStartTok(toks[typeIdx]) {
		return ""
	}
	// 确认存在 `var name TYPE` 结构：TYPE 之前应是变量名，再之前是 var
	nameIdx := prevSig(toks, typeIdx-1)
	if nameIdx < 0 || toks[nameIdx].Kind != Ident {
		return ""
	}
	varIdx := prevSig(toks, nameIdx-1)
	if varIdx < 0 || !toks[varIdx].is("var") {
		return ""
	}
	// 取 TYPE 文本：从 typeIdx 到 '=' 之前（跳过空白）
	te := typeRangeEnd(toks, typeIdx)
	if te > eqIdx {
		te = eqIdx
	}
	if te <= typeIdx {
		return ""
	}
	return exprText(toks, typeIdx, te)
}

// lookupVarType 在变量声明处查 name 的显式类型：
//
//	var name TYPE = ...
//	var name TYPE
//
// 返回类型文本。
func lookupVarType(toks []Token, nameIdx int, b *Bindings) string {
	name := toks[nameIdx].Text
	// 优先绑定表：nameIdx 是赋值左侧使用点，按 Pos 查其声明类型。
	if b != nil {
		if t := b.TypeAtIdx(toks, name, nameIdx); t != "" {
			return t
		}
	}
	// 回退：旧扫描（var 声明显式类型）。
	for i := 0; i < len(toks); i++ {
		if !toks[i].is("var") {
			continue
		}
		j := nextSig(toks, i+1)
		if j < 0 || toks[j].Text != name {
			continue
		}
		k := nextSig(toks, j+1)
		if k < 0 {
			continue
		}
		if toks[k].Text == "=" {
			return ""
		}
		te := typeRangeEnd(toks, k)
		if te > k {
			return exprText(toks, k, te)
		}
	}
	return ""
}

// inferArgExpectType 推断对象字面量作为函数实参时的期望类型。
// 找到包裹该字面量的最近一层函数调用 f(...)，确定它是第几个实参，
// 再从 f 的声明里取对应参数的原始类型 token 文本（保留类型名，不展开别名）。
func inferArgExpectType(toks []Token, open int, an *Analysis, b *Bindings) string {
	// 向左找到最近一层未匹配的 '('（即实参列表起点）
	depth := 0
	openCall := -1
	for i := open - 1; i >= 0; i-- {
		t := toks[i]
		if t.Text == ")" || t.Text == "]" || t.Text == "}" {
			depth++
		} else if t.Text == "(" || t.Text == "[" || t.Text == "{" {
			if depth == 0 {
				if t.Text == "(" {
					openCall = i
				}
				break
			}
			depth--
		}
	}
	if openCall < 0 {
		return ""
	}
	// 调用名是 '(' 前的标识符
	fnIdx := prevSig(toks, openCall-1)
	if fnIdx < 0 || toks[fnIdx].Kind != Ident {
		return ""
	}
	funcName := toks[fnIdx].Text
	// 实参序号
	argIdx := 0
	d := 0
	for i := openCall + 1; i < open; i++ {
		t := toks[i]
		switch t.Text {
		case "(", "[", "{":
			d++
		case ")", "]", "}":
			if d > 0 {
				d--
			}
		case ",":
			if d == 0 {
				argIdx++
			}
		}
	}
	// 从 func 声明取第 argIdx 个参数的原始类型文本。
	// 优先绑定表的原始文本签名索引；未收录（如 lambda 展开的匿名函数）回退旧扫描。
	if b != nil {
		if t := b.FuncParamAt(funcName, argIdx); t != "" {
			return t
		}
	}
	if t := declaredParamTypeAt(toks, funcName, argIdx); t != "" {
		return t
	}
	// selector 调用 pkg.fn(...)：本文件无声明，从外部包的真实 Go 源码 AST 读取
	// 函数签名，取第 argIdx 个参数类型。例：app.open({ Title: ... })
	// → 解析 <module>/runtime/app 包 Open 的签名 → app.WindowConfig。
	if pkg := selectorPkgBefore(toks, fnIdx); pkg != "" {
		// pkg 是 import 别名（如 app.open）→ 包级函数参数类型。
		if importPathOf(toks, pkg) != "" {
			if t := externalFuncParamType(toks, pkg, funcName, argIdx); t != "" {
				return t
			}
		} else if ctorPkg, ctorFn, ok := varCtorCall(toks, pkg, fnIdx); ok {
			// pkg 是局部变量（如 h.render(...)）→ 找 h 的构造调用 h := app.use(...)，
			// 从 Use 返回类型得到 receiver（*Handle），再查 Handle.Render 的参数类型。
			if t := externalMethodParamType(toks, pkg, ctorPkg, ctorFn, funcName, argIdx); t != "" {
				return t
			}
		}
	}
	return ""
}

// varCtorCall 找局部变量 recvVar 的构造调用 `recvVar := pkg.ctor(...)`（或 `var recvVar = ...`）。
// 仅在 fnIdx 之前、最近的该变量赋值处查找；返回构造调用的包别名与函数名。
// 例：h := app.use(...) → ("app", "use")。
func varCtorCall(toks []Token, recvVar string, before int) (pkg, ctor string, ok bool) {
	for i := before - 1; i >= 0; i-- {
		if toks[i].Kind != Ident || toks[i].Text != recvVar {
			continue
		}
		// 赋值符 ':=' 或 '='
		assign := nextSig(toks, i+1)
		if assign < 0 {
			continue
		}
		assignTok := toks[assign].Text
		if assignTok != ":=" && assignTok != "=" {
			continue
		}
		// 右侧第一个 token：pkg.ctor(...)
		first := nextSig(toks, assign+1)
		if first < 0 || toks[first].Kind != Ident {
			continue
		}
		dot := nextSig(toks, first+1)
		if dot < 0 || toks[dot].Text != "." {
			continue
		}
		fn := nextSig(toks, dot+1)
		if fn < 0 || toks[fn].Kind != Ident {
			continue
		}
		return toks[first].Text, toks[fn].Text, true
	}
	return "", "", false
}

// selectorPkgBefore 若 fnIdx 处标识符是 selector 右侧（pkg.fn），返回左侧 pkg 名。
// 跳过 fnIdx 与 '.'、'.' 与 pkg 之间的空白/注释。
func selectorPkgBefore(toks []Token, fnIdx int) string {
	dot := prevSig(toks, fnIdx-1)
	if dot < 0 || toks[dot].Text != "." {
		return ""
	}
	pkgIdx := prevSig(toks, dot-1)
	if pkgIdx < 0 || toks[pkgIdx].Kind != Ident {
		return ""
	}
	return toks[pkgIdx].Text
}

// declaredParamTypeAt 从 `func name(p0 T0, p1 T1, ...)` 声明里取第 idx 个参数的类型文本。
// 用原始 token（不展开别名），避免 FuncSig 的别名展开破坏类型名。
func declaredParamTypeAt(toks []Token, funcName string, idx int) string {
	for i := 0; i < len(toks); i++ {
		if !toks[i].is("func") {
			continue
		}
		nameIdx := funcNameAt(toks, i)
		if nameIdx < 0 || toks[nameIdx].Text != funcName {
			continue
		}
		open, close, ok := funcParamParens(toks, i)
		if !ok {
			continue
		}
		segs := splitTopLevelSegs(toks, open+1, close)
		if idx >= len(segs) {
			return ""
		}
		seg := segs[idx]
		first := nextSigIn(toks, seg[0], seg[1])
		if first < 0 {
			return ""
		}
		second := nextSigIn(toks, first+1, seg[1])
		if second < 0 || !isTypeStartTok(toks[second]) {
			return "" // 无名参数或共享类型，简化处理
		}
		te := typeRangeEnd(toks, second)
		if te > seg[1] {
			te = seg[1]
		}
		return exprText(toks, second, te)
	}
	return ""
}

// inferReturnExpectType 推断 return 语句里对象字面量的期望类型（函数返回类型）。
// 不依赖 Analysis 的 token 下标（会因前面的 transform 漂移），而是从 return
// 位置向前找最近的 func 声明，取其 ')' 后的返回类型 token 文本。
func inferReturnExpectType(toks []Token, open int, an *Analysis, b *Bindings) string {
	// 从 return 向前找最近的 func 关键字
	funcIdx := -1
	for i := open - 1; i >= 0; i-- {
		if toks[i].is("func") {
			funcIdx = i
			break
		}
	}
	if funcIdx < 0 {
		return ""
	}
	// 优先绑定表：具名函数直接查原始文本签名索引（匿名 lambda 展开体无函数名，
	// funcNameAt 返回 -1，自然回退到下面的 token 扫描）。
	if b != nil {
		if ni := funcNameAt(toks, funcIdx); ni >= 0 {
			if t := b.FuncResult(toks[ni].Text); t != "" {
				return t
			}
		}
	}
	// 找参数列表的 '('：func 后可能有函数名（或接收者）
	openParen := nextSig(toks, funcIdx+1)
	if openParen < 0 {
		return ""
	}
	if toks[openParen].Kind == Ident && !toks[openParen].is("func") {
		openParen = nextSig(toks, openParen+1) // 跳过函数名
	} else if toks[openParen].Text == "(" {
		// 方法：func (recv T) name(...) —— 跳过接收者和名字
		rcvClose := matchDelimSkipSpace(toks, openParen, "(", ")")
		if rcvClose < 0 {
			return ""
		}
		nameIdx := nextSig(toks, rcvClose+1)
		if nameIdx >= 0 {
			openParen = nextSig(toks, nameIdx+1)
		}
	}
	if openParen < 0 || toks[openParen].Text != "(" {
		return ""
	}
	closeParen := matchDelimSkipSpace(toks, openParen, "(", ")")
	if closeParen <= openParen {
		return ""
	}
	// ')' 之后到 '{' 之间是返回类型
	k := nextSig(toks, closeParen+1)
	if k < 0 || toks[k].Text == "{" {
		return "" // 无返回类型
	}
	// 具名返回 (x T) 简化：取括号内第一个类型；单类型直接用
	if toks[k].Text == "(" {
		rc := matchDelimSkipSpace(toks, k, "(", ")")
		if rc > k {
			inner := nextSig(toks, k+1)
			if inner >= 0 {
				second := nextSig(toks, inner+1)
				typeStart := inner
				if second < rc && isTypeStartTok(toks[second]) {
					typeStart = second // 命名返回，跳过名字
				}
				te := typeRangeEnd(toks, typeStart)
				if te > rc {
					te = rc
				}
				return exprText(toks, typeStart, te)
			}
		}
		return ""
	}
	te := typeRangeEnd(toks, k)
	return exprText(toks, k, te)
}

// ---------- 校验与改写 ----------

// validateObjectLit 校验对象字面量的字段是否符合期望 struct 结构。
// 返回该 struct 的字段类型表；校验失败返回 *objectLitError。
func validateObjectLit(lit *objectLit, expect string, structs map[string]*structInfo) (*structInfo, *objectLitError) {
	info, ok := structs[expect]
	if !ok {
		// 期望类型不是本文件已知的具名 struct → 无法校验，视为无期望类型（宽松）
		return nil, nil
	}
	// 校验每个字面量字段
	seen := map[string]bool{}
	for _, f := range lit.fields {
		ftype, exists := info.fields[f.name]
		if !exists {
			return nil, &objectLitError{pos: f.pos, msg: fmt.Sprintf("未知字段 %q（类型 %s 的字段有: %s）", f.name, expect, strings.Join(info.order, ", "))}
		}
		seen[f.name] = true
		// sig 字段（降级为 Signal.Signal[T]）的值形态由生成侧
		// （wrapSignalFieldLiterals / signalFieldPropTokens）统一保证：
		// sig 直通、字面量包 Signal.New、派生包 Signal.Computed。
		// inferValueType 无法识别这些包装调用，会误判为底层类型，故此处跳过
		// 类型校验；最终类型正确性由 Go 编译器兜底。
		if isSignalFieldType(ftype) {
			continue
		}
		// *scene.Instance 类型字段（典型是 JSX children）：值由编译器生成
		// （scene.Render(...)），inferValueType 会把其中的文本字面量误判为
		// string。这类复杂运行时对象交给 Go 编译器兜底，跳过静态类型校验。
		if isInstanceFieldType(ftype) {
			continue
		}
		// 值类型兼容性：无类型常量按类型族放宽；具类型值精确匹配
		vt := f.valType
		if vt != "" && vt != "any" && !typeCompatible(ftype, vt) {
			return nil, &objectLitError{pos: f.pos, msg: fmt.Sprintf("字段 %q 类型不匹配：期望 %s，实际 %s", f.name, ftype, vt)}
		}
	}
	// 校验缺失字段：有默认值的字段可选；sig 字段（Signal.Signal[T]）缺失时
	// 补全阶段会自动填 Signal.New(零值)，也视为可选；其余必须提供。
	for _, name := range info.order {
		if !seen[name] {
			if _, hasDefault := info.defaults[name]; hasDefault {
				continue // 可选字段，补全阶段会填默认值
			}
			if isSignalFieldType(info.fields[name]) {
				continue // sig 字段，补全阶段会填 Signal.New(零值)
			}
			return nil, &objectLitError{pos: lit.pos, msg: fmt.Sprintf("缺少字段 %q（类型 %s）", name, expect)}
		}
	}
	return info, nil
}

// isSignalFieldType 判断字段类型是否为 struct sig 字段降级后的 Signal.Signal[T]。
// 兼容带包别名（signal.Signal[T]）与注入占位名（Signal.Signal[T]）两种形态。
func isSignalFieldType(ftype string) bool {
	s := strings.TrimSpace(ftype)
	if i := strings.LastIndex(s, "."); i >= 0 {
		s = s[i+1:]
	}
	return strings.HasPrefix(s, "Signal[")
}

// isInstanceFieldType 判断字段类型是否为场景节点实例（*scene.Instance /
// scene.Instance）。这类字段的值由 JSX 编译器生成，inferValueType 无法
// 正确推断，跳过静态校验交由 Go 编译器兜底。
func isInstanceFieldType(ftype string) bool {
	s := strings.TrimSpace(ftype)
	s = strings.TrimPrefix(s, "*")
	if i := strings.LastIndex(s, "."); i >= 0 {
		s = s[i+1:]
	}
	return s == "Instance"
}

// signalZeroValueToken 返回 Signal.Signal[T] 元素类型 T 的零值 token。
// string→""、bool→false、数值类型→0、指针/切片/map/chan/interface/func→nil。
// 用于缺失 sig 字段补 Signal.New(零值)，避免 nil Signal 读 panic。
func signalZeroValueToken(ftype string, p Pos) Token {
	s := strings.TrimSpace(ftype)
	// 提取 Signal.Signal[T] 的 T（支持包名含点）
	inner := s
	if i := strings.Index(s, "["); i >= 0 {
		if j := strings.LastIndex(s, "]"); j > i {
			inner = strings.TrimSpace(s[i+1 : j])
		}
	}
	switch {
	case inner == "string":
		return tokString("", p)
	case inner == "bool":
		return tokIdent("false", p)
	case isIntegerType(inner) || isFloatType(inner) || inner == "uint" || inner == "uintptr" || inner == "byte" || inner == "rune":
		return tokIdent("0", p)
	default:
		// 指针 / 切片 / map / chan / interface / func 等引用类型零值为 nil。
		return tokIdent("nil", p)
	}
}

// typeCompatible 判断值类型 vt 能否赋给字段类型 target。
func typeCompatible(target, vt string) bool {
	if target == vt || target == "any" || vt == "any" {
		return true
	}
	// 无类型整数字面量反推为 int，可赋给整数/浮点族
	if vt == "int" {
		return isIntegerType(target) || isFloatType(target)
	}
	if vt == "float64" {
		return isFloatType(target)
	}
	if vt == "string" {
		return isStringType(target)
	}
	if vt == "bool" {
		return target == "bool"
	}
	return false
}

// collectCompContracts 收集强类型组件契约：扫描 `func Name(props T) ...`，
// 若首个参数类型 T 是本文件已知的具名 struct，则记录 Name → T。
// 供 JSX scene 转换分流：命中契约的组件生成裸对象字面量，由后续
// transformObjectLits 从签名补全并校验字段。
// 这是一个纯查询函数，不修改 token 流。
func collectCompContracts(toks []Token, structs map[string]*structInfo) map[string]string {
	out := map[string]string{}
	for i := 0; i < len(toks); i++ {
		if !toks[i].is("func") {
			continue
		}
		nameIdx := funcNameAt(toks, i)
		if nameIdx < 0 || toks[nameIdx].Kind != Ident {
			continue
		}
		open, close, ok := funcParamParens(toks, i)
		if !ok {
			continue
		}
		segs := splitTopLevelSegs(toks, open+1, close)
		if len(segs) == 0 {
			continue
		}
		// 只看首个参数；形如 `props CardProps` 或 `props *CardProps`
		seg := segs[0]
		first := nextSigIn(toks, seg[0], seg[1])
		if first < 0 || toks[first].Kind != Ident {
			continue
		}
		second := nextSigIn(toks, first+1, seg[1])
		if second < 0 {
			continue
		}
		// 支持指针类型 *CardProps
		if toks[second].Text == "*" {
			second = nextSigIn(toks, second+1, seg[1])
			if second < 0 {
				continue
			}
		}
		if toks[second].Kind != Ident {
			continue
		}
		typ := toks[second].Text
		if _, isStruct := structs[typ]; !isStruct {
			continue
		}
		out[toks[nameIdx].Text] = typ
	}
	return out
}

// transformObjectLitExpr 用于 JSX 插值这类「整个表达式就是一个对象字面量」的场景。
// 与 transformObjectLits 的区别：允许 '{' 是首个有效 token（前面没有 = / return 等前缀），
// 这是插值 { {k:v} } 的正常形态，而 detectObjectLits 的前缀判定在这里不适用。
// 其余逻辑复用 transformObjectLits——通过前置一个虚拟 '=' token 达成，变换后剔除。
func transformObjectLitExpr(in []Token) ([]Token, error) {
	// 找首个有效 token；若已是 '{'，前置虚拟 '=' 让 detectObjectLits 认可。
	first := nextSig(in, 0)
	if first >= 0 && in[first].Text == "{" && in[first].Kind == Operator {
		pre := []Token{tokOp("=", in[first].Pos)}
		aug := append(pre, in...)
		out, err := transformObjectLits(aug, nil, nil)
		if err != nil {
			return in, err
		}
		// 剔除前置的 '='（变换后它仍是第一个 token）
		if len(out) > 0 && out[0].Text == "=" && out[0].Kind == Operator {
			return out[1:], nil
		}
		return out, nil
	}
	return transformObjectLits(in, nil, nil)
}

// transformObjectLits 是对象字面量变换入口。
// 返回一个错误（带 GX 坐标）表示校验失败；成功则返回改写后的 token 流。
func transformObjectLits(in []Token, an *Analysis, b *Bindings) ([]Token, error) {
	return transformObjectLitsWithDefaults(in, an, b, nil)
}

// transformObjectLitsWithDefaults 是带 struct 字段默认值表的变换入口。
// defs 由 collectAndStripFieldDefaults 在管线早期（sig 降级前）收集，因默认值
// 表达式已从 token 流剥离，必须显式传入才能补全缺失字段。
func transformObjectLitsWithDefaults(in []Token, an *Analysis, b *Bindings, defs fieldDefaultTable) ([]Token, error) {
	return transformObjectLitsWithContracts(in, an, b, defs, nil)
}

// transformObjectLitsWithContracts 额外接受一张「外部 struct 字段表」（来自同包
// 兄弟文件的 PackageContracts）。逐文件 build 时，跨文件组件调用 <Popover/> 命中
// struct 契约后生成为裸对象字面量 Popover({...})，其 PopoverProps 定义不在本文件，
// collectStructTypes(in) 看不到——必须把兄弟文件扫描到的 struct 表并入，才能补全
// 成 Popover(PopoverProps{...}) 并校验字段。extraStructs 为 nil 时行为零变化。
func transformObjectLitsWithContracts(in []Token, an *Analysis, b *Bindings, defs fieldDefaultTable, extraStructs map[string]*structInfo) ([]Token, error) {
	structs := collectStructTypes(in)
	attachFieldDefaults(structs, defs)
	for name, info := range extraStructs {
		if _, exists := structs[name]; !exists {
			structs[name] = info
		}
	}
	out := append([]Token(nil), in...)

	// 迭代处理：每轮只替换「叶子」对象字面量（内部不含其他对象字面量）。
	// 内层先变成 struct{...}{...}，外层随后处理时其字段值已是合法 Go 类型文本，
	// 从而正确支持嵌套对象字面量。
	for {
		lits := detectObjectLits(out)
		if len(lits) == 0 {
			break
		}
		leaves := leafObjectLits(lits)
		if len(leaves) == 0 {
			break
		}

		type repl struct {
			from, to int
			toks     []Token
		}
		var reps []repl
		for _, lit := range leaves {
			for j := range lit.fields {
				lit.fields[j].valType = inferValueType(out, lit.fields[j].valFrom, lit.fields[j].valTo, b)
			}
			lit.expectTyp = resolveExpectType(out, &lit, an, structs, b)

			var typeText string
			var info *structInfo // 本文件具名 struct 的字段信息（供缺省字段补全）
			// 指针期望类型（如组件参数 *CardProps）：剥 '*' 做字段校验，补全时生成
			// &T{...}（*T{} 不是合法字面量语法）。否则指针 props 会回退匿名 struct，
			// 与 *T 参数类型不匹配，编译失败（第七轮 §6a）。
			ptrPrefix := ""
			expectForValidate := lit.expectTyp
			if strings.HasPrefix(expectForValidate, "*") {
				expectForValidate = strings.TrimSpace(strings.TrimPrefix(expectForValidate, "*"))
				ptrPrefix = "&"
			}
			if lit.expectTyp != "" {
				var oerr *objectLitError
				info, oerr = validateObjectLit(&lit, expectForValidate, structs)
				if oerr != nil {
					return nil, oerr
				}
				if info != nil {
					typeText = ptrPrefix + expectForValidate // 本文件具名 struct：省略类型名，用期望类型补全
				} else if strings.Contains(lit.expectTyp, ".") {
					// 外部包 selector 类型（如 app.windowConfig）：本文件无 struct 定义、
					// 无法做字段校验，但该期望类型来自已知 runtime 签名，是合法具名类型，
					// 直接用它补全（生成 app.windowConfig{...}，后续 transformExternal 还原大写）。
					// 字段正确性交给 Go 编译器；不降级匿名 struct（否则与具名参数类型不匹配）。
					typeText = lit.expectTyp
				} else {
					typeText = buildAnonymousStructType(out, lit.open, lit.close, b)
				}
			} else {
				typeText = buildAnonymousStructType(out, lit.open, lit.close, b)
			}

			// 省略类型名的取址字面量 &{...}：补全已生成 '&T{...}'（typeText 含
			// ptrPrefix '&'），而源码里的 '&' 前缀在 lit.open 之前、不在原替换区间
			// [lit.open, close] 内。把它纳入替换区间，避免生成 '&&T{...}'（P2-1）。
			replFrom := lit.open
			if pp := prevSig(out, lit.open-1); pp >= 0 && out[pp].Text == "&" && strings.HasPrefix(typeText, "&") {
				replFrom = pp
			}
			p := lit.pos
			// 调用方显式写了哪些字段（用于 applyDefaults mask 与补全跳过）。
			var seenFields = map[string]bool{}
			for _, f := range lit.fields {
				seenFields[f.name] = true
			}
			// 该 struct 的普通默认字段位分配（有此类字段才非 nil）。sig 字段保持
			// 现状在调用点内联，不进 applyDefaults、不占 mask 位。
			var lay *applyDefaultLayout
			if info != nil {
				lay = buildApplyDefaultLayout(info)
			}

			// 类型前缀：info 已知时统一用不含 '&' 的 expectForValidate，& 单独放
			// 最外层（配合 applyDefaults 包装，函数参数是值类型）。info 未知时
			// 沿用 typeText（可能是匿名 struct 或外部包 selector，保持原行为）。
			typePart := typeText
			if info != nil {
				typePart = expectForValidate
			}
			var toks []Token
			toks = append(toks, New(typePart).AllTokens()...)
			for k := range toks {
				toks[k].Pos = p
				toks[k].IsGen = true
			}
			if len(toks) > 0 && toks[len(toks)-1].Kind == EOF {
				toks = toks[:len(toks)-1]
			}
			toks = append(toks, tokOp("{", p))
			for k := lit.open + 1; k < lit.close; k++ {
				toks = append(toks, out[k])
			}
			// 补全缺失的可选字段：按 struct 声明顺序。
			// - sig 字段：照旧内联 Signal.New（有默认值用它，无默认值用零值），保保鲜。
			// - 普通默认字段：不内联，交给 applyDefaults 函数按 mask 补（overflow 时
			//   回退内联，避免默认值丢失）。
			// 仅对本文件具名 struct（info != nil）补全；外部包类型字段结构未知，跳过。
			if info != nil {
				for _, fname := range info.order {
					if seenFields[fname] {
						continue
					}
					fd, hasDefault := info.defaults[fname]
					var val []Token
					if hasDefault && fd.isSig {
						val = fd.valueTokens(p)
					} else if hasDefault && !fd.isSig {
						if lay == nil || lay.overflow {
							val = fd.valueTokens(p) // 回退：无 applyDefaults 时仍内联
						} else {
							continue // 交给 applyDefaults 函数
						}
					} else if isSignalFieldType(info.fields[fname]) {
						// 缺失的 sig 字段无显式默认值：必须补一个持有零值的 Signal，
						// 否则字段是 nil Signal，组件内 props.field() 读时 panic。
						// 语义对应旧 getter-map 的「缺失 key 返回零值 getter」。
						val = signalNewCall(signalZeroValueToken(info.fields[fname], p))
					} else {
						continue // 普通字段零值由 Go struct 默认提供
					}
					toks = append(toks, tokIdent(fname, p), tokOp(":", p))
					toks = append(toks, val...)
					toks = append(toks, tokOp(",", p))
				}
			}
			toks = append(toks, tokOp("}", p))

			// 包裹 applyDefaults：genD<Type>(<Type>{...}, mask)。
			// mask 由调用方显式赋值的普通默认字段决定：显式赋值（含空串/零值）置位，
			// 函数跳过该字段、保留显式值。指针 props 的 '&' 放最外层。
			if info != nil && lay != nil && !lay.overflow {
				mask := lay.assignedMask(seenFields)
				wrapped := []Token{}
				if ptrPrefix != "" {
					wrapped = append(wrapped, tokOp("&", p))
				}
				wrapped = append(wrapped, tokIdent(lay.funcName(), p), tokOp("(", p))
				wrapped = append(wrapped, toks...)
				wrapped = append(wrapped, tokOp(",", p))
				wrapped = append(wrapped, tokNumber(strconv.FormatUint(mask, 10), p))
				wrapped = append(wrapped, tokOp(")", p))
				toks = wrapped
			} else if info != nil && ptrPrefix != "" {
				// 无 applyDefaults 但期望类型是指针：把 '&' 补回最外层。
				toks = append([]Token{tokOp("&", p)}, toks...)
			}
			reps = append(reps, repl{from: replFrom, to: lit.close + 1, toks: toks})
		}

		// 从后往前替换，避免下标漂移
		for k := len(reps) - 1; k >= 0; k-- {
			r := reps[k]
			out = replaceRange(out, r.from, r.to, r.toks)
		}
	}
	return out, nil
}

// leafObjectLits 返回不包含其他对象字面量的最内层字面量集合。
func leafObjectLits(lits []objectLit) []objectLit {
	var out []objectLit
	for i, l := range lits {
		contains := false
		for j, m := range lits {
			if i == j {
				continue
			}
			if m.open > l.open && m.close < l.close {
				contains = true
				break
			}
		}
		if !contains {
			out = append(out, l)
		}
	}
	return out
}

// adaptPtrCompositeArgs 为「显式写了类型名的具名字面量实参」补齐取址符：
// 当函数形参期望 *T，而实参写作 T{...}（如 Card(CardProps{name: n})）时，
// Go 不接受值到指针的隐式转换。省略类型名的写法 Card({name: n}) 已由
// transformObjectLits 的 ptrPrefix 处理；这里补上显式类型名这一形态（P2-3）。
//
// 仅在「期望类型明确为 *T 且实参类型名恰为 T」时插入 '&'，其余情况一律不动，
// 避免改变用户意图。调用时机：transformObjectLits 之后（期望类型推断就绪）。
func adaptPtrCompositeArgs(in []Token, an *Analysis, b *Bindings) []Token {
	var insertAt []int // 在这些下标前插入 '&'
	for i := 0; i < len(in)-1; i++ {
		t := in[i]
		if t.Kind != Ident || isGoKeyword(t.Text) {
			continue
		}
		// 类型名后紧跟 '{'（具名复合字面量起点）；排除 pkg.T{...} 的 selector。
		open := nextSig(in, i+1)
		if open < 0 || in[open].Text != "{" {
			continue
		}
		if p := prevSig(in, i-1); p >= 0 && in[p].Text == "." {
			continue
		}
		// 已经带 & 前缀（&T{...}）→ 不重复补。
		if p := prevSig(in, i-1); p >= 0 && in[p].Text == "&" {
			continue
		}
		// 期望类型（从 '{' 位置反查调用实参类型）须为 *T，且 T 等于字面量类型名。
		expect := inferArgExpectType(in, open, an, b)
		if !strings.HasPrefix(expect, "*") {
			continue
		}
		elem := strings.TrimSpace(strings.TrimPrefix(expect, "*"))
		if elem != t.Text {
			continue
		}
		insertAt = append(insertAt, i)
	}
	if len(insertAt) == 0 {
		return in
	}
	out := make([]Token, 0, len(in)+len(insertAt))
	ins := 0
	for i := 0; i < len(in); i++ {
		if ins < len(insertAt) && insertAt[ins] == i {
			out = append(out, tokOp("&", in[i].Pos))
			ins++
		}
		out = append(out, in[i])
	}
	return out
}
