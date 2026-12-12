// project.go —— 跨包 AST 项目层（旁挂容器内）
//
// 为什么需要它：Parse(src) 只解析单个源文件，Resolve 建立的 Scope / fieldTable /
// methodTable 都在这一棵树内。于是「同包另一个文件声明的函数」「import 包的导出符号」
// 在单文件语义里查不到（Bind=nil / Unknown）。本文件提供一层【只读旁挂容器】：
//
//   Project ── 按 import path 索引多个 Package
//       Package ── 同 package 名的多个源文件（FileUnit），共享包级符号表
//           FileUnit ── 一次 Parse 的结果（NFile 根 + Resolver）
//
// 核心手段（全程不改任何 NFile 的 Children/Tok，round-trip 无损）：
//   1) Package.Link 合并同包所有文件的顶层声明到包级 scope，补绑未解析引用叶；
//   2) 解析 import 别名 → BImport 绑定指向目标 Package；
//   3) Resolver 的字段/方法表查不到时回退到所属 Package 的合并表；
//   4) selectorMember 遇 import 别名 base 时查目标包导出符号；
//   5) 重跑 InferTypes 让跨文件/跨包类型沿调用链传播。
//
// 单文件 Parse 行为完全不变：project/pkg 字段为 nil 时所有既有逻辑走原路径。
package frontast

import "unicode"

// ---------------------------------------------------------------------------
// 容器结构
// ---------------------------------------------------------------------------

// FileUnit 是一个源文件的解析结果。Root 为 Parse 返回的 NFile 根，Res 为其解析器。
type FileUnit struct {
	Path string    // 文件名/逻辑路径（仅标识，不参与解析）
	Root *Node     // NFile 根
	Res  *Resolver // 该文件的语义解析结果
}

// Package 是一组同 package 名的源文件，共享包级符号表与合并成员表。
type Package struct {
	Path    string              // 导入路径，如 "app/models"
	Name    string              // package 子句名，如 "models"
	Files   []*FileUnit         // 该包的源文件
	project *Project

	scope       *Scope                          // 包级作用域：合并所有文件顶层声明
	imports     map[string]*Package             // 别名 → 被导入包
	exports     map[string]*Binding             // 导出符号（首字母大写 或 pub）
	fieldTable  map[string]map[string]*Binding  // 合并字段表（类型名 → 字段名 → 绑定）
	methodTable map[string]map[string]*Binding  // 合并方法表（类型名 → 方法名 → 绑定）
}

// Project 是跨包 AST 项目：按导入路径索引多个包。
type Project struct {
	packages map[string]*Package // 导入路径 → 包
	order    []*Package          // 保持插入顺序
	byName   map[string]*Package // package 名 → 包（用于无别名 import 匹配）
	types    map[string]*Package // 类型名 → 所属包（供裸类型名的成员查询跨包定位）
	linked   bool
}

// NewProject 创建一个空项目。
func NewProject() *Project {
	return &Project{
		packages: map[string]*Package{},
		byName:   map[string]*Package{},
		types:    map[string]*Package{},
	}
}

// typeOwner 按类型名查所属包（同名类型取第一个 Link 到的包，受控模型）。
func (p *Project) typeOwner(typeName string) *Package {
	if p == nil || typeName == "" {
		return nil
	}
	return p.types[typeName]
}

// AddFile 把一个源文件加入指定导入路径的包。包不存在则创建。
// src 经 Parse（含解析与单文件推断）后挂入；返回该 FileUnit 供上层遍历。
func (p *Project) AddFile(pkgPath, fileName, src string) *FileUnit {
	pkg := p.packages[pkgPath]
	if pkg == nil {
		pkg = &Package{
			Path:        pkgPath,
			project:     p,
			scope:       newScope(nil, nil),
			imports:     map[string]*Package{},
			exports:     map[string]*Binding{},
			fieldTable:  map[string]map[string]*Binding{},
			methodTable: map[string]map[string]*Binding{},
		}
		p.packages[pkgPath] = pkg
		p.order = append(p.order, pkg)
	}
	root := Parse(src)
	fu := &FileUnit{Path: fileName, Root: root, Res: ResolveOf(root)}
	pkg.Files = append(pkg.Files, fu)
	if pkg.Name == "" {
		pkg.Name = packageNameOf(root)
	}
	if pkg.Name != "" {
		p.byName[pkg.Name] = pkg
	}
	p.linked = false
	return fu
}

// AddPackage 一次性加入一个包的多个源文件（同 package 名）。
// name 显式给出 package 名（可与路径末段不同）。
func (p *Project) AddPackage(pkgPath, name string, sources ...string) *Package {
	names := make([]string, len(sources))
	for i := range sources {
		names[i] = pkgPath // 同路径，文件名用序号区分
	}
	for i, src := range sources {
		p.AddFile(pkgPath, names[i], src)
	}
	pkg := p.packages[pkgPath]
	if pkg != nil && name != "" {
		pkg.Name = name
		p.byName[name] = pkg
	}
	return pkg
}

// Package 按导入路径取包。
func (p *Project) Package(path string) *Package {
	return p.packages[path]
}

// PackageByName 按 package 子句名取包。
func (p *Project) PackageByName(name string) *Package {
	return p.byName[name]
}

// Lookup 查询某包的顶层符号（含非导出，便于同包工具查询）。
func (p *Project) Lookup(pkgPath, name string) *Binding {
	pkg := p.packages[pkgPath]
	if pkg == nil {
		return nil
	}
	return pkg.scope.Names[name]
}

// Export 查询某包的导出符号。
func (p *Project) Export(pkgPath, name string) *Binding {
	pkg := p.packages[pkgPath]
	if pkg == nil {
		return nil
	}
	return pkg.exports[name]
}

// Export 返回本包的导出符号。
func (pkg *Package) Export(name string) *Binding {
	if pkg == nil {
		return nil
	}
	return pkg.exports[name]
}

// Lookup 返回本包的顶层符号（含非导出）。
func (pkg *Package) Lookup(name string) *Binding {
	if pkg == nil {
		return nil
	}
	return pkg.scope.Names[name]
}

// FieldBinding 在本包（含所有文件）的合并字段表中按类型名查字段。
func (pkg *Package) FieldBinding(typeName, field string) *Binding {
	if pkg == nil || typeName == "" {
		return nil
	}
	return pkg.fieldTable[typeName][field]
}

// MethodBinding 在本包的合并方法表中按类型名查方法。
func (pkg *Package) MethodBinding(typeName, method string) *Binding {
	if pkg == nil || typeName == "" {
		return nil
	}
	return pkg.methodTable[typeName][method]
}

// packageNameOf 从 NFile 根取 package 子句的名字。
func packageNameOf(root *Node) string {
	if root == nil {
		return ""
	}
	name := ""
	walk(root, func(n *Node) bool {
		if n.Kind == NPackage {
			for _, c := range n.Children {
				if c.Kind == NIdent && c.Name != "" {
					name = c.Name
					return false
				}
			}
			return false
		}
		return true
	})
	return name
}

// isExportedName 判定名字是否导出：首字母大写（Go 惯例）或声明带 pub。
func isExportedName(name string, decl *Node) bool {
	if name == "" {
		return false
	}
	if r := []rune(name); len(r) > 0 && unicode.IsUpper(r[0]) {
		return true
	}
	return decl != nil && decl.IsPub
}

// ---------------------------------------------------------------------------
// Link：建跨包/跨文件符号关联
// ---------------------------------------------------------------------------

// Link 建立所有包之间的符号关联，并让跨文件/跨包引用在此后可读。
// 可重复调用（幂等）；AddFile 后需重新 Link。
func (p *Project) Link() {
	if p == nil {
		return
	}
	// 0) 重置全局类型索引（Link 幂等，增量 AddFile 后重建）。
	p.types = map[string]*Package{}

	// 1) 每包建包级 scope / 合并成员表 / 导出表。
	for _, pkg := range p.order {
		pkg.scope = newScope(nil, nil)
		pkg.imports = map[string]*Package{}
		pkg.exports = map[string]*Binding{}
		pkg.fieldTable = map[string]map[string]*Binding{}
		pkg.methodTable = map[string]map[string]*Binding{}
		for _, fu := range pkg.Files {
			// 顶层声明（文件 File scope 的 Names）合并到包级 scope。
			if fu.Res != nil && fu.Res.File != nil {
				for name, b := range fu.Res.File.Names {
					if pkg.scope.Names[name] == nil {
						pkg.scope.Names[name] = b
					}
					if isExportedName(name, b.Decl) {
						pkg.exports[name] = b
						b.Pkg = pkg
					}
				}
			}
			// 合并字段/方法表，并让 resolver 的成员查询可回退到包级表。
			mergeBindingTable(pkg.fieldTable, fu.Res.fieldTable)
			mergeBindingTable(pkg.methodTable, fu.Res.methodTable)
			fu.Res.project = p
			fu.Res.pkg = pkg
			// 登记该文件的类型声明名到全局索引（供裸类型名跨包定位成员）。
			collectTypeNames(fu.Root, pkg, p.types)
		}
	}

	// 2) 解析 import：别名（或路径末段）→ 目标 Package，并给别名叶的 BImport
	// 绑定补上 Pkg（Parse/collectDecl 已挂 BImport 但无 Pkg，此处补跨包事实）。
	for _, pkg := range p.order {
		for _, fu := range pkg.Files {
			for _, spec := range importSpecs(fu.Root) {
				target := p.packages[spec.path]
				if target == nil {
					target = p.byName[spec.alias]
				}
				if target == nil {
					continue
				}
				pkg.imports[spec.alias] = target
				bindImportAlias(fu.Root, spec.alias, target)
			}
		}
	}

	// 3) 补绑未解析引用叶 + 给 import 别名叶挂 BImport 绑定。
	for _, pkg := range p.order {
		for _, fu := range pkg.Files {
			p.rebindFile(pkg, fu)
		}
	}

	// 4) 重跑类型推断，让跨文件/跨包类型沿调用链传播。
	for _, pkg := range p.order {
		for _, fu := range pkg.Files {
			if fu.Res != nil {
				InferTypes(fu.Root, fu.Res)
			}
		}
	}
	p.linked = true
}

// collectTypeNames 把一棵树里的类型声明名登记到全局索引（类型名 → 所属包）。
// 同名类型受控取第一个（按 Link 顺序），真实冲突需靠 import 前缀消歧——属已知边界。
func collectTypeNames(root *Node, pkg *Package, types map[string]*Package) {
	if root == nil || pkg == nil || types == nil {
		return
	}
	walk(root, func(n *Node) bool {
		if n.Kind != NType {
			return true
		}
		if tv, ok := n.View.(*TypeView); ok && tv.Name != nil && tv.Name.Name != "" {
			if types[tv.Name.Name] == nil {
				types[tv.Name.Name] = pkg
			}
		}
		return true
	})
}

// mergeBindingTable 把 src 合并进 dst（dst 已有同名优先，保留插入序语义）。
func mergeBindingTable(dst, src map[string]map[string]*Binding) {
	for typeName, members := range src {
		m := dst[typeName]
		if m == nil {
			m = map[string]*Binding{}
			dst[typeName] = m
		}
		for name, b := range members {
			if m[name] == nil {
				m[name] = b
			}
		}
	}
}

// importSpec 是一条 import 的别名与路径。
type importSpec struct {
	alias string
	path  string
}

// importSpecs 从 NFile 根收集所有 import 的 (别名, 路径)。别名缺省取路径末段。
func importSpecs(root *Node) []importSpec {
	var out []importSpec
	if root == nil {
		return out
	}
	walk(root, func(n *Node) bool {
		if n.Kind != NImport {
			return true
		}
		alias, path := "", ""
		for _, c := range n.Children {
			switch c.Kind {
			case NIdent:
				if alias == "" && c.Name != "" {
					alias = c.Name
				}
			case NLit:
				t := c.Text()
				if len(t) >= 2 && (t[0] == '"' || t[0] == '`') {
					path = t[1 : len(t)-1]
				}
			}
		}
		if path == "" {
			return true
		}
		if alias == "" || alias == "_" || alias == "." {
			alias = lastPathSegment(path)
		}
		out = append(out, importSpec{alias: alias, path: path})
		return true
	})
	return out
}

// bindImportAlias 给 NImport 下别名为 alias 的 NIdent 叶补上 BImport 绑定的 Pkg。
// collectDecl 已在 Parse 时把该叶绑成 BImport（无 Pkg），这里只补跨包事实，不改树。
func bindImportAlias(root *Node, alias string, target *Package) {
	if root == nil || target == nil {
		return
	}
	walk(root, func(n *Node) bool {
		if n.Kind != NImport {
			return true
		}
		for _, c := range n.Children {
			if c.Kind == NIdent && c.Name == alias && c.Bind != nil && c.Bind.Kind == BImport {
				c.Bind.Pkg = target
				return false
			}
		}
		return true
	})
}

// lastPathSegment 取导入路径最后一段作为默认包名。
func lastPathSegment(path string) string {
	for i := len(path) - 1; i >= 0; i-- {
		if path[i] == '/' {
			return path[i+1:]
		}
	}
	return path
}

// rebindFile 补绑该文件里 Bind==nil 的引用叶：
//   - 普通标识符：本文件作用域 → 包级 scope（同包跨文件）→ import 别名；
//   - selector 尾字段留给 InferTypes 的 pass5（selectorMember 已支持跨包）。
func (p *Project) rebindFile(pkg *Package, fu *FileUnit) {
	if fu == nil || fu.Res == nil {
		return
	}
	walk(fu.Root, func(n *Node) bool {
		if n.Kind != NIdent || n.Name == "" {
			return true
		}
		// import 别名引用叶：Parse 时已被 resolveRefs 绑成 BImport（Pkg=nil），
		// 这里按包名统一补全 Pkg，使 selectorMember 能查目标包导出。
		if n.Bind != nil && n.Bind.Kind == BImport && n.Bind.Pkg == nil {
			if target := pkg.imports[n.Name]; target != nil {
				n.Bind.Pkg = target
			}
		}
		if n.Bind != nil {
			return true
		}
		// selector 尾字段：弱绑定交给 InferTypes 的强类型重绑 pass。
		if n.Parent != nil {
			if sel, ok := n.Parent.View.(*SelectorView); ok && sel.Field == n {
				return true
			}
		}
		var b *Binding
		if s := fu.Res.nodeScope[n]; s != nil {
			b = s.Lookup(n.Name)
		}
		if b == nil {
			b = pkg.scope.Lookup(n.Name) // 同包跨文件顶层声明
		}
		if b == nil {
			if target := pkg.imports[n.Name]; target != nil {
				b = &Binding{Name: n.Name, Kind: BImport, Pkg: target, Scope: fu.Res.File}
			}
		}
		n.Bind = b
		return true
	})
}
