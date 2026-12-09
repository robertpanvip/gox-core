package gxcore

// typednav.go —— TypeDefinition / Implementation 导航，收敛到 gxcore 统一核心
// （docs/24 §10.15）。复用 §10.14 的轻量类型图 + compiler.Bindings 的类型推断，
// 不重造 go/types。命中返回精确 FileDef，未命中返回 nil/空让 LSP 回退旧类型图
// （std 包、GOROOT 真实路径仍由桌面 typecheck 处理），零行为回归。

import "github.com/robertpanvip/gox-core/pkg/compiler"

// identWithQualifier 取标识符及其可选的 `alias.` 前缀：光标在 `f.Thing` 的
// `Thing` 上时返回 "f.Thing"，让 resolveTypeRef 能解析带包限定的类型引用。
func identWithQualifier(src string, name string, ss int) string {
	j := ss - 1
	for j >= 0 && (src[j] == ' ' || src[j] == '\t') {
		j--
	}
	if j >= 0 && src[j] == '.' {
		k := j - 1
		for k >= 0 && isIdentByte(src[k]) {
			k--
		}
		if k+1 <= j-1 && j+1 == ss {
			e := ss
			for e < len(src) && isIdentByte(src[e]) {
				e++
			}
			return src[k+1 : e] // "alias.name"
		}
	}
	return name
}

// typeDeclForIdent 把光标处标识符当作「类型引用」解析到类型声明。
// 覆盖 `Thing`（本地/点导入）、`f.Thing`（带包限定）两种形态。
func (w *Workspace) typeDeclForIdent(g *wsGroup, name string, ss int) *typeDeclInfo {
	text := identWithQualifier(g.src, name, ss)
	key := w.resolveTypeRef(g, text, ss)
	if key == nil {
		return nil
	}
	idx := w.types[key.pkg]
	if idx == nil {
		return nil
	}
	return idx.types[key.name]
}

// TypeDefinition 返回光标处符号的「类型」声明位置（对标 LSP textDocument/typeDefinition）。
//   - 光标在类型引用上（`Thing` / `f.Thing`）：直接返回该类型声明；
//   - 光标在变量/参数/返回值上（`var t f.Thing`、`t := makeThing()`）：
//     取 compiler.Bindings 推断的类型文本 → 类型声明。
// 未解析（std/universe/匿名类型）返回 nil，供调用方回退 typecheck 的 GOROOT 路径。
func (w *Workspace) TypeDefinition(uri string, line, byteCol int) *FileDef {
	g := w.groupFor(uri)
	if g == nil {
		return nil
	}
	off, ok := g.globalOffset(uri, line, byteCol)
	if !ok {
		return nil
	}
	name, ss, _, ok := bareIdentAt(g.src, off)
	if !ok {
		return nil
	}
	// 先按「光标就在类型引用上」解析（含 f.Thing）。
	if td := w.typeDeclForIdent(g, name, ss); td != nil {
		return &FileDef{Loc: td.fileLoc, End: td.endLoc, Name: td.key.name, Role: RoleType}
	}
	// 再按「变量/参数的类型」解析：Bindings.Type 已覆盖 var 标注、短变量
	// 声明的函数返回值推断（§10.14）。
	bd := g.q.Sema.bindings.ResolveAt(name, compiler.Pos{Offset: ss})
	if bd == nil || bd.Type == "" {
		return nil
	}
	key := w.resolveTypeRef(g, bd.Type, ss)
	if key == nil {
		return nil
	}
	idx := w.types[key.pkg]
	if idx == nil || idx.types[key.name] == nil {
		return nil
	}
	td := idx.types[key.name]
	return &FileDef{Loc: td.fileLoc, End: td.endLoc, Name: td.key.name, Role: RoleType}
}

// interfaceAt 解析光标处的目标接口：类型名引用/声明，或接口方法名。
func (w *Workspace) interfaceAt(g *wsGroup, off int) *typeDeclInfo {
	name, ss, _, ok := bareIdentAt(g.src, off)
	if !ok {
		return nil
	}
	// 光标在接口方法名上：methodInfoAt 找到方法锚点，其 receiver 是接口。
	if mi := w.methodInfoAt(g, off); mi != nil && mi.recv.name != "" {
		if idx := w.types[mi.recv.pkg]; idx != nil {
			if td := idx.types[mi.recv.name]; td != nil && td.kind == "interface" {
				return td
			}
		}
	}
	// 光标在接口类型名上（含 f.Thing 形态）。
	key := w.resolveTypeRef(g, identWithQualifier(g.src, name, ss), ss)
	if key == nil {
		// 本地裸名可能在 resolveTypeRef 里因与点导入歧义未命中，直接查本包。
		if idx := w.types[g.identity]; idx != nil {
			if td := idx.types[name]; td != nil && td.kind == "interface" {
				return td
			}
		}
		return nil
	}
	idx := w.types[key.pkg]
	if idx == nil {
		return nil
	}
	if td := idx.types[key.name]; td != nil && td.kind == "interface" {
		return td
	}
	return nil
}

// Implementations 返回所有实现光标处接口的命名类型（对标 textDocument/implementation）。
// 结构化判定：接口每个方法需在候选类型上有同名方法，且签名（参数类型序列 +
// 返回类型）一致——只有方法名相同但签名不同的类型不算实现。签名无法提取时
// （如特殊语法）回退到仅名字匹配，保证零回归。未命中接口返回空切片。
func (w *Workspace) Implementations(uri string, line, byteCol int) []FileDef {
	g := w.groupFor(uri)
	if g == nil {
		return []FileDef{}
	}
	off, ok := g.globalOffset(uri, line, byteCol)
	if !ok {
		return []FileDef{}
	}
	iface := w.interfaceAt(g, off)
	if iface == nil || iface.kind != "interface" || len(iface.methods) == 0 {
		return []FileDef{}
	}
	out := []FileDef{}
	for _, idx := range w.types {
		for tname, td := range idx.types {
			if td.kind == "interface" || td.key == iface.key {
				continue
			}
			mm := idx.methods[tname]
			if mm == nil {
				continue
			}
			if !methodsSatisfy(iface.methods, mm) {
				continue
			}
			out = append(out, FileDef{Loc: td.fileLoc, End: td.endLoc, Name: tname, Role: RoleType})
		}
	}
	return out
}

// methodsSatisfy 判断候选方法集 mm 是否满足接口方法集 ifaceM：
// 每个接口方法在 mm 中须同名存在，且当双方签名都可提取时签名须一致。
// 任一方签名为空时退化为名字匹配（兼容无法提取签名的场景）。
func methodsSatisfy(ifaceM map[string]*methodInfo, mm map[string]*methodInfo) bool {
	for name, want := range ifaceM {
		got := mm[name]
		if got == nil {
			return false
		}
		if want.sig != "" && got.sig != "" && want.sig != got.sig {
			return false
		}
	}
	return true
}
