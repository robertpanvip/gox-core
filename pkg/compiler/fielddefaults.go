package compiler

// fielddefaults.go — struct 字段默认值（GX 语言特性）。
//
// GX 写法：
//
//	type CardProps struct {
//	    sig title string   // 必填 sig 字段
//	    width string = "200"   // 可选普通字段：缺失时补 "200"
//	    sig padding string = "16"  // 可选 sig 字段：缺失时补 Signal.New("16")
//	}
//
// 与参数默认值（defaults.go）同构：声明处 `= expr` 物理剥离（保持生成的 Go
// struct 合法），调用点补全缺失字段时生成默认值。区别在于补全对象是对象
// 字面量的缺失字段，而非函数调用的缺失位置实参。
//
// sig 字段的默认值额外包一层 Signal.New（sig 字段降级为 Signal.Signal[T]，
// 缺失时须构造一个可写信号，语义与 JSX sig prop 的字面量档一致）。
//
// 时序：collectAndStripFieldDefaults 必须在 downgradeSignalFields / Bind 之前
// 调用（此刻 `= expr` 与 `sig` 关键字都在原始 token 流中）。

// fieldDefault 是一个 struct 字段的默认值信息。
type fieldDefault struct {
	tokens []Token // 默认值表达式（cleanDefaultTokens 清理后的副本）
	isSig  bool    // 字段是否为 sig（补全时须包 Signal.New）
}

// fieldDefaultTable: struct 类型名 → 字段名 → 默认值信息。
type fieldDefaultTable map[string]map[string]*fieldDefault

// collectAndStripFieldDefaults 扫描所有 `type X struct { ... }`，收集形如
// `field type = expr` / `sig field type = expr` 的字段默认值，并把 `= expr`
// 段标记 Skip 物理剥离。返回收集到的默认值表。
//
// 字段段用 splitStructFields 切分（与 collectSignalFieldDecls 同源），在每段
// 内用 findDefaultEq 找顶层 '='（复用参数默认值的判据）。sig 字段段首为
// `sig`，需跳过它取字段名并标记 isSig。
func collectAndStripFieldDefaults(in []Token) fieldDefaultTable {
	out := fieldDefaultTable{}
	for i := 0; i < len(in); i++ {
		if !in[i].is("type") {
			continue
		}
		j := nextSig(in, i+1)
		if j < 0 || in[j].Kind != Ident || isGoKeyword(in[j].Text) {
			continue
		}
		typeName := in[j].Text
		k := skipTypeParams(in, j+1)
		if k < 0 || !in[k].is("struct") {
			continue
		}
		open := nextSig(in, k+1)
		if open < 0 || in[open].Text != "{" {
			continue
		}
		close := matchDelimSkipSpace(in, open, "{", "}")
		if close <= open {
			continue
		}
		for _, seg := range splitStructFields(in, open+1, close) {
			first := nextSigIn(in, seg[0], seg[1])
			if first < 0 || in[first].Kind != Ident {
				continue
			}
			isSig := in[first].is("sig")
			nameIdx := first
			if isSig {
				nameIdx = nextSigIn(in, first+1, seg[1])
				if nameIdx < 0 || in[nameIdx].Kind != Ident {
					continue
				}
			}
			eq := findDefaultEq(in, seg[0], seg[1])
			if eq < 0 {
				continue
			}
			def := cleanDefaultTokens(in, eq+1, seg[1])
			if len(def) == 0 {
				continue
			}
			if out[typeName] == nil {
				out[typeName] = map[string]*fieldDefault{}
			}
			out[typeName][in[nameIdx].Text] = &fieldDefault{tokens: def, isSig: isSig}
			// 从 '=' 到段尾标记 Skip：struct 声明只留字段名与类型。
			markSkipFrom(in, eq, seg[1])
		}
	}
	return out
}

// attachFieldDefaults 把默认值表挂到 structInfo 上，供 validateObjectLit
// 判断哪些字段可选、以及 transformObjectLits 补全缺失字段。
func attachFieldDefaults(structs map[string]*structInfo, defs fieldDefaultTable) {
	for name, info := range structs {
		fd := defs[name]
		if len(fd) == 0 {
			continue
		}
		info.defaults = fd
	}
}

// fieldDefaultTokens 生成某个缺失字段的默认值表达式 token。
// sig 字段包 Signal.New(<expr>)，普通字段直接返回表达式副本。
// 生成的 token 全部标记 IsGen=true 并使用 pos 位置（编译器产物）。
func (fd *fieldDefault) valueTokens(pos Pos) []Token {
	var inner []Token
	for _, t := range fd.tokens {
		ct := t
		ct.Pos = pos
		ct.IsGen = true
		ct.Skip = false
		inner = append(inner, ct)
	}
	if !fd.isSig {
		return inner
	}
	// sig 字段：Signal.New(<expr>)。
	out := []Token{signalPkgToken(pos), tokOp(".", pos), tokIdent("New", pos), tokOp("(", pos)}
	out = append(out, inner...)
	out = append(out, tokOp(")", pos))
	return out
}
