package compiler

// applydefaults.go — struct 普通字段默认值的集中生成（applyDefaults + bitmask）。
//
// 动机：字段默认值多时，每个对象字面量都重复内联 `Field: default`，生成代码
// 体积随「调用点数 × 默认字段数」膨胀。改为每个 struct 只生成一次
//
//	func genD<Type>(a <Type>, assigned uint64) <Type> {
//	    if assigned&(uint64(1)<<i) == 0 { a.Field = <default> }
//	    return a
//	}
//
// 调用点把 <Type>{...} 包成 genD<Type>(<Type>{...}, mask)；mask 的
// 第 i 位为 1 表示调用方显式赋了该字段，函数跳过、保留显式值（含显式零值/空串）。
//
// 边界：
//   - 只接管「有默认值的普通值类型字段」。sig 字段保持现状在调用点内联
//     Signal.New（需要保鲜 signal 对象，无法用零值判断）。
//   - bit 按 struct 字段声明顺序分配给普通默认字段，调用点与函数生成同源
//     （buildApplyDefaultLayout），保证位号一致。
//   - 普通默认字段 <=5 个时不生成函数，回退调用点内联（小数量下更快更小）；
//     >5 个才集中成函数。> 64 个返回错误（uint64 装不下）。
//   - 函数名带 genD 前缀 + 类型名；生成前扫描顶层声明，撞名报错，
//     不静默改名（避免调用点失配）。
//   - 函数只在 struct 定义所在文件生成（inject 时对 collectStructTypes 的结果
//     取交集）；跨文件调用点经 PackageContracts 只生成调用、不生成定义。

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

const applyDefaultsFuncPrefix = "genD"
const maxApplyDefaultBits = 64

// minApplyDefaultFields 是改用集中函数的最少普通默认字段数。
// 少于此阈值（即 <=5 个）时回退到调用点内联：实测小字段数下函数调用
// 开销与固定函数体比内联更慢、产物也更大；字段多时集中函数才省体积。
const minApplyDefaultFields = 6

// applyDefaultSlot 是一个「有默认值的普通字段」及其 mask 位号。
type applyDefaultSlot struct {
	name string
	bit  int
	def  *fieldDefault
}

// applyDefaultLayout 是一个 struct 的普通默认字段位分配。
type applyDefaultLayout struct {
	typeName string
	fields   []applyDefaultSlot
	overflow bool // 普通默认字段 > 64，无法用 uint64 编码
}

// buildApplyDefaultLayout 从 structInfo 的字段声明顺序构建位分配。
// 只对「有默认值的非 sig 字段」分配位；无此类字段返回 nil（该 struct 不生成函数）。
func buildApplyDefaultLayout(info *structInfo) *applyDefaultLayout {
	if info == nil {
		return nil
	}
	lay := &applyDefaultLayout{typeName: info.name}
	for _, fname := range info.order {
		fd := info.defaults[fname]
		if fd == nil || fd.isSig {
			continue
		}
		if len(lay.fields) >= maxApplyDefaultBits {
			lay.overflow = true
			break
		}
		lay.fields = append(lay.fields, applyDefaultSlot{name: fname, bit: len(lay.fields), def: fd})
	}
	if lay.overflow {
		return lay // 留给上层报错（uint64 装不下）
	}
	// 字段少时集中函数的固定开销不划算：返回 nil 让调用点走内联、
	// inject 不生成函数。两处都按 lay==nil 分流，天然一致。
	if len(lay.fields) < minApplyDefaultFields {
		return nil
	}
	return lay
}

// assignedMask 计算「显式赋值的普通默认字段」对应的 mask。
func (l *applyDefaultLayout) assignedMask(seen map[string]bool) uint64 {
	var m uint64
	if l == nil {
		return 0
	}
	for _, slot := range l.fields {
		if seen[slot.name] {
			m |= uint64(1) << uint(slot.bit)
		}
	}
	return m
}

// funcName 返回该 layout 对应的 applyDefaults 函数名。
func (l *applyDefaultLayout) funcName() string {
	return applyDefaultsFuncPrefix + l.typeName
}

// tokensToSource 把 token 序列拼回源码文本（保留原 Space token，跳过 Skip）。
// 默认值 token 来自 cleanDefaultTokens，含原始间隔，直接拼即可还原表达式。
func tokensToSource(ts []Token) string {
	var b strings.Builder
	for _, t := range ts {
		if t.Skip || t.Kind == EOF {
			continue
		}
		b.WriteString(t.Text)
	}
	return strings.TrimSpace(b.String())
}

// genApplyDefaultFuncSource 生成单个 applyDefaults 函数的源码文本。
func genApplyDefaultFuncSource(l *applyDefaultLayout) string {
	var b strings.Builder
	fmt.Fprintf(&b, "func %s(a %s, assigned uint64) %s {\n", l.funcName(), l.typeName, l.typeName)
	for _, slot := range l.fields {
		def := tokensToSource(slot.def.valueTokens(Pos{}))
		fmt.Fprintf(&b, "if assigned&(uint64(1)<<%d) == 0 { a.%s = %s }\n", slot.bit, slot.name, def)
	}
	b.WriteString("return a\n}\n")
	return b.String()
}

// collectTopLevelNames 收集 token 流里所有顶层/局部声明名（func/type/var/const），
// 用于 applyDefaults 函数名的撞名检测。保守收集（含函数内 var）无害。
func collectTopLevelNames(toks []Token) map[string]bool {
	names := map[string]bool{}
	for i := 0; i < len(toks); i++ {
		switch toks[i].Text {
		case "func", "type", "var", "const":
			j := nextSig(toks, i+1)
			if j >= 0 && toks[j].Kind == Ident {
				names[toks[j].Text] = true
			}
		}
	}
	return names
}

// injectApplyDefaultFuncs 为本文件定义的、带普通默认字段的 struct 生成
// applyDefaults 函数，插到 EOF 之前。只在定义文件生成：struct 集合取自
// collectStructTypes(toks)，跨文件契约带来的 struct 不在此列。
func injectApplyDefaultFuncs(toks []Token, defs fieldDefaultTable) ([]Token, error) {
	structs := collectStructTypes(toks)
	attachFieldDefaults(structs, defs)
	existing := collectTopLevelNames(toks)

	// 稳定顺序生成，保证产物可复现。
	names := make([]string, 0, len(structs))
	for name := range structs {
		names = append(names, name)
	}
	sort.Strings(names)

	var generated []Token
	for _, name := range names {
		lay := buildApplyDefaultLayout(structs[name])
		if lay == nil {
			continue
		}
		if lay.overflow {
			return nil, fmt.Errorf("struct %s 的带默认值普通字段超过 %d 个，applyDefaults bitmask 无法容纳", name, maxApplyDefaultBits)
		}
		if existing[lay.funcName()] {
			return nil, fmt.Errorf("applyDefaults 函数名 %s 与已有声明重名", lay.funcName())
		}
		src := genApplyDefaultFuncSource(lay)
		ftoks := New(src).AllTokens()
		for i := range ftoks {
			ftoks[i].IsGen = true
			ftoks[i].Skip = false
		}
		if len(ftoks) > 0 && ftoks[len(ftoks)-1].Kind == EOF {
			ftoks = ftoks[:len(ftoks)-1]
		}
		generated = append(generated, ftoks...)
		existing[lay.funcName()] = true
	}
	if len(generated) == 0 {
		return toks, nil
	}

	out := append([]Token(nil), toks...)
	eof := -1
	for i := len(out) - 1; i >= 0; i-- {
		if out[i].Kind == EOF {
			eof = i
			break
		}
	}
	if eof < 0 {
		return append(out, generated...), nil
	}
	nl := Token{Kind: Newline, Text: "\n", IsGen: true}
	merged := make([]Token, 0, len(out)+len(generated)+2)
	merged = append(merged, out[:eof]...)
	merged = append(merged, nl)
	merged = append(merged, generated...)
	merged = append(merged, out[eof:]...)
	return merged, nil
}

// wrapNamedCompositeWithDefaults 为源码手写的具名复合字面量 `Type{...}` 包裹
// applyDefaults 调用：genDType(Type{...}, mask)。
//
// 背景：detectObjectLits 只把「裸对象字面量 `{...}`」纳入对象字面量变换
// （要求 `{` 前是表达式起始前缀，如 `=`/`,`/`(`/return）。源码手写的具名复合
// 字面量 `Style{Border: 9}` 的 `{` 前是类型名 `Style`，不满足前缀判定，因此
// 绕过了 transformObjectLits 的普通字段默认值补全与 genD 包裹——结果是具名
// 字面量的普通默认字段（有 default、非 sig）不会被应用。
//
// 本 pass 补齐这一形态：对「本文件定义且有 applyDefaultLayout（普通默认字段
// 超过阈值）」的 struct，扫描其源码具名字面量，按调用点显式赋值的字段算 mask，
// 包裹成 genDType(Type{...}, mask)。与裸字面量走同一套 layout/mask/funcName，
// 保证语义一致。
//
// 边界：
//   - 只处理源码 token（IsGen=false）：objectlit 补全裸字面量生成的 Type 是
//     IsGen=true，天然跳过，避免重复包裹；包裹后把 Type token 标记为 IsGen，
//     使本 pass 幂等（可在管线多处调用）。
//   - 排除 selector（pkg.Type{}）、内建类型、非 struct 类型名。
//   - mask 只统计普通默认字段（sig 字段由 buildApplyDefaultLayout 排除）。
//   - 期望类型为 *T 时把 '&' 放 genD 包裹最外层（函数参数是值类型）。
func wrapNamedCompositeWithDefaults(toks []Token, an *Analysis, b *Bindings, defs fieldDefaultTable) []Token {
	structs := collectStructTypes(toks)
	attachFieldDefaults(structs, defs)

	// 所有带默认值的 struct 都要在此补齐具名字面量的缺失字段：
	// - sig 默认值与 ≤5 个普通默认值：在调用点内联（规范 §11.1/§11.2）；
	// - >5 个普通默认值：由 genD 函数集中应用（lay != nil）。
	// 原先只为后者建 layout，导致 `B{}` 这类具名字面量把前者整段漏掉。
	completable := make(map[string]*structInfo)
	lays := make(map[string]*applyDefaultLayout)
	for name, info := range structs {
		if len(info.defaults) > 0 {
			completable[name] = info
		}
		lay := buildApplyDefaultLayout(info)
		if lay != nil && !lay.overflow {
			lays[name] = lay
		}
	}
	if len(completable) == 0 {
		return toks
	}

	type namedRepl struct {
		from, to int
		toks     []Token
	}
	var reps []namedRepl
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.Kind != Ident || t.IsGen || isGoKeyword(t.Text) {
			continue
		}
		info, ok := completable[t.Text]
		if !ok {
			continue
		}
		lay := lays[t.Text] // 可能为 nil（只有 sig / ≤5 普通默认值）
		// 排除 pkg.Type{} 的 selector 形态。
		if p := prevSig(toks, i-1); p >= 0 && toks[p].Text == "." {
			continue
		}
		// 类型名后必须紧跟 '{'。
		open := nextSig(toks, i+1)
		if open < 0 || toks[open].Text != "{" {
			continue
		}
		close := matchDelimSkipSpace(toks, open, "{", "}")
		if close <= open || close >= len(toks) {
			continue
		}
		// 计算调用点显式赋值的普通默认字段 mask。
		seen := map[string]bool{}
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
			ni := nextSigIn(toks, seg[0], colonIdx)
			if ni < 0 || toks[ni].Kind != Ident {
				continue
			}
			seen[toks[ni].Text] = true
		}
		// 期望 *T 时把 '&' 放最外层（genD 参数是值类型，返回后再取址）。
		ptrPrefix := ""
		if expect := inferArgExpectType(toks, open, an, b); strings.HasPrefix(expect, "*") {
			if strings.TrimSpace(strings.TrimPrefix(expect, "*")) == t.Text {
				ptrPrefix = "&"
			}
		}

		p := t.Pos
		// 复制原 `Type{...}`，把类型名标记为 IsGen 保证本 pass 幂等。
		body := make([]Token, 0, close-i+8)
		typeTok := toks[i]
		typeTok.IsGen = true
		body = append(body, typeTok)
		body = append(body, toks[open:close]...) // '{' 与原有字段
		// 内联缺失的默认值字段（与裸对象字面量 transformObjectLits 同语义）。
		// 普通默认字段若有 genD 集中应用则跳过，避免两处重复补。
		for _, fname := range info.order {
			if seen[fname] {
				continue
			}
			fd, hasDefault := info.defaults[fname]
			if !hasDefault {
				continue
			}
			if !fd.isSig && lay != nil {
				continue // 交给 genD 函数按 mask 补
			}
			body = append(body, tokIdent(fname, p), tokOp(":", p))
			body = append(body, fd.valueTokens(p)...)
			body = append(body, tokOp(",", p))
		}
		body = append(body, toks[close]) // '}'

		wrapped := make([]Token, 0, len(body)+6)
		if ptrPrefix != "" {
			wrapped = append(wrapped, tokOp("&", p))
		}
		if lay != nil {
			mask := lay.assignedMask(seen)
			wrapped = append(wrapped, tokIdent(lay.funcName(), p), tokOp("(", p))
			wrapped = append(wrapped, body...)
			wrapped = append(wrapped, tokOp(",", p))
			wrapped = append(wrapped, tokNumber(strconv.FormatUint(mask, 10), p))
			wrapped = append(wrapped, tokOp(")", p))
		} else {
			wrapped = append(wrapped, body...)
		}
		reps = append(reps, namedRepl{from: i, to: close + 1, toks: wrapped})
		i = close // 跳过已处理区间
	}
	if len(reps) == 0 {
		return toks
	}
	out := append([]Token(nil), toks...)
	for k := len(reps) - 1; k >= 0; k-- {
		r := reps[k]
		out = append(out[:r.from], append(r.toks, out[r.to:]...)...)
	}
	return out
}
