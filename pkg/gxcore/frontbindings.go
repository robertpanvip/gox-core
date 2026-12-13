package gxcore

// frontbindings.go —— gxcore 语义查询源的 compiler 化适配层。
//
// 算法层（workspace/typelink/typednav/editorapi/semantics）原本通过
// *syntax.Bindings 的 ResolveAt/FuncResult/FuncParamAt/FuncParamCount/SelAt/
// FieldOf/AllBindings 取语义。本文件提供同名方法集、返回同类型 *syntaxapi.Binding，
// 但内部只读 compiler 的 Node.Bind——Parse 时已按词法作用域解析（遮蔽天然处理），
// selector 尾部字段/方法、复合字面量键、enum 成员、包限定类型均已在上一轮补齐 Bind。
// 不再自建 token 绑定表，也不二次 Resolve（会改写 Bind 指针破坏引用分组）。
//
// 因为方法集与 *syntax.Bindings 一致，算法层调用点无需改动；只需把
// Semantics.bindings 指向本 facade。保留 syntaxapi.Binding 作为对外数据载体。

import (
	"sort"
	"strconv"
	"strings"

	"github.com/robertpanvip/gox-core/pkg/compiler"
	"github.com/robertpanvip/gox-core/pkg/syntaxapi"
)

// frontBindings 是基于 compiler 的绑定查询门面，方法集对齐 *syntax.Bindings。
type frontBindings struct {
	root *compiler.Node // 该 facade 绑定的 compiler 树

	// importPath[alias] = 完整 import 路径字面量（含具名别名与默认包名末段）。
	importPath map[string]string
	// named[alias] 收集所有同名可绑定叶，按声明偏移排序，供按名/可见性兜底。
	named map[string][]*compiler.Binding
	// fields[typeName][field] = 该 struct 类型的字段绑定。
	fields map[string]map[string]*compiler.Binding
	// funcSigs 记录具名函数的原始文本签名。
	funcSigs map[string]*syntaxapi.FuncSigRaw
}

func newFrontBindings(root *compiler.Node) *frontBindings {
	f := &frontBindings{
		root:       root,
		importPath: map[string]string{},
		named:      map[string][]*compiler.Binding{},
		fields:     map[string]map[string]*compiler.Binding{},
		funcSigs:   map[string]*syntaxapi.FuncSigRaw{},
	}
	if root == nil {
		return f
	}
	var walk func(*compiler.Node)
	walk = func(n *compiler.Node) {
		if n == nil {
			return
		}
		switch n.Kind {
		case compiler.NImport:
			alias, path := "", ""
			for _, c := range n.Children {
				if c.Kind == compiler.NIdent && c.Name != "" && alias == "" {
					alias = c.Name
				}
				if c.Kind == compiler.NLit {
					t := strings.Trim(c.Text(), "\"`")
					if p, err := strconv.Unquote("\"" + t + "\""); err == nil {
						path = p
					} else {
						path = t
					}
				}
			}
			if alias == "" && path != "" {
				alias = lastPathSeg(path)
			}
			if alias != "" && alias != "." && alias != "_" {
				f.importPath[alias] = path
			}
		case compiler.NIdent:
			if n.Name != "" && n.Bind != nil {
				f.named[n.Name] = append(f.named[n.Name], n.Bind)
			}
		case compiler.NFunc:
			f.collectFuncSig(n)
		case compiler.NType:
			f.collectFields(n)
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(root)
	// named 按声明偏移去重排序（同一 Binding 可能被多个叶引用）。
	for name, list := range f.named {
		seen := map[*compiler.Binding]bool{}
		uniq := make([]*compiler.Binding, 0, len(list))
		for _, b := range list {
			if seen[b] {
				continue
			}
			seen[b] = true
			uniq = append(uniq, b)
		}
		sort.SliceStable(uniq, func(i, j int) bool {
			return declOffset(uniq[i]) < declOffset(uniq[j])
		})
		f.named[name] = uniq
	}
	return f
}

// declOffset 返回绑定声明锚点的字节偏移。声明名叶才是带 Tok 的标识符，
// Binding.Decl 指向声明节点（NFunc/NVar/...）通常 Tok 为零值，须下探子树找
// 同名标识符叶（与 Query.declLeafOf 同口径）。
func declOffset(b *compiler.Binding) int {
	if b == nil || b.Decl == nil {
		return 1 << 30
	}
	var found int = -1
	var walk func(*compiler.Node)
	walk = func(n *compiler.Node) {
		if n == nil || found >= 0 {
			return
		}
		if n.Kind == compiler.NIdent && n.Name == b.Name {
			found = n.Tok.Pos.Offset
			return
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(b.Decl)
	if found >= 0 {
		return found
	}
	return 1 << 30
}

func lastPathSeg(path string) string {
	if i := strings.LastIndex(path, "/"); i >= 0 {
		return path[i+1:]
	}
	return path
}

// newFrontBindingsWithSrc 从源码建 facade（供独立 Analyze 使用）。
// 经 ParseContext 建树：树与 Resolver 由 compiler 侧缓存共享，同源码重复分析
// 不再重复 Parse（对齐 P1-B 的单次解析约束）。
func newFrontBindingsWithSrc(src string) *frontBindings {
	return newFrontBindings(compiler.ParseContext(src).Root)
}

// frontLeafAt 返回覆盖 off 的最内层标识符叶。与 Query.leafAtOffset 同规则。
func frontLeafAt(root *compiler.Node, off int) *compiler.Node {
	if off < 0 || root == nil {
		return nil
	}
	var best *compiler.Node
	var walk func(*compiler.Node)
	walk = func(n *compiler.Node) {
		if n == nil {
			return
		}
		if n.Kind == compiler.NIdent && n.Name != "" {
			start := n.Tok.Pos.Offset
			end := start + len(n.Text())
			if off >= start && off <= end {
				if best == nil || len(n.Text()) < len(best.Text()) {
					best = n
				}
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(root)
	return best
}

// collectFuncSig 从 NFunc 的 FuncView 收集原始文本签名。
func (f *frontBindings) collectFuncSig(n *compiler.Node) {
	v, ok := n.View.(*compiler.FuncView)
	if !ok || v.Name == nil || v.Name.Name == "" {
		return
	}
	name := v.Name.Name
	if _, exists := f.funcSigs[name]; exists {
		return // 同名取首个（与 syntax.Bindings 一致）
	}
	sig := &syntaxapi.FuncSigRaw{Name: name}
	for _, p := range v.ParamsList {
		typ := ""
		if p.Type != nil {
			typ = compiler.TypeOf(p.Type).String()
		}
		sig.ParamTypes = append(sig.ParamTypes, typ)
	}
	if v.Results != nil {
		sig.ResultType = compiler.TypeOf(v.Results).String()
		sig.IsVoid = sig.ResultType == ""
	} else {
		sig.IsVoid = true
	}
	f.funcSigs[name] = sig
}

// collectFields 从 NType 的 TypeView.Fields 收集 struct 字段表。
func (f *frontBindings) collectFields(n *compiler.Node) {
	v, ok := n.View.(*compiler.TypeView)
	if !ok || v.Name == nil || v.Name.Name == "" || v.Kind != "struct" {
		return
	}
	typeName := v.Name.Name
	for _, fld := range v.Fields {
		fv, ok := fld.View.(*compiler.FieldView)
		if !ok || fv.Name == nil || fv.Name.Bind == nil {
			continue
		}
		if f.fields[typeName] == nil {
			f.fields[typeName] = map[string]*compiler.Binding{}
		}
		f.fields[typeName][fv.Name.Name] = fv.Name.Bind
	}
}

// toSyntaxBinding 把 compiler.Binding 转成对外的 syntaxapi.Binding。
func (f *frontBindings) toSyntaxBinding(b *compiler.Binding) *syntaxapi.Binding {
	if b == nil {
		return nil
	}
	out := &syntaxapi.Binding{
		Name:    b.Name,
		Kind:    bindKindToSyntax(b.Kind),
		Type:    b.Type.String(),
		DeclPos: syntaxapi.Pos{Offset: declOffset(b)},
	}
	if b.Kind == compiler.BImport {
		out.ImportPath = f.importPath[b.Name]
	}
	return out
}

// bindKindToSyntax 把 compiler.BindKind 映射到 syntaxapi.BindingKind。
func bindKindToSyntax(k compiler.BindKind) syntaxapi.BindingKind {
	switch k {
	case compiler.BParam:
		return syntaxapi.BkParam
	case compiler.BRecv:
		return syntaxapi.BkReceiver
	case compiler.BVar, compiler.BResult:
		return syntaxapi.BkVar
	case compiler.BConst:
		return syntaxapi.BkConst
	case compiler.BFunc:
		return syntaxapi.BkFunc
	case compiler.BType, compiler.BTypeParam:
		return syntaxapi.BkType
	case compiler.BField:
		return syntaxapi.BkField
	case compiler.BEnumMember:
		return syntaxapi.BkEnumMember
	case compiler.BSig:
		return syntaxapi.BkSignal
	case compiler.BImport:
		return syntaxapi.BkImport
	}
	return syntaxapi.BkLocal
}

// ResolveAt 解析 pos 处对 name 的引用。词法遮蔽由 compiler 的 Node.Bind 保证：
// 1) pos 命中名为 name 的标识符叶 → 直接用其 Bind（覆盖算法层绝大多数精确查询）；
// 2) 否则在同名绑定里取偏移 <= pos 的最近者（模拟词法可见），无则取最早者（前向引用）；
// 3) 都没有返回 nil。
func (f *frontBindings) ResolveAt(name string, pos syntaxapi.Pos) *syntaxapi.Binding {
	if f == nil || name == "" {
		return nil
	}
	leaf := frontLeafAt(f.root, pos.Offset)
	if leaf != nil && leaf.Kind == compiler.NIdent && leaf.Name == name && leaf.Bind != nil {
		return f.toSyntaxBinding(leaf.Bind)
	}
	list := f.named[name]
	// import 兜底：无别名 import 的默认包名（如 import "mod.com/foo" 的 foo）
	// 在 compiler 里不建 BImport 绑定，需按路径末段补出 BImport 查询。
	// 局部同名声明优先——只有 named 中无该名字的非 import 绑定时才兜底。
	if path, isImport := f.importPath[name]; isImport {
		hasLocal := false
		for _, b := range list {
			if b.Kind != compiler.BImport {
				hasLocal = true
				break
			}
		}
		if !hasLocal {
			return &syntaxapi.Binding{Name: name, Kind: syntaxapi.BkImport, ImportPath: path,
				DeclPos: syntaxapi.Pos{Offset: pos.Offset}}
		}
	}
	if len(list) == 0 {
		return nil
	}
	// 取偏移 <= pos 的最近声明；没有则取最早声明（包级前向引用）。
	var best *compiler.Binding
	for _, b := range list {
		if declOffset(b) <= pos.Offset {
			best = b
		} else {
			break // list 已按偏移排序
		}
	}
	if best == nil {
		best = list[0]
	}
	return f.toSyntaxBinding(best)
}

// FuncResult 返回具名函数 name 的首个返回类型文本。
func (f *frontBindings) FuncResult(name string) string {
	if f == nil {
		return ""
	}
	if sig := f.funcSigs[name]; sig != nil {
		return sig.ResultType
	}
	return ""
}

// FuncParamAt 返回具名函数 name 第 idx 个参数的原始类型文本。
func (f *frontBindings) FuncParamAt(name string, idx int) string {
	if f == nil {
		return ""
	}
	if sig := f.funcSigs[name]; sig != nil && idx >= 0 && idx < len(sig.ParamTypes) {
		return sig.ParamTypes[idx]
	}
	return ""
}

// FuncParamCount 返回具名函数 name 的形参数量；未收录返回 -1。
func (f *frontBindings) FuncParamCount(name string) int {
	if f == nil {
		return -1
	}
	if sig := f.funcSigs[name]; sig != nil {
		return len(sig.ParamTypes)
	}
	return -1
}

// FuncIsVoid 判断具名函数 name 是否无返回值。
func (f *frontBindings) FuncIsVoid(name string) (bool, bool) {
	if f == nil {
		return false, false
	}
	if sig := f.funcSigs[name]; sig != nil {
		return sig.IsVoid, true
	}
	return false, false
}

// SelAt 解析 selector `recv.sel`：优先取 selPos 处标识符叶的 Bind（compiler 已按
// receiver 类型挂好字段/方法绑定），否则按字段名兜底。
func (f *frontBindings) SelAt(sel string, recvPos, selPos syntaxapi.Pos) *syntaxapi.Binding {
	if f == nil {
		return nil
	}
	leaf := frontLeafAt(f.root, selPos.Offset)
	if leaf != nil && leaf.Kind == compiler.NIdent && leaf.Name == sel && leaf.Bind != nil {
		return f.toSyntaxBinding(leaf.Bind)
	}
	for _, b := range f.named[sel] {
		if b.Kind == compiler.BField || b.Kind == compiler.BFunc {
			return f.toSyntaxBinding(b)
		}
	}
	return nil
}

// FieldOf 返回具名 struct 类型 typeName 的字段 field 绑定。
func (f *frontBindings) FieldOf(typeName, field string) *syntaxapi.Binding {
	if f == nil || typeName == "" || field == "" {
		return nil
	}
	if b := f.fields[typeName][field]; b != nil {
		return f.toSyntaxBinding(b)
	}
	return nil
}

// AllBindings 返回全部具名绑定（调试/对拍用），按声明偏移排序。
func (f *frontBindings) AllBindings() []*syntaxapi.Binding {
	if f == nil {
		return nil
	}
	seen := map[*compiler.Binding]bool{}
	out := []*syntaxapi.Binding{}
	for _, list := range f.named {
		for _, b := range list {
			if seen[b] {
				continue
			}
			seen[b] = true
			if sb := f.toSyntaxBinding(b); sb != nil {
				out = append(out, sb)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].DeclPos.Offset < out[j].DeclPos.Offset
	})
	return out
}
