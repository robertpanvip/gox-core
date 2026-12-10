package compiler

import (
	"fmt"
	"strconv"
	"strings"
)

// signalfields.go — struct sig 字段（语言特性）。
//
// GX 写法：
//
//	type CardProps struct {
//	    sig name string   // 响应式字段：编译器生成 getter 字段
//	    age int              // 普通字段
//	}
//
// 降级为 Go：
//
//	type CardProps struct {
//	    name Signal.Signal[string]  // getter 字段：无参调用读，带参调用写
//	    age  int
//	}
//
// 配套读写改写（持有该 struct 类型的地方）：
//
//	p := CardProps{name: Signal.New("x")}  // 对象字面量里 sig 字段自动包 Signal.New
//	println(p.name())                      // 读：p.name → p.name()
//	p.name("y")                            // 写：p.name = "y" → p.name("y")
//
// 这样字段值可由外部 Signal 驱动，组件/持有者读到的是实时值而非一次性快照。
//
// 关键点：降级必须在 Bind（绑定表构建）之前完成——否则 struct 里的 `sig`
// 关键字会被局部 sig 逻辑误判为 `sig name = expr` 声明（旧行为生成非法
// 的 `var name any string`）。降级后所有下游（Bindings/scope/objectlit/pub/
// external）看到的都是标准 Go 的 `Signal.Signal[T]` 字段，天然享受既有保护。
//
// ============================================================================
// sig 字段构造值 / JSX sig prop 的档位表（本文件是单一事实来源）
// ============================================================================
// Signal[T] = func(...T) T，读写一体。生成物必须满足：读登记依赖、写真正生效。
// 凡是「忽略参数的 func(...T) T」都不是合法 sig——这是分档的硬判据。
// 值表达式 E（sig 字段的值 / sig prop 的值）按来源分档：
//
//  档1 透传  E 本身是 sig（变量/字段/链读）        → 传 getter 本身，零开销
//           （链中间含 sig 段时走读写合一 lambda，见 signalChainGetter）；
//  档2 字面量 E 是常量（数字/字符串/bool/nil）        → Signal.New(E)，可写、不缓存依赖；
//  档3 构造  E 是复合字面量构造（如 Leaf{v:"a"}）     → Signal.New(E)，一次构造、可写、可响应；
//  档4 派生  E 含 sig 读（如 p.a + p.b）           → Signal.Computed(func() T { return E })，
//           登记依赖，只读（Computed 语义本就只读）；
//  档5 裸变量 E 是单个普通变量/字段（如 v、q.title）  → Signal.LockedGetterShared(key,get,set)：
//           get 读跟随 E 最新值、set 写落回 E；按 E 根标识符的声明位置生成 key，
//           同一变量的所有 getter 在运行时共享一把互斥锁，既消除无锁捕获变量的
//           竞态（第十轮 P1-2），也消除多字段/多实例各持一把锁彼此不互斥的竞态
//           （第十一轮 N-3）。响应式以运行时为准：经由该 getter 的读建立依赖、
//           写通知订阅者（值变化才通知）；绕过 getter 直接读写 E 不进入依赖图，
//           这类 source 变量在别处被直接写入时仍需用户自行同步。
//  档6 其它  普通表达式（无 sig 读、非上述形态）    → Signal.New(E) 快照，绝不生成
//           忽略参数的假 sig。
//
// 实现入口：手写构造 wrapLitSeg → buildSignalFieldValue；JSX signalFieldPropTokens
// 先判透传/字面量，其余交 buildSignalFieldValue。两处共用同一分档，杜绝判据分裂。

// signalFieldTable 记录 struct 字段元数据，供所有「sig 字段读」判定共用
// （第八轮主线：统一判据入口）。两张表：
//   - sig：type → sig 字段名 → 字段类型文本（如 "string"），供 JSX props
//     生成 Signal.Computed(func() T {...}) 及判断"是否 sig 字段"；
//   - all：type → 所有字段名 → 字段类型文本（含普通字段），供链式 selector
//     沿链传播 receiver 类型——判断 t.mid.in.v 时逐级求 mid/in 的类型，
//     最终用 v 的直接 receiver 类型查 sig，取代按字段名全局猜测（P1-3）。
type signalFieldTable struct {
	sig map[string]map[string]string
	all map[string]map[string]string
}

// signalFieldDecl 描述一处 `sig name TYPE` 字段声明在 token 流中的位置。
type signalFieldDecl struct {
	typeName string // struct 类型名
	field    string // 字段名
	typeText string // 字段类型文本（如 "string"），JSX Computed 包装需要
	sigIdx   int    // `sig` token 下标
	nameIdx  int    // 字段名 token 下标
	typeFrom int    // 类型起始下标
	typeTo   int    // 类型结束下标（开区间）
}

// skipTypeParams 跳过类型名之后可选的泛型参数列表 `[T any, U comparable]`，
// 返回其后第一个有效 token 下标（通常指向 `struct`）。非泛型声明原样返回
// nextSig(from)。这样 `type Box[T any] struct{...}` 与 `type Box struct{...}`
// 都能被 sig 字段收集逻辑识别。
func skipTypeParams(toks []Token, from int) int {
	k := nextSig(toks, from)
	if k < 0 || toks[k].Text != "[" {
		return k
	}
	closeIdx := matchDelimSkipSpace(toks, k, "[", "]")
	if closeIdx <= k {
		return k // 未闭合：交下游 Go 报错，不在此处吞掉
	}
	return nextSig(toks, closeIdx+1)
}

// collectSignalFieldDecls 扫描原始 token 流里的 `type X struct { ... }`，
// 找出其中形如 `sig name TYPE` 的字段声明。
//
// 用 splitStructFields 切字段段（换行/分号分隔），每段首 token 是 `sig`
// 且第二个有效 token 是标识符（字段名）、其后是类型，即识别为 sig 字段。
func collectSignalFieldDecls(toks []Token) []signalFieldDecl {
	var out []signalFieldDecl
	for i := 0; i < len(toks); i++ {
		if !toks[i].is("type") {
			continue
		}
		j := nextSig(toks, i+1)
		if j < 0 || toks[j].Kind != Ident || isGoKeyword(toks[j].Text) {
			continue
		}
		typeName := toks[j].Text
		k := skipTypeParams(toks, j+1) // 兼容 `type X[T any] struct{...}`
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
		for _, seg := range splitStructFields(toks, open+1, close) {
			first := nextSigIn(toks, seg[0], seg[1])
			if first < 0 || !toks[first].is("sig") {
				continue
			}
			nameIdx := nextSigIn(toks, first+1, seg[1])
			if nameIdx < 0 || toks[nameIdx].Kind != Ident || isGoKeyword(toks[nameIdx].Text) {
				continue
			}
			typeFrom := nextSigIn(toks, nameIdx+1, seg[1])
			if typeFrom < 0 {
				continue // `sig name` 无类型：不降级，交 Go 报错
			}
			typeTo := typeRangeEndIn(toks, typeFrom, seg[1])
			if typeTo <= typeFrom {
				continue
			}
			out = append(out, signalFieldDecl{
				typeName: typeName,
				field:    toks[nameIdx].Text,
				typeText: exprText(toks, typeFrom, typeTo),
				sigIdx:   first,
				nameIdx:  nameIdx,
				typeFrom: typeFrom,
				typeTo:   typeTo,
			})
		}
	}
	return out
}

// typeRangeEndIn 在 [start, limit) 内求类型 token 区间的结束下标。
// 复用 typeRangeEnd 的括号/泛型层次判断，再把结果夹到 limit 内。
func typeRangeEndIn(toks []Token, start, limit int) int {
	end := typeRangeEnd(toks, start)
	if end > limit {
		end = limit
	}
	return end
}

// buildSignalFieldTable 从 token 流构建字段元数据表：sig（sig 字段）+ all（所有字段类型）。
// all 表从每个 `type X struct {...}` 的全部字段收集，用于链式 selector 沿链传播类型。
func buildSignalFieldTable(toks []Token, decls []signalFieldDecl) signalFieldTable {
	tbl := signalFieldTable{
		sig: map[string]map[string]string{},
		all: map[string]map[string]string{},
	}
	for _, d := range decls {
		if tbl.sig[d.typeName] == nil {
			tbl.sig[d.typeName] = map[string]string{}
		}
		tbl.sig[d.typeName][d.field] = d.typeText
	}
	// 收集所有 struct 字段类型（含普通字段）。sig 字段降级后类型是
	// Signal.Signal[T]，普通字段是其声明类型——沿链传播时据此逐级求 receiver 类型。
	for i := 0; i < len(toks); i++ {
		if !toks[i].is("type") {
			continue
		}
		tn := nextSig(toks, i+1)
		if tn < 0 || toks[tn].Kind != Ident {
			continue
		}
		sk := skipTypeParams(toks, tn+1) // 兼容 `type X[T any] struct{...}`
		if sk < 0 || !toks[sk].is("struct") {
			continue
		}
		open := nextSig(toks, sk+1)
		if open < 0 || toks[open].Text != "{" {
			continue
		}
		close := matchDelimSkipSpace(toks, open, "{", "}")
		if close <= open {
			continue
		}
		typeName := toks[tn].Text
		if tbl.all[typeName] == nil {
			tbl.all[typeName] = map[string]string{}
		}
		for _, seg := range splitStructFields(toks, open+1, close) {
			first := nextSigIn(toks, seg[0], seg[1])
			if first < 0 || toks[first].Kind != Ident || isGoKeyword(toks[first].Text) {
				continue
			}
			if toks[first].is("sig") {
				first = nextSigIn(toks, first+1, seg[1])
				if first < 0 || toks[first].Kind != Ident {
					continue
				}
			}
			field := toks[first].Text
			tf := nextSigIn(toks, first+1, seg[1])
			if tf < 0 {
				continue
			}
			te := typeRangeEndIn(toks, tf, seg[1])
			if te <= tf {
				continue
			}
			tbl.all[typeName][field] = exprText(toks, tf, te)
		}
	}
	return tbl
}

// hasSignalFields 报告表里是否有任何 sig 字段（供管线早退）。
func (t signalFieldTable) hasSignalFields() bool { return len(t.sig) > 0 }

// lookupType 归一化类型名用于字段表查询：形如 `Box[int]` / `pkg.Box[T]` 的
// 泛型实例化类型，剥掉方括号参数段与包限定，回退到声明时的裸类型名 `Box`。
// 先查原始 typeName（精确命中优先），再查归一化名，避免误伤恰好同名的其它包类型。
func lookupType[K any](m map[string]map[string]K, typeName string) map[string]K {
	if v, ok := m[typeName]; ok {
		return v
	}
	base := typeName
	if i := strings.Index(base, "["); i >= 0 {
		base = base[:i]
	}
	if j := strings.LastIndex(base, "."); j >= 0 {
		base = base[j+1:]
	}
	if base != typeName {
		return m[base]
	}
	return nil
}

// has 判断 typeName 的 field 是否是 sig 字段。
func (t signalFieldTable) has(typeName, field string) bool {
	_, ok := lookupType(t.sig, typeName)[field]
	return ok
}

// fieldType 返回 typeName.field 的字段类型文本；非 sig 字段返回空串。
func (t signalFieldTable) fieldType(typeName, field string) string {
	return lookupType(t.sig, typeName)[field]
}

// fieldTypeOf 返回任意字段（含普通字段）的声明类型文本，供链式 selector 沿链
// 传播 receiver 类型；字段或类型未知返回空串。
func (t signalFieldTable) fieldTypeOf(typeName, field string) string {
	return lookupType(t.all, typeName)[field]
}

// downgradeSignalFields 把 `sig name TYPE` 降级为 `name Signal.Signal[TYPE]`。
// 从后往前替换，避免下标漂移。Signal token 标记 IsGen 由 ReconcileImports 注入 import。
func downgradeSignalFields(toks []Token, decls []signalFieldDecl) []Token {
	if len(decls) == 0 {
		return toks
	}
	// profile 显示此函数经 replaceRange 每轮全流拷贝，是继 transformLambdas
	// 之后第二大分配热点。改为一次预分配 + 原地替换：
	//   1) 先构造每个 decl 的替换 token（值拷贝自原始 toks），并累计净增长；
	//   2) 分配一块容量足够的 buf，拷入原流；
	//   3) 按下标降序原地替换（降序保证后续替换的下标不受影响）。
	// repl 全部来自原始 toks 的值拷贝或新建 token，与 buf 无别名，原地写安全。
	repls := make([][]Token, len(decls))
	maxAdded := 0
	for d, decl := range decls {
		p := toks[decl.sigIdx].Pos
		repl := make([]Token, 0, 8)
		repl = append(repl, tokIdent(decl.field, p), tokSpace(" ", p))
		repl = append(repl, signalPkgToken(p), tokOp(".", p), tokIdent("Signal", p), tokOp("[", p))
		// 类型 token 原样保留（保留原始 Pos 便于 sourcemap），去掉尾随空白。
		for k := decl.typeFrom; k < decl.typeTo; k++ {
			if toks[k].Kind == Space || toks[k].Kind == Comment || toks[k].Kind == Newline {
				continue
			}
			repl = append(repl, toks[k])
		}
		repl = append(repl, tokOp("]", p))
		repls[d] = repl
		// 容量按所有「净增长」之和预留：降序替换的中间长度峰值可能高于最终
		// 长度（若某些 decl 净增、某些净减），只看净增总和会越界。
		if added := len(repl) - (decl.typeTo - decl.sigIdx); added > 0 {
			maxAdded += added
		}
	}
	n := len(toks)
	out := make([]Token, n+maxAdded)
	copy(out, toks)
	for d := len(decls) - 1; d >= 0; d-- {
		decl := decls[d]
		n = replaceRangeInPlace(out, n, decl.sigIdx, decl.typeTo, repls[d])
	}
	return out[:n]
}

// ---------- 读写解包 ----------

// recvTypeAt 返回 selector 左侧 receiver 在 recvPos 处的推断类型名。
// receiver 可能是局部变量 / 函数参数 / 方法接收者，都由 Bindings 统一解析。
// 指针 receiver（*CardProps，如指针 props 组件）剥去前导 '*' 返回基类型名——
// sig 字段表按基类型名登记，解包 p.name → p.name() 对指针同样成立（第七轮 §6a）。
func recvTypeAt(b *Bindings, recvName string, recvPos Pos) string {
	if b == nil {
		return ""
	}
	// 临时类型覆盖（For item 等 lambda 形参）：这类标识符不在 Bindings 作用域表，
	// 但 sig 字段链解析需要其 receiver 类型。优先于作用域表，因为覆盖是场景内
	// 显式注入的精确类型。
	if t := b.typeOverrides[recvName]; t != "" {
		return strings.TrimSpace(strings.TrimPrefix(t, "*"))
	}
	if bd := b.ResolveAt(recvName, recvPos); bd != nil {
		return strings.TrimSpace(strings.TrimPrefix(bd.Type, "*"))
	}
	return ""
}

// signalSelector 是「一处 sig 字段 selector 读」的解析结果，由统一入口
// resolveSignalSel 产出。所有需要判断 sig 字段读的 transform 都应消费它，
// 避免各处自拟判据（第八轮主线：判据分裂是 4 个 P1 的共同根因）。
type signalSelector struct {
	field    string // 链尾字段名（如 name）
	fieldIdx int    // 字段名 token 下标（补 () / 剥 () 的定位点）
	recvIdx  int    // 链首 receiver token 下标
	recvType string // receiver 推断类型（可能为空：链式 receiver 退化判定）
	whole    bool   // [recvIdx, fieldIdx] 是否恰为完整 selector（无多余 token）
}

// resolveSignalSel 是 selector 「是否 sig 字段读」的统一判定入口。
//
// 输入 i 为 receiver 链首标识符下标（如 p.a 的 p、t.mid.in.v 的 t、getP().a 的
// getP）。向右解析完整的 '.' 字段链，取链尾字段名；判据分两级：
//
//  1. 二段式 recv.field：按 recvPos 处 receiver 的推断类型 + tbl.has(type, field)
//     精确判定（支持 *T 剥指针）；
//  2. 链式 / 非标识符 receiver（t.mid.in.v、getP().a）：链首类型无法沿字段链传播时，
//     退化为「链尾字段名在唯一一个已声明类型上是 sig 字段」判定——即只有恰好
//     一个 struct 声明了该名字的 sig 字段才命中；多类型同名则放弃（宁可少补，
//     不误伤普通字段）。这是前几轮报告建议的限定场景方案。
//
// 硬规则：绝不使用全表按名匹配（hasField）——它会让任意同名普通字段被误判。
//
// recvPos 是查询 Bindings 的位置锚点：普通 token 流传 toks[i].Pos；JSX 插值 token
// 的 Pos 是相对表达式偏移（lexExprScene 后统一被改成 base），须传 ctx.jsxPos。
// limit 为扫描右边界（开区间），<=0 表示用 len(toks)。
func resolveSignalSel(toks []Token, i int, recvPos Pos, b *Bindings, tbl signalFieldTable, limit int) (signalSelector, bool) {
	if !tbl.hasSignalFields() || i < 0 || i >= len(toks) || toks[i].Kind != Ident || isGoKeyword(toks[i].Text) {
		return signalSelector{}, false
	}
	if limit <= 0 || limit > len(toks) {
		limit = len(toks)
	}
	// 起点若是调用 getP(...)，把游标推进到 ')'——调用结果后面若紧跟 '.'，
	// 它就是 selector 的 receiver（getP().a）。chainStart 是链首 receiver 的下标。
	chainStart := i
	callRecv := false
	if lp := nextSigIn(toks, i+1, limit); lp >= 0 && toks[lp].Text == "(" {
		if rp := matchDelim(toks, lp, "(", ")"); rp > lp && rp < limit {
			if after := nextSigIn(toks, rp+1, limit); after >= 0 && toks[after].Text == "." {
				chainStart, callRecv = rp, true
			}
		}
	}
	// 第一遍：沿 '.' 链走，取链尾字段名与下标。
	lastField, lastFieldIdx := "", -1
	cur := chainStart
	for {
		dot := nextSigIn(toks, cur+1, limit)
		if dot < 0 || toks[dot].Text != "." {
			break
		}
		k := nextSigIn(toks, dot+1, limit)
		if k < 0 || toks[k].Kind != Ident || isGoKeyword(toks[k].Text) {
			break
		}
		lastField, lastFieldIdx = toks[k].Text, k
		cur = k
	}
	if lastFieldIdx < 0 {
		return signalSelector{}, false
	}
	// 第二遍：沿链逐段传播 receiver 类型，求"进入链尾字段前"的 receiver 类型。
	// 用户规则——只按 receiver 类型 + signalFieldTable 判定，不按字段名全局猜测。
	tailRecv := receiverTypeBeforeTail(toks, i, chainStart, callRecv, recvPos, b, tbl, lastFieldIdx, limit)
	if tailRecv == "" || !tbl.has(tailRecv, lastField) {
		return signalSelector{}, false
	}
	return signalSelector{field: lastField, fieldIdx: lastFieldIdx, recvIdx: i, recvType: tailRecv, whole: !callRecv}, true
}

// signalChain 描述一条 selector 链上所有 sig 字段段的解析结果。
// segs 是链上所有「sig 字段」的 token 下标（读时需在其后补 ()）；链上每段
// 都按「进入该段前的 receiver 真实类型」判定，中间段是 sig 也会被识别。
type signalChain struct {
	segs         []int  // 链上所有 sig 字段的下标（按从左到右）
	tailIdx      int    // 链尾字段名下标
	tailIsSig    bool   // 链尾字段是不是 sig
	chainStart   int    // 链首 receiver 下标（ident 或调用结果 ')'）
	callRecv     bool   // 链首是否为调用结果（getP().a）
	recvIdx      int    // 链首 ident 下标
	fieldCount   int    // 链上字段段总数
	tailRecvType string // 进入链尾字段前的 receiver 类型（求链尾 sig 字段元素类型 T）
	tailField    string // 链尾字段名
}

// resolveSignalChain 沿链逐段解析：从 i 处的 receiver 出发，沿 '.' 字段链走到尾，
// 逐段按 receiver 真实类型判断该字段是不是 sig 字段，收集所有 sig 段下标。
// 这是"链条中每一段是 sig 就加括号"规则的统一实现（第八轮用户补充）。
//
// 类型沿链传播：每段 field 的声明类型从 tbl.all 取（sig 字段降级后是
// Signal.Signal[T]），bareFieldType 剥出元素类型 T 作为下一段的 receiver 类型；
// 任一段类型无法解析则停止传播（后续段不再判为 sig，保守不补）。
// resolveSignalChainEx 沿链解析 sig 字段链。
// skipCalls=true 时，沿链解析会跳过每段后已有的 '()'——两种情形都需要：
//   - 透传档处理的是改写后的 token（sig 段已是 b() 形态）；
//   - 读写改写档处理用户源码，中间 sig 段可能已显式写成 b()（m.leaf().v）。
//
// 两者若不跳过都会在 '(' 处断链，把中间 sig 段误判为链尾、走不到真正的链尾。
// 输出侧（emitChain / JSX selector）对"段后已有 ()"不重复补，故跳过安全。
func resolveSignalChainEx(toks []Token, i int, recvPos Pos, b *Bindings, tbl signalFieldTable, limit int, skipCalls bool) (signalChain, bool) {
	if !tbl.hasSignalFields() || i < 0 || i >= len(toks) || toks[i].Kind != Ident || isGoKeyword(toks[i].Text) {
		return signalChain{}, false
	}
	if limit <= 0 || limit > len(toks) {
		limit = len(toks)
	}
	// 起点若是调用 getP(...)，其 ')' 是链首 receiver。
	chainStart := i
	callRecv := false
	if lp := nextSigIn(toks, i+1, limit); lp >= 0 && toks[lp].Text == "(" {
		if rp := matchDelim(toks, lp, "(", ")"); rp > lp && rp < limit {
			if after := nextSigIn(toks, rp+1, limit); after >= 0 && toks[after].Text == "." {
				chainStart, callRecv = rp, true
			}
		}
	}
	// 起始 receiver 类型：变量从 Bindings 查；调用结果用函数返回类型。
	curType := recvTypeAt(b, toks[i].Text, recvPos)
	if callRecv && b != nil && curType == "" {
		if rt := b.FuncResult(toks[i].Text); rt != "" {
			curType = strings.TrimSpace(strings.TrimPrefix(rt, "*"))
		}
	}
	if curType == "" {
		return signalChain{}, false
	}
	// 索引 receiver（m["k"].a / s[0].a，第九轮 P2-B）：链首标识符后紧跟 '[...]'，
	// 把 receiver 类型从容器推进到元素类型（map[K]V→V、[]T/list.List[T]→T），
	// 并把游标移到 ']'，使下面的 '.' 查找能接上。推不出元素类型则保持原样（保守）。
	// Bindings 对 map 变量的类型推断可能只到 key 类型（如 map[string]P 推断成 string），
	// 故先试绑定类型，失败再从变量声明 token 反推容器类型。
	cur := chainStart
	// 第十轮 P1-4：连续多层索引 m["k"][0][0].a。用循环逐层推进 receiver 类型，
	// 每层把 curType 从容器推进到元素（map[K]V→V、[]T/list.List[T]→T）。
	// 第一层允许从变量声明反推容器类型（Bindings 常把 map 推断成 key 类型）；
	// 后续层直接基于上一层推出的 curType 继续剥即可。
	searchFrom := i + 1
	for {
		lb := nextSigIn(toks, searchFrom, limit)
		if lb < 0 || toks[lb].Text != "[" {
			break
		}
		rb := matchDelim(toks, lb, "[", "]")
		if rb <= lb || rb >= limit {
			break
		}
		// 每层只剥一层容器（containerElemTypeOnce），逐层推进，游标与类型同步。
		et := containerElemTypeOnce(curType)
		if et == "" && searchFrom == i+1 {
			// 仅第一层反推容器类型（Bindings 常把 map 推断成 key 类型）。
			// 先在当前 token 流找声明（手写路径），再从 Bindings 原始流反推（JSX 路径，
			// 其属性表达式是独立 lex 的流，当前流里没有声明——第十轮 P1-5）。
			et = containerElemTypeFromDecl(toks, i, recvPos)
			if et == "" {
				et = containerElemTypeFromBinding(b, toks[i].Text, recvPos)
			}
		}
		if et == "" {
			break // 推不出元素类型：保守停止，避免类型漂移
		}
		curType = et
		cur = rb
		searchFrom = rb + 1
	}

	chain := signalChain{chainStart: chainStart, callRecv: callRecv, recvIdx: i}
	for {
		dot := nextSigIn(toks, cur+1, limit)
		if dot < 0 || toks[dot].Text != "." {
			break
		}
		k := nextSigIn(toks, dot+1, limit)
		if k < 0 || toks[k].Kind != Ident || isGoKeyword(toks[k].Text) {
			break
		}
		field := toks[k].Text
		isSig := tbl.has(curType, field)
		if isSig {
			chain.segs = append(chain.segs, k)
			chain.tailIsSig = true
		} else {
			chain.tailIsSig = false
		}
		chain.tailIdx = k
		chain.tailField = field
		chain.tailRecvType = curType // 进入链尾字段前的 receiver 类型
		chain.fieldCount++
		// 传播到下一段：sig 字段用其信号元素类型，普通字段用声明类型。
		ft := tbl.fieldTypeOf(curType, field)
		if ft == "" && isSig {
			ft = tbl.fieldType(curType, field)
		}
		// 第十二轮 P2-D：普通字段若是容器（s.m map[string]P / s.ps []P），
		// 保留完整容器类型供随后的 [...] 推进；不能像 sig 字段那样 bare 掉
		// （bareFieldType 对 map[...] 返回空，会让链断裂、s.m["k"].a 静默漏改）。
		curType = chainFieldType(ft)
		if curType == "" {
			// 类型链断裂（如末尾是 int/string）：后面即使还有 '.' 也无法判定，
			// 保守停止、不按名猜测。
			break
		}
		cur = k
		// skipCalls：段后若是已补的 '()'（sig 段读），跳过它再找下一个 '.'，
		// 使 o.mid.b().c 能走到真正的链尾 c 而非停在中间段 b。
		if skipCalls {
			if lp := nextSigIn(toks, k+1, limit); lp >= 0 && toks[lp].Text == "(" {
				if rp := matchDelim(toks, lp, "(", ")"); rp > lp && rp < limit {
					cur = rp
				}
			}
		}
		// 第十二轮 P2-D：字段段后紧跟的 [...]（s.m["k"] / s.ps[0]）在此推进
		// receiver 类型到元素类型，并把游标移到 ']'，使下一个 '.' 能接上。
		// 与链首直接索引（上面的循环）共用同一套 containerElemTypeOnce 逻辑。
		for {
			lb := nextSigIn(toks, cur+1, limit)
			if lb < 0 || toks[lb].Text != "[" {
				break
			}
			rb := matchDelim(toks, lb, "[", "]")
			if rb <= lb || rb >= limit {
				break
			}
			et := containerElemTypeOnce(curType)
			if et == "" {
				break
			}
			curType = et
			cur = rb
		}
	}
	if chain.fieldCount == 0 {
		return signalChain{}, false
	}
	return chain, true
}

// receiverTypeBeforeTail 沿链从起点走到链尾字段的直接 receiver 类型：
// 解析 [start, tailFieldIdx) 之间的字段链，逐段把 receiver 类型推进到链尾字段的父类型。
// 与 resolveSignalSel 主循环同一套类型传播，独立成函数以便精确取"进入链尾前"的类型。
func receiverTypeBeforeTail(toks []Token, i, start int, callRecv bool, recvPos Pos, b *Bindings, tbl signalFieldTable, tailIdx, limit int) string {
	curType := recvTypeAt(b, toks[i].Text, recvPos)
	if callRecv && b != nil && curType == "" {
		if rt := b.FuncResult(toks[i].Text); rt != "" {
			curType = strings.TrimSpace(strings.TrimPrefix(rt, "*"))
		}
	}
	if curType == "" {
		return ""
	}
	seg := start
	for {
		dot := nextSigIn(toks, seg+1, limit)
		if dot < 0 || toks[dot].Text != "." {
			return ""
		}
		k := nextSigIn(toks, dot+1, limit)
		if k < 0 || toks[k].Kind != Ident {
			return ""
		}
		if k == tailIdx {
			return curType // 进入链尾字段前的 receiver 类型
		}
		ft := tbl.fieldTypeOf(curType, toks[k].Text)
		curType = bareFieldType(ft)
		if curType == "" {
			return ""
		}
		seg = k
	}
}

// bareFieldType 把字段声明类型文本归一为「可作 receiver 的具名类型」：
//   - Signal.Signal[T] → T（sig 字段读出来的是 T）
//   - *T → T；去掉可能的包前缀（pkg.T → T，具名类型在 signalFieldTable 按基名登记）
//
// 无法归一（如 int/string 等内建类型、匿名 struct）返回空串。
// chainFieldType 供 selector 链传播字段类型（第十二轮 P2-D）：
//   - 容器类型（map[K]V / []T / [N]T / list.List[T]）原样保留，供随后 [...] 推进；
//   - 其它字段沿用 bareFieldType（sig/list 剥元素、指针/包名剥前缀）。
//
// 不这样做的话，bareFieldType("map[string]P") 返回空（"其它泛型不作为 receiver"），
// 使 s.m["k"].a 的类型链在 .m 处断裂、链尾 a 的 sig 字段读被静默漏改。
func chainFieldType(ft string) string {
	t := strings.TrimSpace(ft)
	if strings.HasPrefix(t, "map[") || strings.HasPrefix(t, "list.List[") || strings.HasPrefix(t, "List[") {
		return t
	}
	if strings.HasPrefix(t, "[") && strings.Contains(t, "]") {
		return t // []T / [N]T
	}
	return bareFieldType(ft)
}

func bareFieldType(ft string) string {
	t := strings.TrimSpace(ft)
	i := strings.Index(t, "[")
	// Signal.Signal[T] → T；list.List[T] → T（GX 把 []T 提升为 list.List[T]，
	// 索引 receiver s[0].field 需剥出 T 才能沿链传播，第九轮 P2-B）。
	if strings.HasPrefix(t, "Signal.Signal[") || strings.HasPrefix(t, "signal.Signal[") ||
		strings.HasPrefix(t, "list.List[") || strings.HasPrefix(t, "List[") {
		inner := t[i+1 : strings.LastIndex(t, "]")]
		return bareFieldType(inner)
	}
	if i >= 0 {
		return "" // 其它泛型不作为字段链 receiver
	}
	t = strings.TrimSpace(strings.TrimPrefix(t, "*"))
	if dot := strings.LastIndex(t, "."); dot >= 0 {
		t = t[dot+1:]
	}
	if isBuiltinType(t) {
		return ""
	}
	return t
}

// containerElemTypeFromBinding 从 Bindings 找到 name 的声明，在原始 token 流里反推
// 容器元素类型。供 JSX 场景用：JSX 属性表达式是独立 lex 的 token 流，其中找不到
// `m := map[K]V{...}` 声明，必须从 b.toks 原始流按 DeclPos 定位（第十轮 P1-5）。
func containerElemTypeFromBinding(b *Bindings, name string, pos Pos) string {
	if b == nil {
		return ""
	}
	bd := b.ResolveAt(name, pos)
	if bd == nil {
		return ""
	}
	// 第十二轮 P3-E：优先用 Binding.Type——参数/指针/render 返回/:=map 字面量
	// 的容器类型都已被 Bind 准确推断（P2-B 修好 map 字面量后尤甚），而文本回扫
	// 只认 `var`/`:=`，对函数参数 `func f(rows map[K][]V)` 永远返回空。
	// 这里剥一层元素类型，与下方文本反推的返回值语义一致（map[K]V→V）。
	if bd.Type != "" {
		if et := containerElemTypeOnce(bd.Type); et != "" {
			return et
		}
	}
	if len(b.toks) == 0 {
		return ""
	}
	// 找声明下标：b.toks 是 Bind 时的原始流，DeclPos 在其中稳定命中。
	declIdx := -1
	for i, t := range b.toks {
		if t.Pos.Offset == bd.DeclPos.Offset && t.Text == name {
			declIdx = i
			break
		}
	}
	if declIdx < 0 {
		return ""
	}
	// declIdx 是声明标识符本身；从其后读类型（`name := <type>{` / `var name <type>`）。
	return containerElemTypeFromDeclAt(b.toks, declIdx)
}

// containerElemTypeFromDeclAt 从 toks[declIdx]（变量名标识符）之后读取容器类型并剥一层。
// 与 containerElemTypeFromDecl 的读取逻辑一致，但直接给定声明下标（供 Binding 反推用）。
func containerElemTypeFromDeclAt(toks []Token, declIdx int) string {
	after := nextSig(toks, declIdx+1)
	if after < 0 {
		return ""
	}
	if toks[after].Text == ":=" || toks[after].Text == "=" {
		typeIdx := nextSig(toks, after+1)
		if typeIdx < 0 {
			return ""
		}
		te := typeRangeEnd(toks, typeIdx)
		if te > typeIdx {
			if et := containerElemTypeOnce(exprText(toks, typeIdx, te)); et != "" {
				return et
			}
		}
	}
	if looksContainerTypeStart(toks, after) {
		// N-1：`m["k"]` 的 '[' 是索引而非 []T 类型起点，第二次访问同名 token 时
		// 会被本分支误判。只有 `var m map[K]V` / `var m []T` 才是声明——
		// 短声明 `m := map...` 走上面的 := 分支，不会出现在这里。
		if p := prevSig(toks, declIdx-1); p < 0 || !toks[p].is("var") {
			return ""
		}
		te := typeRangeEnd(toks, after)
		if te > after {
			if et := containerElemTypeOnce(exprText(toks, after, te)); et != "" {
				return et
			}
		}
	}
	return ""
}

// containerElemTypeFromDecl 从标识符 useIdx 往前找同名变量的声明，提取其容器类型
// （map[K]V / []T / [N]T），再交 containerElemTypeOnce 只剥一层元素类型——
// 供多层索引 m["k"][0][0].a 逐层推进（第十轮 P1-4）。
// 用于 Bindings 对 map 变量类型推断不准时（如 map[string]P 只推断成 string）的回退。
// 限定在同函数体内最近的 `name := <容器类型>{` / `name := <容器类型>(` / `var name <容器类型>`。
func containerElemTypeFromDecl(toks []Token, useIdx int, recvPos Pos) string {
	name := toks[useIdx].Text
	// 从使用点往前找最近的同名标识符声明（:= 或 var）。
	for j := useIdx - 1; j >= 0; j-- {
		if toks[j].Text != name || toks[j].Kind != Ident {
			continue
		}
		if et := containerElemTypeFromDeclAt(toks, j); et != "" {
			return et
		}
	}
	return ""
}

// looksContainerTypeStart 判断 token 是否可能是容器类型起点（map[...] / [...] / list.List[）。
func looksContainerTypeStart(toks []Token, i int) bool {
	if i < 0 || i >= len(toks) {
		return false
	}
	if toks[i].Text == "map" {
		return true
	}
	if toks[i].Text == "[" {
		return true
	}
	return toks[i].Text == "list" || toks[i].Text == "List"
}

// containerElemTypeOnce 把容器类型推进到元素类型，但只剥一层（与 containerElemType
// 递归剥到裸类型不同）。供多层索引链 m["k"][0][0].a 逐层推进：第一层
// map[string]list.List[list.List[P]] → list.List[list.List[P]]，第二层 → list.List[P]，
// 第三层 → P。每层索引消费一层容器，游标与类型推进同步（第十轮 P1-4）。
func containerElemTypeOnce(typeText string) string {
	t := strings.TrimSpace(typeText)
	t = strings.TrimSpace(strings.TrimPrefix(t, "*"))
	// map[K]V → V（原样返回 V，不递归剥）。
	if strings.HasPrefix(t, "map[") {
		depth := 0
		for i := 3; i < len(t); i++ {
			switch t[i] {
			case '[':
				depth++
			case ']':
				depth--
				if depth == 0 {
					return strings.TrimSpace(t[i+1:])
				}
			}
		}
		return ""
	}
	// list.List[T] / Signal.Signal[T] → 内层 T（原样，不递归剥）。
	for _, pfx := range []string{"list.List[", "List[", "Signal.Signal[", "signal.Signal["} {
		if strings.HasPrefix(t, pfx) && strings.HasSuffix(t, "]") {
			return strings.TrimSpace(t[len(pfx) : len(t)-1])
		}
	}
	// []T / [N]T → T（原样）。
	if strings.HasPrefix(t, "[") {
		depth := 0
		for i := 0; i < len(t); i++ {
			switch t[i] {
			case '[':
				depth++
			case ']':
				depth--
				if depth == 0 {
					return strings.TrimSpace(t[i+1:])
				}
			}
		}
	}
	return ""
}

// containerElemType 从容器类型文本推出元素类型，供索引 receiver 沿链传播（P2-B）：
//   - map[K]V            → V
//   - []T / [N]T         → T
//   - list.List[T]       → T（GX 把 []T 提升为 runtime/list.List[T]）
//   - *T                 → 先剥指针再判断
//
// 推不出（非容器、元素非具名类型）返回空串，调用方保守放弃。
func containerElemType(typeText string) string {
	return containerElemTypeKeepQualifier(typeText, true)
}

// containerElemTypeKeepQualifier 从容器类型文本剥出元素类型。
//
// keepQualifier 控制是否保留元素类型的包限定名前缀（如 scene.Op 中的 "scene."）：
//   - true（对象字面量期望类型下推用）：必须保留限定名，否则 []scene.Op{{...}} 的
//     内层 {Code: ...} 会把期望类型误判成裸 Op，降级成匿名 struct 而无法赋回 []Op。
//   - false（sig 字段链 receiver 判定用）：剥成裸名，供字段链沿链传播。
//
// 两种模式对泛型外壳（list.List[T] / map[K]V / []T）都剥出真实元素类型 T / V。
func containerElemTypeKeepQualifier(typeText string, keepQualifier bool) string {
	t := strings.TrimSpace(typeText)
	t = strings.TrimSpace(strings.TrimPrefix(t, "*"))
	strip := func(ft string) string {
		if keepQualifier {
			return stripInnerQualifier(ft, true)
		}
		return bareFieldType(ft)
	}
	// map[K]V：找到匹配的 ']'，其后即 V。
	if strings.HasPrefix(t, "map[") {
		depth := 0
		for i := 3; i < len(t); i++ { // 从 "map[" 的 '[' 起
			switch t[i] {
			case '[':
				depth++
			case ']':
				depth--
				if depth == 0 {
					v := strings.TrimSpace(t[i+1:])
					return strip(v)
				}
			}
		}
		return ""
	}
	// []T / [N]T：找到匹配的 ']'，其后即 T（GX 里通常是 list.List[T]）。
	if strings.HasPrefix(t, "[") {
		depth := 0
		for i := 0; i < len(t); i++ {
			switch t[i] {
			case '[':
				depth++
			case ']':
				depth--
				if depth == 0 {
					elem := strings.TrimSpace(t[i+1:])
					return strip(elem)
				}
			}
		}
		return ""
	}
	// list.List[T]：剥出 T。
	return strip(t)
}

// stripInnerQualifier 递归剥泛型内部类型，按 keepQualifier 决定是否保留包限定名。
func stripInnerQualifier(ft string, keepQualifier bool) string {
	x := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(ft), "*"))
	if i := strings.Index(x, "["); i >= 0 && strings.HasSuffix(x, "]") {
		return stripInnerQualifier(x[i+1:strings.LastIndex(x, "]")], keepQualifier)
	}
	if keepQualifier {
		return x
	}
	return bareFieldType(x)
}

// isBuiltinType 判断是否为内建标量类型（不能作为 struct 字段链 receiver）。
func isBuiltinType(t string) bool {
	switch t {
	case "string", "bool", "int", "int8", "int16", "int32", "int64",
		"uint", "uint8", "uint16", "uint32", "uint64", "uintptr",
		"byte", "rune", "float32", "float64", "complex64", "complex128",
		"any", "error", "interface{}":
		return true
	}
	return false
}

// isSignalSelector 判断位置 i 处的二段式 `recv . field` 是否是 sig 字段读。
// 统一入口 resolveSignalSel 的薄包装，保留给 rewriteSignalFieldRefs 使用。
func isSignalSelector(toks []Token, i int, b *Bindings, tbl signalFieldTable) (field string, ok bool, fieldIdx int) {
	sel, ok := resolveSignalSel(toks, i, toks[i].Pos, b, tbl, 0)
	if !ok {
		return "", false, -1
	}
	return sel.field, true, sel.fieldIdx
}

// silentIndexedSignalField 检测「索引元素的 sig 字段读未被改写」的静默漏改
// 场景（第十二轮 §4.5 立规矩，第十三轮 P1-A 收窄判据）。只在极窄窗口报警：
//   - 链首标识符后有索引 '['（x[i].f），且链能走到一个尾字段名 f；
//   - x 的容器元素类型可推断，且该元素类型确实声明了 sig 字段 f；
//   - 正常类型路径没能把 f 识别为 sig 字段（调用方在 !ok 分支调用本函数）。
//
// 返回 (字段名, 是否命中)。命中即应报"无法推断索引元素类型"诊断，而非静默让
// Go 打印 Signal 函数地址。
func silentIndexedSignalField(toks []Token, i, limit int, tbl signalFieldTable, b *Bindings) (string, bool) {
	if i < 0 || i >= len(toks) || toks[i].Kind != Ident {
		return "", false
	}
	if limit <= 0 || limit > len(toks) {
		limit = len(toks)
	}
	// 链首后是否紧跟索引（跳过空白），再沿 '.'/索引走到尾字段名。
	hasIndex := false
	lastField := ""
	cur := i
	for {
		n := nextSigIn(toks, cur+1, limit)
		if n < 0 {
			break
		}
		if toks[n].Text == "[" {
			rb := matchDelim(toks, n, "[", "]")
			if rb <= n || rb >= limit {
				break
			}
			hasIndex = true
			cur = rb
			continue
		}
		if toks[n].Text == "." {
			k := nextSigIn(toks, n+1, limit)
			if k < 0 || toks[k].Kind != Ident || isGoKeyword(toks[k].Text) {
				break
			}
			lastField = toks[k].Text
			cur = k
			continue
		}
		break
	}
	if !hasIndex || lastField == "" {
		return "", false
	}
	// 第十三轮 P1-A：元素类型必须可推断，且该类型确实把 lastField 声明为 sig
	// 字段。旧判据只比「字段名唯一命中」不看类型，导致 Row.title（普通字段）与
	// Item.title（sig 字段）撞名时误报、阻断构建。推不出就沉默，不猜。
	et := ""
	if b != nil {
		et = containerElemTypeFromBinding(b, toks[i].Text, toks[i].Pos)
	}
	if et == "" {
		et = containerElemTypeFromDecl(toks, i, toks[i].Pos)
	}
	if et == "" {
		return "", false
	}
	fields, ok := tbl.sig[bareFieldType(et)]
	if !ok {
		return "", false
	}
	if _, ok := fields[lastField]; !ok {
		return "", false
	}
	return lastField, true
}

// rewriteSignalFieldRefs 对持有 sig 字段 struct 的 selector 做读写解包：
//   - 读 `p.name` → `p.name()`
//   - 写 `p.name = expr` → `p.name(expr)`
//   - 复合写 `p.name += expr` → `p.name(p.name() + expr)`
//   - 自增 `p.name++` → `p.name(p.name() + 1)`
//
// 判定基于 receiver 的推断类型 + signalFieldTable；普通字段、外部包符号、
// 已是调用 `p.name(...)` 都不改。this transform 在 transformSignals 之后、
// external 之前运行——此时字段仍是小写、类型已是 Signal.Signal[T]。
// checkSignalValueDeepWrite 检测 sig 持有复合值时的字段深写：`sig s = S{...}; s.n = 2`
// 会被改写为 `s().n = 2`，Go 报 "cannot assign to s().n"，信息不指向 GX 写法。
// 给带坐标的诊断，提示整体替换 sig。sig 字段自身的写（p.name = v，p 是普通
// struct 变量、name 是 sig 字段）不在此列——p 不是 sig 变量，不会命中。
func checkSignalValueDeepWrite(toks []Token, b *Bindings, diags *[]GXDiagnostic) {
	if b == nil || diags == nil {
		return
	}
	checkSignalValueDeepWriteFunc(toks, func(name string, pos Pos) bool {
		return isSignalRefAt(b, name, pos)
	}, Pos{}, diags)
}

// checkSignalValueDeepWriteFunc 是 checkSignalValueDeepWrite 的谓词版本：
// isSig 判定链根标识符是否是 sig 变量读。主 token 流用 isSignalRefAt（按位置
// 解析遮蔽）；JSX 重新词法化片段的 token 是假坐标，改用 lexExprScene 预先解析
// 好的 effective sig 名集合。reportPos 非 NoPos 时诊断用它（片段 token 坐标
// 是相对假坐标，须回投到 JSX 根的真实绝对位置）。
func checkSignalValueDeepWriteFunc(toks []Token, isSig func(name string, pos Pos) bool, reportPos Pos, diags *[]GXDiagnostic) {
	if isSig == nil || diags == nil {
		return
	}
	for i := 0; i < len(toks); i++ {
		if toks[i].Text != "." {
			continue
		}
		// '.' 前是赋值目标链，往左剥掉所有索引 [...] 与中间 `.field` 段，直到 sig 读调用 s()。
		// 无索引：     s().n = 2           （B4，原有逻辑）
		// 带索引：     rows()[0].name = "b"（C2，值变了但 sig 未写、UI 不刷新）
		// 多级链：     p().inner.n = 5     （嵌套选择器深写——此前左剥遇到中间段
		//                                   `inner` 就断，导致漏报、静默不刷新）
		j := prevSig(toks, i-1)
		if j < 0 {
			continue
		}
		indexed := false
		deepSegments := 0 // 中间 `.field` 段数（p().inner.n 的 inner）
		steps := 0
		for j >= 0 && steps <= 8 { // 防御异常深链
			if toks[j].Text == "]" {
				lb := matchDelimBack(toks, j, "]")
				if lb < 0 {
					break
				}
				j = prevSig(toks, lb-1)
				indexed = true
				steps++
				continue
			}
			// 中间 `.field` 段（如 p().inner.n 的 inner）：继续往左剥。
			if toks[j].Kind == Ident {
				d := prevSig(toks, j-1)
				if d >= 0 && toks[d].Text == "." {
					j = prevSig(toks, d-1)
					deepSegments++
					steps++
					continue
				}
			}
			break
		}
		if j < 0 || toks[j].Text != ")" {
			continue
		}
		lp := matchDelimBack(toks, j, ")")
		if lp < 0 || nextSig(toks, lp+1) != j { // 只认无参读 s()，跳过 s(v) 写调用
			continue
		}
		id := prevSig(toks, lp-1)
		if id < 0 || toks[id].Kind != Ident || isGoKeyword(toks[id].Text) {
			continue
		}
		if !isSig(toks[id].Text, toks[id].Pos) {
			continue
		}
		// '.' 后是字段名，再跟赋值/复合赋值符。
		field := nextSig(toks, i+1)
		if field < 0 || toks[field].Kind != Ident || isGoKeyword(toks[field].Text) {
			continue
		}
		op := nextSig(toks, field+1)
		if op < 0 || !isAssignOp(toks[op].Text) && !compoundAssignOps[toks[op].Text] {
			continue
		}
		msg := ""
		switch {
		case indexed && deepSegments == 0:
			// C2：切片元素字段赋值编译得过、值也变了，但没有 sig 写、slot 不刷新。
			msg = "sig 持有的切片元素字段直接赋值不会触发刷新（" + exprText(toks, id, op) + "）；请整体替换后重新赋值 sig，如 " + toks[id].Text + "(新切片)"
		case deepSegments > 0:
			// 嵌套选择器深写：p.inner.n = 5 → p().inner.n = 5，同样静默不刷新。
			// 文案用改写后的完整链（与 C2 的 rows()[0].name 同一约定）。
			msg = "sig 持有的复合值不支持嵌套字段直接赋值（" + exprText(toks, id, op) + "）；请整体替换后重新赋值 sig，如 " + toks[id].Text + "(新值)"
		default:
			msg = "sig 持有的复合值不支持字段直接赋值（" + toks[id].Text + "." + toks[field].Text + " = ...）；请整体替换 sig，如 " + toks[id].Text + "(新值)"
		}
		dpos := toks[i].Pos
		if reportPos.valid() {
			dpos = reportPos // JSX 片段假坐标回投到 JSX 根真实位置
		}
		AppendDiag(diags, dpos, "signal-deep-write", msg)
		i = op
	}
}

func rewriteSignalFieldRefs(toks []Token, b *Bindings, tbl signalFieldTable, diags *[]GXDiagnostic) []Token {
	// B4：sig 持有复合值的字段深写（s.n = 2）——即使本文件无 sig 字段表也要报。
	checkSignalValueDeepWrite(toks, b, diags)
	if !tbl.hasSignalFields() {
		return toks
	}
	out := make([]Token, 0, len(toks))
	// isSigSeg 判断 k 是否是链上的 sig 字段段。
	isSigSeg := func(segs []int, k int) bool { return intSliceContains(segs, k) }
	// emitChain 原样输出 [from,to]，在 segs 中每个「尚未被调用」的 sig 段后补 ()。
	// writeIdx >= 0 时该段是写目标：不补 ()，由调用方在函数体外追加写载荷。
	// 段后已是 '('（用户已显式写调用式，如 o.mid.b.v() 的 v）→ 该段不重复补，
	// 但链上其它 sig 段（如 b）仍要补——这是"逐段判断"规则的关键。
	emitChain := func(from, to int, segs []int, writeIdx int) {
		for k := from; k <= to; k++ {
			out = append(out, toks[k])
			if k == writeIdx || !isSigSeg(segs, k) {
				continue
			}
			if n := nextSig(toks, k+1); n >= 0 && toks[n].Text == "(" {
				continue // 已是调用
			}
			out = append(out, tokOp("(", toks[k].Pos), tokOp(")", toks[k].Pos))
		}
	}
	// emitExpr 按「纯读」改写 [from,to) 区间内的 sig 字段链（补 ()），非 sig token
	// 原样搬运。用于赋值右侧 `p.x = <expr>`：expr 里的 sig 字段读（如 s.y）必须
	// 补 () 才是取值，否则原样搬运会把 Signal 函数当值传入，产出非法 Go/函数地址。
	emitExpr := func(from, to int) {
		for k := from; k < to; k++ {
			chain, ok := resolveSignalChainEx(toks, k, toks[k].Pos, b, tbl, to, true)
			if !ok || len(chain.segs) == 0 {
				out = append(out, toks[k])
				continue
			}
			emitChain(k, chain.tailIdx, chain.segs, -1)
			k = chain.tailIdx
		}
	}
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		// skipCalls=true：中间 sig 段用户可能已显式写调用括号（m.leaf().v），
		// 不跳过就会在 leaf() 的 '(' 处断链、走不到链尾 v，写操作漏改写。
		// emitChain 对"段后已有 ()"不重复补，故跳过是安全的。
		chain, ok := resolveSignalChainEx(toks, i, toks[i].Pos, b, tbl, 0, true)
		if !ok || len(chain.segs) == 0 {
			// 第十二轮 §4.5 立规矩：索引链元素类型推不出、链尾字段名唯一命中
			// sig 字段时，不能静默输出裸 selector（Go 会打印 Signal 函数地址），
			// 报明确诊断让用户显式标注或改用切片变量。
			if diags != nil {
				if field, hit := silentIndexedSignalField(toks, i, 0, tbl, b); hit {
					AppendDiag(diags, toks[i].Pos, "signal-field-index-unknown",
						"无法推断索引元素的类型，字段 "+field+" 是 sig 字段但读未被改写；请显式标注元素类型或改用切片变量")
				}
			}
			out = append(out, t)
			continue
		}
		fieldIdx := chain.tailIdx
		// 若链上所有 sig 段后都已是 '('（用户已显式写全调用式，如 p.name()），
		// 整条链无需改动。否则继续——中间 sig 段可能仍缺 ()（如 o.mid.b.v() 的 b）。
		allCalled := true
		for _, s := range chain.segs {
			n := nextSig(toks, s+1)
			if n < 0 || toks[n].Text != "(" {
				allCalled = false
				break
			}
		}
		if allCalled {
			out = append(out, t)
			continue
		}

		// 找 selector 之后紧跟的运算符（跳过空白）
		opIdx := nextSig(toks, fieldIdx+1)
		op := ""
		if opIdx >= 0 {
			candidate := toks[opIdx].Text
			if IsWriteOp(candidate) {
				op = candidate
			}
		}

		if op == "" || !chain.tailIsSig {
			// 纯读，或链尾不是 sig（链式中间段是 sig 也要补 ()）：
			// 对整个链的每个 sig 段补 ()，消费整条链。
			// Bug 02（C2 漏网形态）：若写目标是非 sig 字段、但访问链中间经过 sig 字段
			// （如 h.s.n = 2，h.s 是 sig 字段持有 struct），改写后会产出 h.s().n = 2
			// ——对函数结果取字段赋值，是非法 Go。checkSignalValueDeepWrite 只认 sig
			// 变量（isSignalRefAt），这类 sig 字段中间段命不中，故在此补诊断。
			// 只读（op == ""）正常，不报。
			if op != "" && len(chain.segs) > 0 && diags != nil {
				chainText := exprText(toks, i, fieldIdx+1)
				lastSig := chain.segs[len(chain.segs)-1]
				sigChainText := exprText(toks, i, lastSig+1) // 如 h.s（到最后一个 sig 段）
				AppendDiag(diags, toks[i].Pos, "signal-deep-write",
					"sig 字段持有的复合值不支持字段直接赋值（"+chainText+
						"）；请整体替换后写回 sig，如 "+sigChainText+"(新值)")
			}
			emitChain(i, fieldIdx, chain.segs, -1)
			i = fieldIdx
			continue
		}

		// 写 / 复合写：链尾是 sig（写目标），整体消费 `recv.chain op expr`。
		// 中间 sig 段仍补 ()，链尾作为写目标不补、改写成 p.name(...)。
		end := opIdx + 1
		if op != "++" && op != "--" {
			end = signalExprEnd(toks, opIdx+1)
		}
		p := toks[fieldIdx].Pos
		emitChain(i, fieldIdx, chain.segs, fieldIdx)
		out = append(out, tokOp("(", p))

		switch {
		case op == "++" || op == "--":
			binop := "+"
			if op == "--" {
				binop = "-"
			}
			// p.name(p.name() + 1)：读回整条链。链尾由下面的 tokOp("()") 补，
			// 中间的 sig 段由 emitChain 补（writeIdx=fieldIdx 让链尾不重复补）。
			emitChain(i, fieldIdx, chain.segs, fieldIdx)
			out = append(out, tokOp("()", p), tokSpace(" ", p), tokOp(binop, p), tokSpace(" ", p), tokOp("1", p))
		case isAssignOp(op):
			emitExpr(opIdx+1, end) // 右侧 sig 字段读补 ()
		default:
			binop := strings.TrimSuffix(op, "=")
			emitChain(i, fieldIdx, chain.segs, fieldIdx)
			out = append(out, tokOp("()", p), tokSpace(" ", p), tokOp(binop, p), tokSpace(" ", p))
			emitExpr(opIdx+1, end) // 右侧 sig 字段读补 ()
		}
		out = append(out, tokOp(")", p))
		i = end - 1
	}
	return out
}

// ---------- 构造包装 ----------

// signalPassthrough 描述一个「已是 sig、构造时直通」的值表达式区间。
type signalPassthrough struct {
	from, to int     // 直通 token 区间（开区间）；gen 为空时有效
	gen      []Token // 非空时直接用作载荷（读写 lambda / 裸 getter），忽略 from/to
}

// signalExprPassthrough 判断 [from,to) 的值表达式是否已是 sig，返回直通区间。
//
// 关键场景（保鲜语义）：源 sig 变量 src 传给 sig 字段时，transformSignals
// 会先把读取 src 改写成 src()；此时必须「剥离 ()、传 getter 本身」，否则
// Signal.New(src()) 只是把当前值快照一遍，src 后续变化不再反映到字段。
//
// 识别四种形态：
//   - sigVar() 且 sigVar 是 sig/computed 绑定 → 直通 sigVar（剥离 ()）；
//   - sigVar 裸标识符且是 sig/computed 绑定 → 直通 sigVar；
//   - recv.field() 且 field 是 receiver 类型上的 sig 字段 → 直通 recv.field（剥离 ()）；
//   - Signal.New(...) / Signal.Computed(...) 等 Signal.xxx 调用 → 整段原样直通。
//
// 前置：本函数须在 rewriteSignalFieldRefs 之后运行——此时 sig 字段读已被改写成
// 调用式 p.a()，本函数剥离 () 还原 getter 本身；若在之前运行只会看到裸 p.a，
// 直通后会被随后的 rewrite 改成 p.a()（快照，静默冻结，第六轮遗留缺陷）。
func signalExprPassthrough(toks []Token, from, to int, b *Bindings, tbl signalFieldTable) (signalPassthrough, bool) {
	first := nextSigIn(toks, from, to)
	if first < 0 {
		return signalPassthrough{}, false
	}
	t := toks[first]

	// recv.chain.field() → sig 字段链透传（第九轮统一入口 signalChainGetter）。
	// 形态：[receiver 链] . field ( )，sig 段已被改写补上 ()。分三档：
	//   中间有 sig 段 + 链尾 sig → 读写合一 lambda（重新走链保鲜）；
	//   中间有 sig 段 + 链尾普通   → 裸 getter；
	//   单段链尾 sig                → 剥 () 裸透传（沿用旧行为，零开销）。
	// 与 JSX 侧 pureSignalRead 共用 signalChainGetter 判据，避免判据分裂。
	if t.Kind == Ident {
		if gen, ok := signalChainGetter(toks, first, to, b, tbl, t.Pos); ok {
			return signalPassthrough{gen: gen}, true
		}
	}

	// src() → 剥离 () 直通 src（保鲜的核心）
	if t.Kind == Ident && b != nil {
		lp := nextSigIn(toks, first+1, to)
		if lp >= 0 && toks[lp].Text == "(" {
			rp := matchDelim(toks, lp, "(", ")")
			// 必须恰好是 sigVar()（右括号后到 to 无其他有效 token）
			if rp > lp && nextSigIn(toks, rp+1, to) < 0 {
				if bd := b.ResolveAt(t.Text, t.Pos); bd != nil &&
					(bd.Kind == BkSignal || bd.Kind == BkComputed) {
					return signalPassthrough{from: first, to: lp}, true // 去掉 ()
				}
			}
		}
	}

	// 裸 sigVar 标识符
	if t.Kind == Ident && nextSigIn(toks, first+1, to) < 0 && b != nil {
		if bd := b.ResolveAt(t.Text, t.Pos); bd != nil &&
			(bd.Kind == BkSignal || bd.Kind == BkComputed) {
			return signalPassthrough{from: first, to: first + 1}, true
		}
	}

	// Signal.New(...) / Signal.Computed(...) / Signal.xxx 调用 → 整段直通
	if t.is("Signal") {
		if dot := nextSigIn(toks, first+1, to); dot >= 0 && toks[dot].Text == "." {
			// prevSigIn 的 end 是「包含」端点：传 to-1，避免把区间外的 token
			// （如复合字面量的 '}'）误计入直通区间导致产物多出一个 '}'。
			last := prevSigIn(toks, to-1, from)
			if last >= from && last < to {
				return signalPassthrough{from: first, to: last + 1}, true
			}
		}
	}
	return signalPassthrough{}, false
}

// exprHasSignalRead 判断 [from,to) 是否读取了任何 sig（sig 变量或 sig 字段），
// 用统一入口 resolveSignalSel 判定 selector、用 Bindings 判定 sig 变量。
// 用途：区分「纯普通变量/普通字段」（用裸 getter 每次读最新）与
// 「含 sig 读的派生表达式」（用 Signal.Computed 登记依赖并缓存）——
// Computed 只在其依赖的 sig 变化时重算，若表达式里没有 sig 读，
// 它会把首值永久缓存，普通变量后续改动就反映不出来（第八轮用户诉求）。
func exprHasSignalRead(toks []Token, from, to int, b *Bindings, tbl signalFieldTable, posOverride Pos) bool {
	posAt := func(t Token) Pos {
		if posOverride.valid() {
			return posOverride
		}
		return t.Pos
	}
	for i := from; i < to; i++ {
		if toks[i].Kind != Ident {
			continue
		}
		// sig 变量读 ident()
		if b != nil {
			lp := nextSigIn(toks, i+1, to)
			if lp >= 0 && toks[lp].Text == "(" {
				if bd := b.ResolveAt(toks[i].Text, posAt(toks[i])); bd != nil &&
					(bd.Kind == BkSignal || bd.Kind == BkComputed) {
					return true
				}
			}
		}
		// sig 字段 selector 读 recv.field()（调用式，field 后跟 '('）
		if sel, ok := resolveSignalSel(toks, i, posAt(toks[i]), b, tbl, to); ok {
			after := nextSigIn(toks, sel.fieldIdx+1, to)
			if after >= 0 && toks[after].Text == "(" {
				return true
			}
		}
	}
	return false
}

// signalComputedCall 生成 Signal.Computed(func() T { return <expr> }) token 序列，
// 用于手写构造的派生档（与 JSX signalFieldPropTokens 的派生档语义一致：保鲜）。
func signalComputedCall(T string, p Pos, expr []Token) []Token {
	out := append(signalCallPrefix("Computed", p),
		tokIdent("func", p), tokOp("(", p), tokOp(")", p), tokSpace(" ", p))
	out = append(out, tokensForType(T, p)...)
	out = append(out, tokSpace(" ", p), tokOp("{", p), tokSpace(" ", p), tokIdent("return", p), tokSpace(" ", p))
	for _, t := range expr {
		if t.Kind == EOF {
			continue
		}
		out = append(out, t)
	}
	out = append(out, tokSpace(" ", p), tokOp("}", p), tokOp(")", p))
	return out
}

// signalGetterCall 生成裸 getter `func(...T) T { return <expr> }` token 序列。
// 用于「纯普通变量/普通字段」表达式：Signal[T] 底层是 func(...T) T，函数字面量
// 可直接赋值；每次读都重新求值，普通变量后续改动能反映——这正是用户诉求
// （普通变量用函数返回，不感知 sig 差异）。与 Computed 的区别：不缓存、不登记
// 依赖，适合没有 sig 读的表达式（这类表达式本就无依赖可登记）。
func signalGetterCall(T string, p Pos, expr []Token) []Token {
	out := []Token{
		tokIdent("func", p), tokOp("(", p), tokOp("...", p),
	}
	out = append(out, tokensForType(T, p)...)
	out = append(out, tokOp(")", p), tokSpace(" ", p))
	out = append(out, tokensForType(T, p)...)
	out = append(out, tokSpace(" ", p), tokOp("{", p), tokSpace(" ", p), tokIdent("return", p), tokSpace(" ", p))
	for _, t := range expr {
		if t.Kind == EOF {
			continue
		}
		out = append(out, t)
	}
	out = append(out, tokSpace(" ", p), tokOp("}", p))
	return out
}

// signalRWGetterCall 生成读写合一 lambda（第九轮新规则）：
//
//	func(arg ...T) T {
//	    if len(arg) > 0 {
//	        return <chain>(arg...)
//	    }
//	    return <chain>()
//	}
//
// <chain> 是已改写的链 token（sig 段已带 ()），链尾是 sig 字段：最后一段
// 形如 .c，读分支补 ()、写分支补 (arg...)。lambda 整体是 func(...T) T，可直接
// 赋给 Signal[T]。中间 sig 段（如 b()）在每次调用时重新求值，故 receiver 随
// 中间 sig 变化而保鲜——这是相对「剥 () 裸透传」的关键修正。
func signalRWGetterCall(T string, p Pos, chain []Token) []Token {
	out := []Token{
		tokIdent("func", p), tokOp("(", p), tokIdent("arg", p), tokSpace(" ", p), tokOp("...", p),
	}
	out = append(out, tokensForType(T, p)...)
	out = append(out, tokOp(")", p), tokSpace(" ", p))
	out = append(out, tokensForType(T, p)...)
	out = append(out, tokSpace(" ", p), tokOp("{", p), tokSpace(" ", p))
	// if len(arg) > 0 {
	out = append(out,
		tokIdent("if", p), tokSpace(" ", p), tokIdent("len", p), tokOp("(", p),
		tokIdent("arg", p), tokOp(")", p), tokSpace(" ", p), tokOp(">", p),
		tokSpace(" ", p), tokOp("0", p), tokSpace(" ", p), tokOp("{", p), tokSpace(" ", p))
	// return <chain>(arg...)
	out = append(out, tokIdent("return", p), tokSpace(" ", p))
	out = append(out, chain...)
	out = append(out, tokOp("(", p), tokIdent("arg", p), tokOp("...", p), tokOp(")", p))
	// if 块闭合后必须换行，否则 `} return` 缺语句分隔符导致语法错误。
	out = append(out, tokSpace(" ", p), tokOp("}", p), tokNewline(p))
	// return <chain>()
	out = append(out, tokIdent("return", p), tokSpace(" ", p))
	out = append(out, chain...)
	out = append(out, tokOp("(", p), tokOp(")", p))
	out = append(out, tokSpace(" ", p), tokOp("}", p))
	return out
}

// signalChainGetter 把一段「已改写的 sig 字段链读」转成可透传的 getter。
// toks[from:to] 应形如 o.mid.b().c() 或 p.name()（sig 段已被改写补上 ()）。
// 返回三档（第九轮规则）：
//
//  1. 链中间有 sig 段 + 链尾是 sig → 读写合一 lambda（signalRWGetterCall），
//     每次读写重新走整条链，中间 sig 变化保鲜；
//  2. 链中间有 sig 段 + 链尾是普通字段 → 裸 getter func(...T) T { return chain }，
//     不生成写分支（用调用点类型参数 T 构造）；
//  3. 无中间 sig 段（单段链尾 sig）→ 剥掉链尾 () 直接透传 getter 本身，
//     零开销（p.name 本身已是 Signal[T]）。
//
// ok=false 表示这段不是「链中间含 sig 的链读」或无法可靠判定，调用方按原逻辑处理。
//
// recvPos 为 Bindings 查询锚点（手写用 token.Pos，JSX 用 ctx.jsxPos）；limit 为扫描右界。
func signalChainGetter(toks []Token, from, to int, b *Bindings, tbl signalFieldTable, recvPos Pos) ([]Token, bool) {
	if !tbl.hasSignalFields() || from < 0 || to <= from || to > len(toks) {
		return nil, false
	}
	// 链首须是标识符（调用结果 getP().a 已在调用方剥离或另行处理）。
	first := nextSigIn(toks, from, to)
	if first < 0 || first >= to || toks[first].Kind != Ident || isGoKeyword(toks[first].Text) {
		return nil, false
	}
	// 用「跳过已补 ()」的解析走到真正链尾。
	chain, ok := resolveSignalChainEx(toks, first, recvPos, b, tbl, to, true)
	if !ok || len(chain.segs) == 0 {
		return nil, false
	}
	// 完整性校验：[first,to) 去空白/注释后必须恰好是「标识符 → (.字段 [()])*」，
	// 不能夹带运算符/字面量，否则 p.a() + p.b() 之类派生表达式会被误判成链读。
	// 同时判定链尾是否带 ()（sig 字段被改写补括号；普通字段没有）。
	if !isWholeSignalChain(toks, first, to, chain) {
		return nil, false
	}
	// 中间 sig 段 = segs 中除链尾以外的段。
	midSig := false
	for _, s := range chain.segs {
		if s != chain.tailIdx {
			midSig = true
			break
		}
	}
	// 单段链（仅链尾 sig）：剥掉链尾 () 裸透传，保持零开销。
	if !midSig {
		// 定位链尾字段后的 ()，剥掉它返回链前缀。
		lp := nextSigIn(toks, chain.tailIdx+1, to)
		if lp >= 0 && lp < to && toks[lp].Text == "(" {
			return append([]Token{}, toks[first:lp]...), true
		}
		return nil, false
	}

	// 链中间有 sig 段：构造链 token（去括号、仅保留字段与 '.'，每段 sig 后补 ()）。
	// 方案：取 [first, tailIdx] 的字段结构，对其中每个 sig 段补 ()，普通字段保持。
	chainToks := buildRewrittenChainTokens(toks, first, chain, to)
	p := toks[first].Pos

	if !chain.tailIsSig {
		// 链尾普通字段 + 中间 sig：裸 getter，无写分支。T 由调用点类型参数提供，
		// 这里从链尾字段的声明类型推导（普通字段类型即其本身）。
		T := chain.tailDeclType(tbl)
		if T == "" {
			T = anyTypeText
		}
		return signalGetterCall(T, p, chainToks), true
	}

	// 链尾 sig + 中间 sig：读写合一 lambda。T = 链尾 sig 字段的元素类型。
	T := chain.tailElementType(tbl)
	if T == "" {
		T = anyTypeText
	}
	return signalRWGetterCall(T, p, chainToks), true
}

const anyTypeText = "any"

// isWholeSignalChain 校验 [from,to) 去空白/注释后恰好是一条 selector 链：
// ident (. field [()])* ——链首标识符，其后每段是 '.' + 字段名，字段名后可跟一对
// 空调用括号 ()（sig 段被改写补括号的形态）。任何运算符、字面量、非空调用参数
// 都判定失败，确保 p.a() + p.b() 之类派生表达式不被 signalChainGetter 误吞。
//
// chain 提供已解析的字段下标，用于核对每段位置；同时要求 to 之前的所有有效 token
// 都被链结构覆盖。
func isWholeSignalChain(toks []Token, from, to int, chain signalChain) bool {
	// 收集 [from,to) 的有效 token 下标。
	var sig []int
	for k := from; k < to; k++ {
		switch toks[k].Kind {
		case Space, Newline, Comment, EOF:
			continue
		}
		sig = append(sig, k)
	}
	if len(sig) < 3 || sig[0] != from {
		return false
	}
	// 逐 token 走：期望 ident，然后 (. ident [( )])* 反复，记录最后字段名下标。
	// 第十轮 P1-5：链首/字段名后可跟零个或多个索引 [...]，跳过其内部任意表达式
	// （m["k"].v / s[0][0].a 都要接受）；索引只在链中间，链尾仍是字段名。
	i := 1 // sig[0] 是链首 ident（调用方已确认）
	lastFieldIdx := -1
	// skipIndex 跳过 sig[i] 起始的 [...]（按有效 token 计嵌套的 '['/']'）。
	skipIndex := func() bool {
		if i >= len(sig) || toks[sig[i]].Text != "[" {
			return false // 没有索引
		}
		depth := 0
		for i < len(sig) {
			switch toks[sig[i]].Text {
			case "[":
				depth++
			case "]":
				depth--
				if depth == 0 {
					i++
					return true
				}
			}
			i++
		}
		return false // 括号不闭合
	}
	// 链首 ident 后可有索引（m["k"]）。
	for skipIndex() {
	}
	for i < len(sig) {
		if toks[sig[i]].Text != "." {
			return false
		}
		i++
		if i >= len(sig) || toks[sig[i]].Kind != Ident || isGoKeyword(toks[sig[i]].Text) {
			return false
		}
		lastFieldIdx = sig[i]
		i++
		// 字段名后可选一对空调用括号 ()。
		if i+1 < len(sig) && toks[sig[i]].Text == "(" && toks[sig[i+1]].Text == ")" {
			i += 2
		}
		// 字段名/调用后也可有索引（下一层的 receiver），直到遇到 '.' 或结束。
		for skipIndex() {
		}
	}
	// 扫描必须恰好走完所有有效 token，且最后字段名与类型解析的链尾一致。
	return i == len(sig) && lastFieldIdx == chain.tailIdx
}

// buildRewrittenChainTokens 重建一条可读的链 token 序列：
// 取链首到链尾的字段与 '.'，对每个 sig 段补 ()（若原 token 已有则不重复）。
// 用于把改写后的链规范化后嵌入 getter / lambda 体。
func buildRewrittenChainTokens(toks []Token, first int, chain signalChain, to int) []Token {
	out := make([]Token, 0, chain.tailIdx-first+4)
	sigSet := make(map[int]bool, len(chain.segs))
	for _, s := range chain.segs {
		sigSet[s] = true
	}
	for k := first; k <= chain.tailIdx && k < to; k++ {
		t := toks[k]
		if t.Kind == Space || t.Kind == Newline || t.Kind == Comment || t.Kind == EOF {
			continue
		}
		out = append(out, t)
		// sig 段后补 ()；若后面已是 '(' 则不重复。
		if sigSet[k] {
			n := nextSigIn(toks, k+1, to)
			if n < 0 || toks[n].Text != "(" {
				out = append(out, tokOp("(", t.Pos), tokOp(")", t.Pos))
			}
		}
	}
	return out
}

// tailDeclType 返回链尾字段的声明类型文本（普通字段），供裸 getter 的 T 推导。
func (c signalChain) tailDeclType(tbl signalFieldTable) string {
	if ft := tbl.fieldTypeOf(c.tailRecvType, c.tailField); ft != "" {
		return ft
	}
	return ""
}

// tailElementType 返回链尾 sig 字段的元素类型 T。
// 注意：fieldType 返回的是字段声明文本（如 "string"、"*User"），本身就是信号元素类型，
// 不能再走 bareFieldType——后者会把 string/int 等内建类型剥成空串。
// 仅当 fieldType 未命中（退化取 all 表的 Signal.Signal[T]）时才需剥一层。
func (c signalChain) tailElementType(tbl signalFieldTable) string {
	if ft := tbl.fieldType(c.tailRecvType, c.tailField); ft != "" {
		return ft
	}
	return bareFieldType(tbl.fieldTypeOf(c.tailRecvType, c.tailField))
}

// compositeLitInfo 描述一处 `TypeName{ ... }` 具名复合字面量。
type compositeLitInfo struct {
	typeName string
	open     int
	close    int
}

// wrapSignalFieldLiterals 对具名 struct 复合字面量里的 sig 字段值自动包装三档
// （透传 getter / 字面量 Signal.New / 派生 Signal.Computed），只对命中字段动手。
//
// 递归下降实现（第七轮 §5）：早期版本用「收集全局替换 + 原始下标从后往前应用」，
// 兄弟级替换没问题，但嵌套字面量时外层区间端点落在内层替换之后，内层改变长度后
// 外层端点错位，吞掉 ','、'}' 生成非法 Go。改为一次扫描就地构造新 token 切片：
// 每处理一个字段值先递归处理其内部嵌套字面量，得到 newVal 再据此生成载荷，
// 全程用局部切片下标，不再有跨层的原始下标漂移。
func wrapSignalFieldLiterals(toks []Token, b *Bindings, tbl signalFieldTable) []Token {
	if !tbl.hasSignalFields() {
		return toks
	}
	out, changed := wrapLitsInRange(toks, 0, len(toks), b, tbl)
	if !changed {
		return toks
	}
	return out
}

// wrapLitsInRange 递归扫描 [from,to)，构造性地返回处理后的 token 切片。
// changed 报告是否发生过任何包装（无变化则返回原切片，零分配）。
func wrapLitsInRange(toks []Token, from, to int, b *Bindings, tbl signalFieldTable) ([]Token, bool) {
	out := make([]Token, 0, to-from)
	changed := false
	i := from
	for i < to {
		// 定位下一个具名字面量起点 i..cursor（非字面量 token 原样搬运）。
		lit, ok := namedLitAt(toks, i, to)
		if !ok {
			out = append(out, toks[i])
			i++
			continue
		}
		// 搬运 类型名 与 '{'（含两者之间的空白）。
		for k := i; k <= lit.open; k++ {
			out = append(out, toks[k])
		}
		// 递归处理 body，逐字段包装。
		if tbl.hasSignalFieldsOf(lit.typeName) {
			body, ch := wrapLitBody(toks, lit, b, tbl)
			out = append(out, body...)
			changed = changed || ch
		} else {
			// 本类型无 sig 字段：body 里仍可能有别的具名字面量，递归下探。
			body, ch := wrapLitsInRange(toks, lit.open+1, lit.close, b, tbl)
			out = append(out, body...)
			changed = changed || ch
		}
		// 搬运 '}'。
		out = append(out, toks[lit.close])
		i = lit.close + 1
	}
	return out, changed
}

// wrapLitBody 处理一个已知含 sig 字段的具名字面量的 body（open+1 .. close），
// 返回处理后的 token 切片。段间的 ','/空白 原样保留；每个字段段的值先递归处理
// 嵌套字面量，再做三档判定（见 wrapLitSeg）。
func wrapLitBody(toks []Token, lit compositeLitInfo, b *Bindings, tbl signalFieldTable) ([]Token, bool) {
	out := make([]Token, 0, lit.close-lit.open-1)
	changed := false
	cursor := lit.open + 1
	for _, seg := range splitTopLevelSegs(toks, lit.open+1, lit.close) {
		// 段间分隔（前一段结束到本段起点，含顶层 ',' 与空白）原样搬运。
		if seg[0] > cursor {
			out = append(out, toks[cursor:seg[0]]...)
		}
		segToks, ch := wrapLitSeg(toks, lit.typeName, seg, b, tbl)
		out = append(out, segToks...)
		changed = changed || ch
		cursor = seg[1]
	}
	// 末段到 '}' 之间的分隔 token 原样搬运。
	if cursor < lit.close {
		out = append(out, toks[cursor:lit.close]...)
	}
	return out, changed
}

// wrapLitSeg 处理单个字段段 [s,e)（`field : value`）：先递归处理 value 内部嵌套
// 字面量得到 newVal，再按三档生成载荷；非 sig 字段只递归下探、原样搬运。
// stripSoleSignalShorthand 处理 `P{v}` 位置简写（P 唯一字段是 sig 字段）：
// 段 [s,e) 去空白后若恰是 `Ident ( )` 且 Ident 是 sig 读，则剥掉 () 保留
// getter 本身，使 P{v()} → P{v}（sig 字段需要 Signal[T] 而非读出的 T）。
// 非该形态返回 (nil, false)。
func stripSoleSignalShorthand(toks []Token, s, e int, b *Bindings) ([]Token, bool) {
	idx := -1
	for k := s; k < e; k++ {
		if toks[k].Kind == Space || toks[k].Kind == Newline || toks[k].Kind == Comment {
			continue
		}
		if idx < 0 {
			idx = k
			continue
		}
		// 首个有效 token 后只允许 '(' ')'（sig 读调用）或空白。
		if toks[k].Text != "(" && toks[k].Text != ")" {
			return nil, false
		}
	}
	if idx < 0 || toks[idx].Kind != Ident || isGoKeyword(toks[idx].Text) {
		return nil, false
	}
	if b == nil || !isSignalRefAt(b, toks[idx].Text, toks[idx].Pos) {
		return nil, false
	}
	return []Token{toks[idx]}, true
}

func wrapLitSeg(toks []Token, typeName string, seg [2]int, b *Bindings, tbl signalFieldTable) ([]Token, bool) {
	s, e := seg[0], seg[1]
	// 段内找顶层 ':'（字段值可能是复合字面量，须按深度跳过内部 ':'）。
	colon := -1
	depth := 0
	for k := s; k < e; k++ {
		switch toks[k].Text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			if depth > 0 {
				depth--
			}
		case ":":
			if depth == 0 {
				colon = k
			}
		}
	}
	if colon < 0 {
		// B7：位置简写 `P{v}`（P 只有一个字段且是 sig 字段）——transformSignals
		// 已把 sig 变量 v 补成 v()（string），但 sig 字段要的是 getter 本身
		// （Signal[string]）。仅当类型恰有一个字段且它是 sig 字段时安全剥 ()。
		// 多字段布局简写无法确定 v 落在哪个位置，保持原样（显式键 P{a: v} 可用）。
		if len(tbl.all[typeName]) == 1 && len(tbl.sig[typeName]) == 1 {
			if stripped, ok := stripSoleSignalShorthand(toks, s, e, b); ok {
				return stripped, true
			}
		}
		return wrapLitsInRange(toks, s, e, b, tbl)
	}
	nameIdx := nextSigIn(toks, s, colon)
	if nameIdx < 0 || toks[nameIdx].Kind != Ident || !tbl.has(typeName, toks[nameIdx].Text) {
		return wrapLitsInRange(toks, s, e, b, tbl) // 非 sig 字段
	}
	field := toks[nameIdx].Text
	p := toks[nameIdx].Pos

	valFrom := nextSigIn(toks, colon+1, e)
	if valFrom < 0 || valFrom >= e {
		return toks[s:e], false
	}
	newVal, _ := wrapLitsInRange(toks, valFrom, e, b, tbl)
	// 段前缀 `field :`（含空白）原样搬运；载荷基于 newVal 生成。
	out := make([]Token, 0, len(newVal)+4)
	out = append(out, toks[s:valFrom]...)

	// 形态判定基于 newVal（递归已把内部嵌套字面量就地替换），下标 0..len。
	if pass, ok := signalExprPassthrough(newVal, 0, len(newVal), b, tbl); ok {
		if len(pass.gen) > 0 {
			// 第九轮：链中间含 sig 段的链读生成读写 lambda / 裸 getter。
			// 生成 token 无对应的原始区间，直接追加；尾随注释从段尾补回。
			out = append(out, pass.gen...)
			for k := 0; k < len(newVal); k++ {
				if newVal[k].Kind == Comment {
					out = append(out, tokSpace(" ", p), newVal[k])
				}
			}
		} else {
			out = append(out, newVal[:pass.to]...)
			// P3-1：直通档只取 pass.to 之前的 getter，但 pass.to 之后到段尾之间可能
			// 还有尾随注释（如 `P{a: src /* note */}`）。pass.to 指向被剥掉的 '('
			// （调用式如 src()）或第一个 token 之后（裸 getter），其后只可能是
			// '(' ')' 调用括号 + 空白/换行/注释。这里只补回空白/换行/注释，
			// 跳过调用括号（补回会破坏剥 () 的保鲜语义），保住注释又不引入语法。
			for k := pass.to; k < len(newVal); k++ {
				kind := newVal[k].Kind
				if kind == Space || kind == Newline || kind == Comment {
					out = append(out, newVal[k])
				}
			}
		}
		return out, true
	}
	vs, ve := 0, len(newVal)
	for vs < ve && (newVal[vs].Kind == Space || newVal[vs].Kind == Newline) {
		vs++
	}
	for ve > vs && (newVal[ve-1].Kind == Space || newVal[ve-1].Kind == Newline) {
		ve--
	}
	// sig 字段值统一分档（档位表见文件顶部，JSX / 手写两处共用同一入口）。
	// 透传档已在上面认领；其余交 buildSignalFieldValue，杜绝忽略参数的假 sig。
	T := tbl.fieldType(typeName, field)
	out = append(out, buildSignalFieldValue(T, p, newVal, vs, ve, b, tbl, toks[valFrom].Pos)...)
	return out, true
}

// tokensArePlainLiteral 判断 token 区间是否为纯字面量常量（数字/字符串/rune/bool/nil，
// 可带前置一元 '-'/'+'）。这类值不会变化，构造 sig 字段时用 Signal.New 即可；
// 其余（变量、字段 selector、函数调用）一律用 Computed 包成函数保鲜。
func tokensArePlainLiteral(toks []Token) bool {
	var s []Token
	for _, t := range toks {
		if t.Kind == Space || t.Kind == Newline || t.Kind == Comment || t.Kind == EOF {
			continue
		}
		s = append(s, t)
	}
	if len(s) == 0 {
		return false
	}
	i := 0
	if (s[0].Text == "-" || s[0].Text == "+") && len(s) >= 2 {
		i = 1
	}
	if len(s)-i != 1 {
		return false
	}
	t := s[i]
	switch t.Kind {
	case Number, String, Rune:
		return true
	case Ident:
		return t.Text == "true" || t.Text == "false" || t.Text == "nil"
	}
	return false
}

// sigValueTier 是 sig 字段构造值的语义档位（见文件顶部档位表）。
// 单一事实来源：JSX 侧与手写侧共用 classifySigValue + buildSignalFieldValue。
type sigValueTier int

const (
	sigValPassthrough sigValueTier = iota // 已是 sig，透传（调用方先判）
	sigValLiteral                         // 纯字面量常量 → Signal.New
	sigValComposite                       // 复合字面量构造 → Signal.New（一次构造）
	sigValDerived                         // 含 sig 读 → Signal.Computed（只读）
	sigValPlainVar                        // 单个普通变量/selector → Signal.LockedGetter（跟随+加锁）
	sigValSnapshot                        // 其它表达式 → Signal.New 快照（绝不假 sig）
)

// classifySigValue 对 [from,to) 的值表达式分档。调用方须先排除透传档
// （signalExprPassthrough / pureSignalRead 已认领的「本身是 sig」形态）。
//
// 判定顺序（先具体后泛化）：
//  1. 纯字面量常量 → 档2；
//  2. 复合字面量构造（以 '}' 结尾）→ 档3；
//  3. 含 sig 读 → 档4；
//  4. 单个可赋值变量/selector → 档5；
//  5. 其它 → 档6 快照。
func classifySigValue(toks []Token, from, to int, b *Bindings, tbl signalFieldTable, pos Pos) sigValueTier {
	if tokensArePlainLiteral(toks[from:to]) {
		return sigValLiteral
	}
	if isCompositeLitExpr(toks, from, to) {
		return sigValComposite
	}
	if exprHasSignalRead(toks, from, to, b, tbl, pos) {
		return sigValDerived
	}
	if assignableRef(toks, from, to, b, pos) != nil {
		return sigValPlainVar
	}
	return sigValSnapshot
}

// isCompositeLitExpr 判断 [from,to) 是否是一个复合字面量构造表达式：
// T{...} / pkg.T{...} / &T{...} / []T{...} / map[K]V{...} / struct{...}{...}。
// 特征：去空白后以 '}' 结尾，且存在与之匹配的 '{'。这类表达式应「构造一次」
// （Signal.New），而非包成每次读都重建结构体的裸 getter（P1-A 根因）。
func isCompositeLitExpr(toks []Token, from, to int) bool {
	last := prevSigIn(toks, to-1, from)
	if last < from || toks[last].Text != "}" {
		return false
	}
	// 从末尾 '}' 往前找匹配的 '{'（跳过内层已闭合的括号）。
	depth := 0
	for i := last; i >= from; i-- {
		switch toks[i].Text {
		case "}", ")":
			depth++
		case "{", "(":
			depth--
			if depth == 0 {
				// 匹配到最外层 '{'。它之前须有类型 token（标识符或 ']' 等），
				// 否则可能是函数体等其它结构。
				if i > from {
					prev := prevSigIn(toks, i-1, from)
					if prev >= from && (toks[prev].Kind == Ident || toks[prev].Text == "]" || toks[prev].Text == "}") {
						return true
					}
				}
				return false
			}
		}
	}
	return false
}

// assignableRef 判断 [from,to) 是否是「单个可赋值引用」（裸变量或 x.field 形态），
// 返回可直接作为赋值左值的 token 区间（开区间下标，相对 toks），否则 nil。
// 可赋值是「可写 getter」写分支生效的前提：func(arg ...T) T { if len(arg)>0 { <ref> = arg[0] }; return <ref> }。
//
// 限定形态：
//   - 单个标识符（局部变量/参数），且不是 const/类型名；
//   - 单级 selector x.field（x 为标识符），用于 q.title 这类普通字段。
//
// 更深的链、带下标/调用/运算的表达式不认——避免生成对临时值的非法赋值。
func assignableRef(toks []Token, from, to int, b *Bindings, pos Pos) *[2]int {
	sig := make([]int, 0, 4)
	for i := from; i < to; i++ {
		switch toks[i].Kind {
		case Space, Newline, Comment, EOF:
			continue
		}
		sig = append(sig, i)
	}
	if len(sig) == 0 || toks[sig[0]].Kind != Ident || isGoKeyword(toks[sig[0]].Text) {
		return nil
	}
	// 单个标识符：确认非 const（const 不可写）。
	if len(sig) == 1 {
		if b != nil {
			if bd := b.ResolveAt(toks[sig[0]].Text, pos); bd != nil && bd.Kind == BkConst {
				return nil
			}
		}
		return &[2]int{sig[0], sig[0] + 1}
	}
	// 单级 selector：x.field（3 个有效 token：ident '.' ident）。
	if len(sig) == 3 && toks[sig[1]].Text == "." && toks[sig[2]].Kind == Ident {
		return &[2]int{sig[0], sig[2] + 1}
	}
	return nil
}

// signalLockKey 为「跟随同一变量」的档5 getter 生成稳定的共享锁 key（第十一轮 N-3，
// 第十二轮 P3-G 增强）。身份 = 根标识符名 + 声明位置（DeclPos.Offset）：
// 同一变量被多个字段引用、或在多个实例里构造时，ResolveAt 都解析到同一 Binding
// → 同一 key → 运行时复用同一把锁，修复"同变量多字段/多实例各持一把锁、彼此不互斥"
// 的数据竞争。带上变量名后，跨编译单元「同 offset 但不同名」的变量不再误共用锁。
// 解析不到 Binding 时退化为 ref 文本，仍保证同名访问共享（保守但正确）。
//
// 边界：key 是进程级的（运行时 sync.Map 按 key 共享），极端情况下两个不同编译单元的
// 同名变量恰好落在同一 Offset 仍会共用一把锁——正确性无碍（只是串行化），
// 不引入文件身份是为了保持编译管线零签名侵入；LSP 多文件并发若在意该串行化，
// 可在调用方为不同文件使用不同进程/命名空间。
func signalLockKey(ref []Token, b *Bindings, pos Pos) string {
	name := ""
	for _, t := range ref {
		if t.Kind == Ident {
			name = t.Text
			break
		}
	}
	text := exprText(ref, 0, len(ref))
	if name != "" && b != nil {
		if bd := b.ResolveAt(name, pos); bd != nil && bd.DeclPos.valid() {
			return "sf:" + name + ":" + strconv.Itoa(bd.DeclPos.Offset)
		}
	}
	return "sf#" + text
}

// signalLockedGetterCall 生成「带锁跟随 getter」（档5，第十轮 P1-2 / 第十一轮 N-3）：
//
//	Signal.LockedGetterShared(
//	    "<key>",
//	    func() T { return <ref> },
//	    func(__v T) { <ref> = __v },
//	)
//
// 读跟随普通变量最新值、写落回变量（保留用户要的跟随语义）。<key> 标识被跟随的
// 变量，运行时按 key 共享互斥锁——同一变量的所有 getter 用同一把锁串行化，
// 消除裸闭包 v=arg[0]/return v 的数据竞争，也消除"多字段各自一把锁"的 race。
// <ref> 是单个可赋值变量/selector（assignableRef 的结果，const 已排除）。
func signalLockedGetterCall(T string, p Pos, key string, ref []Token) []Token {
	// Signal.LockedGetterShared(
	out := append(signalCallPrefix("LockedGetterShared", p),
		tokString(strconv.Quote(key), p), tokOp(",", p))
	// func() T { return <ref> }
	out = append(out, tokIdent("func", p), tokOp("(", p), tokOp(")", p), tokSpace(" ", p))
	out = append(out, tokensForType(T, p)...)
	out = append(out, tokSpace(" ", p), tokOp("{", p), tokSpace(" ", p),
		tokIdent("return", p), tokSpace(" ", p))
	out = append(out, ref...)
	out = append(out, tokSpace(" ", p), tokOp("}", p), tokOp(",", p), tokNewline(p))
	// func(__v T) { <ref> = __v }
	out = append(out, tokIdent("func", p), tokOp("(", p), tokIdent("__v", p), tokSpace(" ", p))
	out = append(out, tokensForType(T, p)...)
	out = append(out, tokOp(")", p), tokSpace(" ", p), tokOp("{", p), tokSpace(" ", p))
	out = append(out, ref...)
	out = append(out, tokSpace(" ", p), tokOp("=", p), tokSpace(" ", p), tokIdent("__v", p))
	out = append(out, tokSpace(" ", p), tokOp("}", p), tokOp(",", p), tokNewline(p))
	out = append(out, tokOp(")", p))
	return out
}

// buildSignalFieldValue 是 sig 字段构造值的统一生成入口（JSX / 手写共用）。
// 调用方须先排除透传档（本身是 sig 的形态）。expr 是值表达式 token 区间
// [from,to)，已去掉首尾空白；T 是字段元素类型；pos 是 Bindings 查询锚点。
//
// 按 classifySigValue 分档生成，杜绝「忽略参数的假 sig」。
func buildSignalFieldValue(T string, p Pos, toks []Token, from, to int, b *Bindings, tbl signalFieldTable, pos Pos) []Token {
	tier := classifySigValue(toks, from, to, b, tbl, pos)
	expr := toks[from:to]
	switch tier {
	case sigValLiteral:
		// 档2：常量——Signal.New 一次构造，可写、读登记依赖。
		return signalNewCall(expr...)
	case sigValComposite:
		// 档3：复合构造——Signal.New 一次构造。先递归包装 expr 内部的 sig 字段
		// 字面量（第十轮 P2-2）：JSX props 里的复合字面量是 transformJSXScene 产物，
		// 晚于全局 wrapSignalFieldLiterals pass，内层 sig 字段（如 Leaf{v:"a"} 的
		// v）不会被外层包到——这里补一次递归包装，手写路径内层已包过则不会重复包。
		wrapped, _ := wrapLitsInRange(toks, from, to, b, tbl)
		return signalNewCall(wrapped...)
	case sigValDerived:
		// 档4：含 sig 读——Computed 登记依赖，只读。
		return signalComputedCall(T, p, expr)
	case sigValPlainVar:
		// 档5：单个普通变量/selector——Signal.LockedGetterShared，跟随语义不变。
		// 第十轮 P1-2：用互斥锁包住 get/set 消除裸闭包数据竞争；
		// 第十一轮 N-3：锁按被跟随变量共享（同一声明位置 → 同一 key → 同一把锁），
		// 修复同实例多字段、跨实例共享同一变量时各持一把锁仍 race 的问题。
		refRange := assignableRef(toks, from, to, b, pos)
		ref := append([]Token{}, toks[refRange[0]:refRange[1]]...)
		key := signalLockKey(ref, b, pos)
		return signalLockedGetterCall(T, p, key, ref)
	case sigValSnapshot:
		fallthrough
	default:
		// 档6：确无写目标——Signal.New 快照。绝不生成忽略参数的假 sig。
		return signalNewCall(expr...)
	}
}

// namedLitAt 判断位置 i 是否是一个具名复合字面量 TypeName{ 的起点，
// 是则返回其 info（open/close 为 '{'/'}' 下标），否则 ok=false。
// to 限定扫描边界，避免跨出当前递归区间。
func namedLitAt(toks []Token, i, to int) (compositeLitInfo, bool) {
	if i < 0 || i >= to || toks[i].Kind != Ident || isGoKeyword(toks[i].Text) {
		return compositeLitInfo{}, false
	}
	if p := prevSig(toks, i-1); p >= 0 && toks[p].Text == "." {
		return compositeLitInfo{}, false // pkg.Type{} 跳过
	}
	open := nextSigIn(toks, i+1, to)
	if open < 0 || toks[open].Text != "{" {
		return compositeLitInfo{}, false
	}
	close := matchDelimSkipSpace(toks, open, "{", "}")
	if close <= open || close >= to {
		return compositeLitInfo{}, false
	}
	return compositeLitInfo{typeName: toks[i].Text, open: open, close: close}, true
}

// hasSignalFieldsOf 判断某 typeName 是否有 sig 字段。
func (t signalFieldTable) hasSignalFieldsOf(typeName string) bool {
	return len(t.sig[typeName]) > 0
}

// rewriteJSXSignalFieldSelectors 在 JSX 片段 token（插值 / 属性槽 / 事件体）里做
// sig 字段读写改写：p.name → p.name()、p.name = v → p.name(v)、p.name += v →
// p.name(p.name() + v)、p.name++ → p.name(p.name() + 1)。JSX 片段是重新词法化的
// 独立 token，没经过主流程 rewriteSignalFieldRefs，故需在此补——否则 {p.name}
// 会把 Signal 函数当值插入界面、事件体里 p.name = v 会产出非法的 p.name() = v。
// 改写形态与主流程 emitChain/emitExpr 逐一对齐（含中间 sig 段补 ()、复合写读回整链）。
//
// 同时承担规范检查：用户手写的显式调用 p.name(...) 走 errSink 报错——与主 token 流
// 的 checkNoExplicitSigCall 同源。主检查器跑时插值/事件体还是整体 Template token
// 穿透不到，fragment 改写是唯一能看到这些 token 的地方。
//
// 识别 X.field：field 是 receiver 推断类型上的 sig 字段、field 后不是 '('、
// 且 receiver X 不是紧邻 ')' 的调用结果（排除 For item getter `u().name` 这类普通字段读取）。
//
// 第六轮 P2 修复：早期版本用 tbl.hasField(field) 全文件按字段名猜测，导致同文件
// 里任意 struct 只要声明过 `sig name`，普通 `User.name` 也会被补成 u.name()
// （硬编译错误：string is not a function）。现改为 receiver 类型限定——只有 receiver
// 的推断类型确为某 struct、且该字段在该类型上是 sig 字段时才补 ()，兑现
// language-spec §11.1「同名但非 sig 的字段不受影响」的承诺。
//
// pos 是 JSX 在原始源码中的绝对位置：插值 token 的 Pos 是相对表达式的偏移，
// 不能用于 bindings 查询；以 JSX 根位置为锚点解析 receiver 绑定与 isSignalRefAt 一致。
func rewriteJSXSignalFieldSelectors(toks []Token, b *Bindings, tbl signalFieldTable, pos Pos, errSink *error) []Token {
	if !tbl.hasSignalFields() {
		return toks
	}
	out := make([]Token, 0, len(toks)+8)
	isSeg := func(segs []int, k int) bool { return intSliceContains(segs, k) }
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		out = append(out, t)
		if t.Kind != Ident {
			continue
		}
		// For item getter u() 后跟普通字段 → 不是 sig 字段链，跳过。
		// （u 是 lambda 参数，resolveSignalChain 推不出类型本就不会命中；此处显式排除更稳。）
		if prev := prevSig(toks, i-1); prev >= 0 && toks[prev].Text == ")" {
			continue
		}
		// skipCalls=true：跳过中间 sig 段已显式写的 () 走到真正链尾。
		chain, ok := resolveSignalChainEx(toks, i, pos, b, tbl, 0, true)
		if !ok || len(chain.segs) == 0 {
			continue
		}
		tail := chain.tailIdx
		p := toks[tail].Pos
		// 链输出辅助（与主流程 emitChain 对齐）：sig 段补读 ()，skipIdx（写目标）
		// 与已是调用（后跟 '('）/对象字面量键（后跟 ':'）的段不补。
		emitChain := func(from, to, skipIdx int) {
			for k := from; k <= to; k++ {
				out = append(out, toks[k])
				if k == skipIdx || !isSeg(chain.segs, k) {
					continue
				}
				if n2 := nextSig(toks, k+1); n2 >= 0 && toks[n2].Text == "(" {
					continue
				}
				if n2 := nextSig(toks, k+1); n2 >= 0 && toks[n2].Text == ":" && isSigColonFieldKey(toks, k) {
					continue
				}
				out = append(out, tokOp("(", toks[k].Pos), tokOp(")", toks[k].Pos))
			}
		}
		n := nextSig(toks, tail+1)
		switch {
		case n >= 0 && toks[n].Text == "(":
			// 用户手写显式调用 recv.field(...)：规范禁止——sig 是透明字段，
			// 读写都按普通字段书写，() 全由编译器补全。
			if errSink != nil && *errSink == nil {
				*errSink = fmt.Errorf("%d:%d: sig 字段 %s 应像普通字段一样读写（写 recv.%s 而非 recv.%s()）；GX 会编译期自动补全信号字段读写",
					toks[tail].Pos.Line, toks[tail].Pos.Col, toks[tail].Text, toks[tail].Text, toks[tail].Text)
			}
			i = tail // 原样透传（报错后管线终止，产物不再被消费）
		case n >= 0 && isAssignOp(toks[n].Text):
			// 写：recv.x = RHS → recv.x(RHS)。RHS 递归改写（内部 sig 读补 ()）。
			end := signalExprEnd(toks, n+1)
			emitChain(i+1, tail, tail)
			out = append(out, tokOp("(", p))
			out = append(out, rewriteJSXSignalFieldSelectors(toks[n+1:end], b, tbl, pos, errSink)...)
			out = append(out, tokOp(")", p))
			i = end - 1
		case n >= 0 && compoundAssignOps[toks[n].Text]:
			// 复合写：recv.x += RHS → recv.x(recv.x() + RHS)。链尾由 "()" 补读，
			// 中间 sig 段由 emitChain 补（skipIdx=tail）——与主流程逐 token 一致。
			binop := strings.TrimSuffix(toks[n].Text, "=")
			end := signalExprEnd(toks, n+1)
			emitChain(i+1, tail, tail)
			out = append(out, tokOp("(", p))
			out = append(out, toks[i]) // 内层读回整链：链首已随外层消费，此处补发
			emitChain(i+1, tail, tail)
			out = append(out, tokOp("()", p), tokSpace(" ", p), tokOp(binop, p), tokSpace(" ", p))
			out = append(out, rewriteJSXSignalFieldSelectors(toks[n+1:end], b, tbl, pos, errSink)...)
			out = append(out, tokOp(")", p))
			i = end - 1
		case n >= 0 && (toks[n].Text == "++" || toks[n].Text == "--"):
			// 自增/自减：recv.x++ → recv.x(recv.x() + 1)。
			binop := "+"
			if toks[n].Text == "--" {
				binop = "-"
			}
			emitChain(i+1, tail, tail)
			out = append(out, tokOp("(", p))
			out = append(out, toks[i]) // 内层读回整链：链首已随外层消费，此处补发
			emitChain(i+1, tail, tail)
			out = append(out, tokOp("()", p), tokSpace(" ", p), tokOp(binop, p), tokSpace(" ", p), tokOp("1", p))
			out = append(out, tokOp(")", p))
			i = tail + 1 // 跳过 ++ / -- token
		default:
			// 读形态：逐段输出链，sig 段补 ()。
			emitChain(i+1, tail, -1)
			i = tail
		}
	}
	return out
}
