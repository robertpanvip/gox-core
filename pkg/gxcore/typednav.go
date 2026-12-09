package gxcore

// typednav.go —— TypeDefinition / Implementation 导航，收敛到 gxcore 统一核心
// （docs/24 §10.15）。复用 §10.14 的轻量类型图 + compiler.Bindings 的类型推断，
// 不重造 go/types。命中返回精确 FileDef，未命中返回 nil/空让 LSP 回退旧类型图
// （std 包、GOROOT 真实路径仍由桌面 typecheck 处理），零行为回归。

import (
	"strings"

	"github.com/robertpanvip/gox-core/pkg/compiler"
)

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
	// 类型权威层优先：go/types 按真实类型身份判定 implements（别名/泛型/复合类型
	// 完全等价，§10.23）。权威层不可用/失败（decided=false）时按 identity 回退
	// 到轻量签名匹配，保证 std/GOROOT/异常源码零行为回归。
	useAuthority := false
	if ip := w.authority.loadPackage(iface.key.pkg); ip != nil {
		useAuthority = true
	}
	for _, idx := range w.types {
		for tname, td := range idx.types {
			if td.kind == "interface" || td.key == iface.key {
				continue
			}
			if useAuthority {
				if ok, decided := w.AuthorityImplements(iface.key, td.key); decided {
					if ok {
						out = append(out, FileDef{Loc: td.fileLoc, End: td.endLoc, Name: tname, Role: RoleType})
					}
					continue
				}
			}
			// 回退：轻量签名别名归一（§10.20–§10.22）。
			mm := idx.methods[tname]
			if mm == nil {
				continue
			}
			if !w.methodsSatisfy(iface.methods, mm) {
				continue
			}
			out = append(out, FileDef{Loc: td.fileLoc, End: td.endLoc, Name: tname, Role: RoleType})
		}
	}
	return out
}

// methodsSatisfy 判断候选方法集 mm 是否满足接口方法集 ifaceM：
// 每个接口方法在 mm 中须同名存在，且当双方签名都可提取时，按别名展开归一后
// 签名须一致（`type A = B` 与 B 视为同一类型，§10.22）。
// 任一方签名为空时退化为名字匹配（兼容无法提取签名的场景）。
func (w *Workspace) methodsSatisfy(ifaceM map[string]*methodInfo, mm map[string]*methodInfo) bool {
	for name, want := range ifaceM {
		got := mm[name]
		if got == nil {
			return false
		}
		if want.sig == "" || got.sig == "" {
			continue // 退化为名字匹配
		}
		if w.canonicalSig(want.sig, want.recv.pkg) != w.canonicalSig(got.sig, got.recv.pkg) {
			return false
		}
	}
	return true
}

// canonicalSig 把签名里的具名类型沿 `type A = B` 别名链展开到终点类型，
// 使等价类型得到同一文本（如 `(int)->bool`）。签名形如 `(T,T)->R`，参数/返回
// 可能是 `Alias`、`map[K]Alias`、`chan Alias`、`*Alias`、`f.Alias`。
// pkgID 是方法声明所在 group 的 identity，用于解析签名里的包限定符与查别名。
// 带访问集合防环：别名环（type A = B; type B = A）在某节点命中即停，展开为
// 该节点名，保证比较稳定且不死循环。
func (w *Workspace) canonicalSig(sig, pkgID string) string {
	if sig == "" {
		return sig
	}
	ctx := w.groups[pkgID]
	if ctx == nil {
		return sig
	}
	return w.canonicalFragment(sig, ctx, map[string]bool{})
}

// canonicalFragment 对一段类型文本 token 化，逐个展开其中的具名类型（含
// `f.Alias` 限定形态）。结构符、空格与内置类型原样保留；限定名识别时跳过
// 中间空白。seen 为跨递归的别名访问集合。
func (w *Workspace) canonicalFragment(text string, ctx *wsGroup, seen map[string]bool) string {
	toks := compiler.New(text).AllTokens()
	// 去掉 EOF；其余 token（含空格）原样参与重建。
	if len(toks) > 0 && toks[len(toks)-1].Kind == compiler.EOF {
		toks = toks[:len(toks)-1]
	}
	skipSpace := func(i int) int {
		for i < len(toks) && toks[i].Kind == compiler.Space {
			i++
		}
		return i
	}
	var b strings.Builder
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.Kind != compiler.Ident || t.Text == "map" || t.Text == "chan" || isBuiltinType(t.Text) {
			b.WriteString(t.Text)
			continue
		}
		// 识别 `qual . Name`（允许中间空白）：限定名整体展开。
		j := skipSpace(i + 1)
		if j < len(toks) && toks[j].Text == "." {
			k := skipSpace(j + 1)
			if k < len(toks) && toks[k].Kind == compiler.Ident {
				qual, nm := t.Text, toks[k].Text
				b.WriteString(w.expandNamedType(qual, nm, ctx, seen))
				i = k // 跳过限定符/点/名字，中间空白一并吸收
				continue
			}
		}
		b.WriteString(w.expandNamedType("", t.Text, ctx, seen))
	}
	return b.String()
}

// expandNamedType 展开一个具名类型的别名链，返回终点类型文本。
// qual 非空表示限定名 `qual.name`：先用 ctx 的绑定把 qual 解析到目标 group，
// 在该 group 查别名；无 qual 则在 ctx 本包查。别名目标文本用「别名声明所在
// group」作上下文递归展开。命中访问集合（别名环）时返回原名，保证不死循环。
func (w *Workspace) expandNamedType(qual, name string, ctx *wsGroup, seen map[string]bool) string {
	targetGroup := ctx
	if qual != "" {
		if bd := ctx.q.Sema.bindings.ResolveAt(qual, compiler.Pos{Offset: 0}); bd != nil && bd.ImportPath != "" {
			if tg := w.groupForImportPath(bd.ImportPath); tg != nil {
				targetGroup = tg
			} else {
				return qual + "." + name // 限定包未加载，原样保留
			}
		} else {
			return qual + "." + name // 无法解析的限定符，原样保留
		}
	}
	idx := w.types[targetGroup.identity]
	if idx == nil {
		return name
	}
	key := targetGroup.identity + "." + name
	if seen[key] {
		return name
	}
	td := idx.types[name]
	if td == nil || td.kind != "alias" || td.aliasTo == "" {
		// 非别名：保留限定前缀，避免不同包的同名类型被归一成相同文本。
		if qual != "" {
			return qual + "." + name
		}
		return name
	}
	seen[key] = true
	// 别名目标用不带限定符的裸文本重建（目标里的限定名由 canonicalFragment
	// 在 targetGroup 上下文自行解析）。不同包经别名归一到同一终点类型文本。
	return w.canonicalFragment(strings.TrimSpace(td.aliasTo), targetGroup, seen)
}

// isBuiltinType 判断是否为 Go/GX 内置类型名（无别名可展开，且归一化时原样保留）。
func isBuiltinType(s string) bool {
	switch s {
	case "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16",
		"uint32", "uint64", "uintptr", "byte", "rune", "string", "bool",
		"float32", "float64", "complex64", "complex128", "any", "error":
		return true
	}
	return false
}
