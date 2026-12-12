package compiler

// sigfacts.go — sig 字段判据的单一事实来源（Oracle）。
//
// 背景：旧管线所有 sig 字段读写判定都收敛在 signalFieldTable + Bindings +
// resolveSignalChainEx 这一套判据上——沿 selector 链逐段传播 receiver 真实
// 类型，按 (receiver 类型, 字段名) 查表判定，判不出就保守不补。
//
// 新管线（frontast）此前在 AST 上用一堆局部启发式（名字匹配 + 字符串裁剪 +
// protect* 补丁）重新逼近这套判据，导致同名普通字段/遮蔽形参/map key 等被
// 反复误判、越修越膨胀。
//
// 本文件把旧判据导出为「按 Pos.Offset 索引的事实表」，让 frontast 的叶子
// 改写只查表、不再自己猜类型。判据仍只有 compiler 一份，两边天然同源。
//
// 关键不变量：AnalyzeSigFacts 在**原始 token 流**上跑（与 Bind 的要求一致），
// 产出的 offset 与 frontast 叶子的 Tok.Pos.Offset 同源，可直接查表。

// SigFacts 是 sig 字段判据事实表，按源码字节偏移（Pos.Offset）索引。
type SigFacts struct {
	// HasSigFields 是否存在 sig 字段声明。为 false 时所有读写改写都可跳过。
	HasSigFields bool

	// FieldSegs: sig 字段段的字段 token Pos.Offset → 该字段的元素类型 T。
	// 出现在这里的 offset 表示：编译器判据认定该位置的标识符是一条 selector 链上
	// 的 sig 字段段，读时需补 ()。类型 T 供构造点 Signal.Computed 包装用。
	FieldSegs map[int]string

	// DeclFields: sig 字段名 → 原始类型文本（来自 `sig name TYPE` 的 TYPE）。
	// 供 frontast 建 sigFields 表、字段声明降级用。
	DeclFields map[string]string

	// AllFieldTypes: 类型名 → 字段名 → 声明类型文本（含普通字段）。
	// 即 signalFieldTable.all，供需要沿链传播/查普通字段的场合使用。
	AllFieldTypes map[string]map[string]string
}

// IsSigSeg 判断 offset 处的标识符是否是判据认定的 sig 字段段。
func (f *SigFacts) IsSigSeg(offset int) bool {
	if f == nil {
		return false
	}
	_, ok := f.FieldSegs[offset]
	return ok
}

// SegType 返回 offset 处 sig 字段段的元素类型 T；非 sig 段返回空串。
func (f *SigFacts) SegType(offset int) string {
	if f == nil {
		return ""
	}
	return f.FieldSegs[offset]
}

// AnalyzeSigFacts 在原始 token 流上跑统一 sig 判据，产出按 Pos.Offset 索引的
// 事实表。它复用 compiler 主管线完全相同的判据函数，保证 frontast 与 compiler
// 对「某个 selector 读是不是 sig 字段」的判断同源。
//
// 遍历每个标识符起点调用 resolveSignalChainEx（skipCalls=true），把链上所有
// sig 段的下标换算成 Pos.Offset 记入 FieldSegs。写目标段（赋值左侧）也在
// FieldSegs 中——它同样是 sig 字段，只是 frontast 改写时按写语义消费。
func AnalyzeSigFacts(src string) *SigFacts {
	return AnalyzeSigFactsTokens(New(src).AllTokens())
}

// AnalyzeSigFactsTokens 是 AnalyzeSigFacts 的 token 流变体。frontast 从树的叶子
// Tok 重建原始 token 流后调用本函数，判据与 compiler 主管线同源。
func AnalyzeSigFactsTokens(toks []Token) *SigFacts {
	decls := collectSignalFieldDecls(toks)
	tbl := buildSignalFieldTable(toks, decls)
	f := &SigFacts{
		FieldSegs:     map[int]string{},
		DeclFields:    map[string]string{},
		AllFieldTypes: tbl.all,
		HasSigFields:  tbl.hasSignalFields(),
	}
	for _, d := range decls {
		f.DeclFields[d.field] = d.typeText
	}
	if !tbl.hasSignalFields() {
		return f
	}
	b := Bind(toks)
	for i := 0; i < len(toks); i++ {
		if toks[i].Kind != Ident || isGoKeyword(toks[i].Text) {
			continue
		}
		chain, ok := resolveSignalChainEx(toks, i, toks[i].Pos, b, tbl, 0, true)
		if !ok || len(chain.segs) == 0 {
			continue
		}
		for _, k := range chain.segs {
			if k < 0 || k >= len(toks) {
				continue
			}
			t := ""
			if k == chain.tailIdx {
				t = chain.tailElementType(tbl)
			}
			f.FieldSegs[toks[k].Pos.Offset] = t
		}
	}
	return f
}
