// project.go —— 跨包 AST 项目层（旁挂容器内）
//
// 为什么需要它：Parse(src) 只解析单个源文件，Resolve 建立的 Scope / fieldTable /
// methodTable 都在这一棵树内。于是「同包另一个文件声明的函数」「import 包的导出符号」
// 在单文件语义里查不到（Bind=nil / Unknown）。本文件提供一层【只读旁挂容器】：
//
//	Project ── 按 import path 索引多个 Package
//	    Package ── 同 package 名的多个源文件（FileUnit），共享包级符号表
//	        FileUnit ── 一次 Parse 的结果（NFile 根 + Resolver）
//
// 核心手段（全程不改任何 NFile 的 Children/Tok，round-trip 无损）：
//  1. Package.Link 合并同包所有文件的顶层声明到包级 scope，补绑未解析引用叶；
//  2. 解析 import 别名 → BImport 绑定指向目标 Package；
//  3. Resolver 的字段/方法表查不到时回退到所属 Package 的合并表；
//  4. selectorMember 遇 import 别名 base 时查目标包导出符号；
//  5. 重跑 InferTypes 让跨文件/跨包类型沿调用链传播。
//
// 单文件 Parse 行为完全不变：project/pkg 字段为 nil 时所有既有逻辑走原路径。
package compiler

import (
	"strconv"
	"sync/atomic"
	"unicode"
)

// ---------------------------------------------------------------------------
// 容器结构
// ---------------------------------------------------------------------------

// FileUnit 是一个源文件的解析结果。
// FE 是该文件的唯一前端上下文（一次 ParseContext 的产出）；Root/Res 是其视图，
// 与 FE 共享同一棵树与同一个 Resolver——供 Workspace 等上层复用，避免二次解析。
type FileUnit struct {
	Path string           // 文件名/逻辑路径（仅标识，不参与解析）
	Src  string           // 原始源码（UpdateFile 增量重建用；AddFile 时填入）
	FE   *FrontendContext // 唯一前端上下文（Root + Resolver + Source）
	Root *Node            // = FE.Root，NFile 根
	Res  *Resolver        // = FE.Resolver，该文件的语义解析结果

	// Imports 是该文件的 import 别名 → 目标包映射。import 是【文件级作用域】：
	// 同一包的不同文件可用相同 alias 指向不同路径（a.gx 的 m→app/models，
	// b.gx 的 m→thirdparty/models），因此必须按 FileUnit 存储，不能放 Package 级。
	// 由 Link 阶段填充；带文件上下文的类型解析 API 走这里。
	Imports map[string]*Package

	// DotImports 是本文件 `import . "path"` 的目标包列表（文件级作用域）。点导入
	// 让被导入包的导出类型以裸名进入本文件作用域，是别名目标/裸名类型解析的权威
	// 依据（评审第 7 轮 P1：ResolveAliasTarget 承诺的点导入规则在此兑现）。
	// 由 Link 阶段填充；不要从上层（如 gxcore.Workspace）的 dotImports 反推语义。
	DotImports []*Package

	// pkg 是所属包的反向指针（Link 阶段设置，内部用），便于带文件上下文的
	// API 直接拿到当前包做裸名解析，避免反查。
	pkg *Package
}

// ProjectReportKind 是项目级诊断的类别。
type ProjectReportKind int

const (
	ReportDuplicateDecl   ProjectReportKind = iota // 同包顶层声明重名
	ReportDuplicateType                            // 跨包类型名冲突（裸名成员查询有歧义）
	ReportAmbiguousField                           // 合并字段表同名冲突
	ReportAmbiguousMethod                          // 合并方法表同名冲突
	ReportAmbiguousImport                          // import 路径末段兜底命中多个候选包（不静默选择）
)

// ProjectReport 是一条项目级语义诊断（重复声明 / 导入冲突 / 成员歧义）。
// 记录而非静默选择，供 LSP / CLI 消费；不改动 Binding 选择（仍按确定顺序取第一个）。
type ProjectReport struct {
	Kind    ProjectReportKind
	PkgPath string // 冲突所在包（导入路径）
	Name    string // 冲突的名字
	Detail  string // 可读补充（如两个声明的文件名）
}

// String 返回可读描述。
func (r ProjectReport) String() string {
	kind := "duplicate decl"
	switch r.Kind {
	case ReportDuplicateType:
		kind = "duplicate type"
	case ReportAmbiguousField:
		kind = "ambiguous field"
	case ReportAmbiguousMethod:
		kind = "ambiguous method"
	case ReportAmbiguousImport:
		kind = "ambiguous import"
	}
	msg := kind + " " + r.Name + " in " + r.PkgPath
	if r.Detail != "" {
		msg += " (" + r.Detail + ")"
	}
	return msg
}

// Package 是一组同 package 名的源文件，共享包级符号表与合并成员表。
type Package struct {
	Path    string      // 导入路径，如 "app/models"
	Name    string      // package 子句名，如 "models"
	Files   []*FileUnit // 该包的源文件
	project *Project

	scope         *Scope                         // 包级作用域：合并所有文件顶层声明
	imports       map[string]*Package            // 别名 → 被导入包
	exports       map[string]*Binding            // 导出符号（首字母大写 或 pub）
	exportedTypes map[string]bool                // 类型名 → 是否对外可见（pub/大写），Link 阶段构建，查询 O(1)
	fieldTable    map[string]map[string]*Binding // 合并字段表（类型名 → 字段名 → 绑定）
	methodTable   map[string]map[string]*Binding // 合并方法表（类型名 → 方法名 → 绑定）
}

// TypeKey 是类型的身份：包名（导入路径）+ 类型名。取代裸类型名查询，
// 用于消歧——两个包都声明 User 时，app/models.User 与 app/other.User 是不同类型。
type TypeKey struct {
	Package string // 导入路径（Package.Path），裸名查询时为空
	Name    string // 类型名
}

// Project 是跨包 AST 项目：按导入路径索引多个包。
type Project struct {
	packages      map[string]*Package   // 导入路径 → 包
	order         []*Package            // 保持插入顺序
	byName        map[string][]*Package // package 名 → 全部同名包（不同路径可同名；单值会互相覆盖）
	types         map[string]*Package   // 类型名 → 首个声明包（兼容入口，单值）
	typeOwners    map[string][]*Package // 类型名 → 全部声明包（按 Link 顺序，供歧义判定）
	linked        bool
	linking       bool                       // Link 重入保护：Link 内部查询不得再次触发 Link
	reports       []ProjectReport            // 项目级语义诊断（重复/歧义），每次 Link 重建
	typeSemantics map[TypeKey]*TypeSemantics // 类型语义投影缓存：Link 阶段一次性构建，查询 O(1)
	typeDeclFile  map[TypeKey]*FileUnit      // 类型身份 → 声明所在文件（别名目标解析的文件上下文）
}

// NewProject 创建一个空项目。
func NewProject() *Project {
	return &Project{
		packages:      map[string]*Package{},
		byName:        map[string][]*Package{},
		types:         map[string]*Package{},
		typeOwners:    map[string][]*Package{},
		typeSemantics: map[TypeKey]*TypeSemantics{},
		typeDeclFile:  map[TypeKey]*FileUnit{},
	}
}

// addByName 把 pkg 登记到 package 名的同名包列表（去重，保持插入序）。
func (p *Project) addByName(name string, pkg *Package) {
	if name == "" || pkg == nil {
		return
	}
	for _, existing := range p.byName[name] {
		if existing == pkg {
			return
		}
	}
	p.byName[name] = append(p.byName[name], pkg)
}

// removeByName 从 package 名的同名包列表移除 pkg；列表空则删键。
func (p *Project) removeByName(name string, pkg *Package) {
	list := p.byName[name]
	for i, existing := range list {
		if existing == pkg {
			p.byName[name] = append(list[:i], list[i+1:]...)
			break
		}
	}
	if len(p.byName[name]) == 0 {
		delete(p.byName, name)
	}
}

// IsLinked 报告当前项目语义是否已 Link。增量修改（Add/Remove/UpdateFile）会置为
// false；顶层查询入口会自动重新 Link，调用方也可用本方法显式检查。
func (p *Project) IsLinked() bool {
	return p != nil && p.linked
}

// ensureLinked 在顶层语义查询前调用：若处于未链接状态则幂等重链，确保调用方
// 永不读到过期语义。Link 执行期间（linking=true）跳过，避免重入。
func (p *Project) ensureLinked() {
	if p != nil && !p.linked && !p.linking {
		p.Link()
	}
}

// Reports 返回最近一次 Link 收集的项目级语义诊断（重复声明 / 歧义）。
// 返回的切片是内部快照的副本，调用方可安全持有。
func (p *Project) Reports() []ProjectReport {
	if p == nil {
		return nil
	}
	out := make([]ProjectReport, len(p.reports))
	copy(out, p.reports)
	return out
}

// typeOwner 按类型名查所属包（同名类型取第一个 Link 到的包，兼容单值入口）。
// Link 内部调用时 linking=true，ensureLinked 会跳过，不会递归。
func (p *Project) typeOwner(typeName string) *Package {
	if p == nil || typeName == "" {
		return nil
	}
	p.ensureLinked()
	return p.types[typeName]
}

// typeOwnerFor 按「查询上下文包 + 类型名」解析类型身份，取代旧的裸名取第一个。
// 规则（优先级从高到低）：
//  1. typeName 带限定名前缀（m.User）：这是源码级限定表达式，前缀必须严格按
//     当前包的 import 别名解析（cur.imports，含默认路径末段别名）。未导入的包名
//     不得解析——不允许用未 import 的 package 名访问类型。需要按完整导入路径查询
//     时请用 Package(path) + TypeByKey 等显式 API，二者不得混用。
//  2. 裸名（User）：先查当前包自身声明；再由全局类型索引定位。
//  3. 全局定位唯一命中 → 返回该包；多包声明同名类型 → 返回歧义标记，不静默取第一个。
//
// 返回值 ambiguous=true 时 owner 为 nil，调用方应据此产生歧义诊断而非猜测。
func (p *Project) typeOwnerFor(pkgPath, typeName string) (owner *Package, bare string, ambiguous bool) {
	cur := p.packages[pkgPath]
	var imports map[string]*Package
	if cur != nil {
		imports = cur.imports // 包级合并视图（旧 API 兼容，无文件上下文时兜底）
	}
	return p.typeOwnerIn(cur, imports, nil, typeName, true)
}

// typeOwnerForFile 是带【文件级 import 作用域】的类型身份解析（评审第 6 轮 P0-2）。
// 限定名前缀严格按该文件 fu.Imports 解析——这是源码级语义的正确作用域。裸名在
// 当前包未命中时走该文件的点导入（评审第 7 轮 P1）。
func (p *Project) typeOwnerForFile(fu *FileUnit, typeName string) (owner *Package, bare string, ambiguous bool) {
	if fu == nil {
		return nil, typeName, false
	}
	return p.typeOwnerIn(fu.pkg, fu.Imports, fu.DotImports, typeName, true)
}

// typeOwnerForFileStrict 是 Workspace 委托与别名目标用的严格版：只做「文件 import
// 限定名 + 当前包裸名 + 文件点导入裸名」，不做全局唯一兜底（评审第 7 轮 P1）。
func (p *Project) typeOwnerForFileStrict(fu *FileUnit, typeName string) (owner *Package, bare string, ambiguous bool) {
	if fu == nil {
		return nil, typeName, false
	}
	return p.typeOwnerIn(fu.pkg, fu.Imports, fu.DotImports, typeName, false)
}

// typeOwnerForPkgStrict 是「无声明文件」退化场景下的包级严格解析：只做「包 import
// 合并视图的限定名 + 当前包裸名」，同样不做全局唯一兜底。供别名目标解析在拿不到
// 声明 FileUnit 时使用（评审第 7 轮 P1-①：别名目标绝不靠全局索引猜测）。
func (p *Project) typeOwnerForPkgStrict(pkgPath, typeName string) (owner *Package, bare string, ambiguous bool) {
	cur := p.packages[pkgPath]
	var imports map[string]*Package
	if cur != nil {
		imports = cur.imports
	}
	return p.typeOwnerIn(cur, imports, nil, typeName, false)
}

// typeOwnerIn 是类型身份解析的统一核心，参数化为「当前包 + 该上下文的 import 映射
// + 该文件的点导入包列表」。
// 规则（优先级从高到低）：
//  1. 限定名前缀（m.User）：只在给定 imports 里按 alias 解析；未导入则失败，
//     不用 byName/packages 兜底、不退化裸名猜测。跨包访问必须是对外可见的类型
//     （ExportedType：类型存在 + pub/大写一致规则），私有小写类型不可跨包访问。
//  2. 裸名（User）：先查当前包自身声明（包内可见，不受 pub 限制）；再查点导入
//     包中【导出】该名的包——只有 pub/大写类型进入候选，唯一命中返回，多包命中
//     标记歧义（点导入是显式跨包语义，歧义不可静默取第一个，私有类型不可绕过）。
//  3. 全局类型索引（allowGlobal=true 时）：唯一命中返回，多包同名标记歧义。
//
// dotImports 仅在文件级上下文传入；包级/无文件上下文传 nil。点导入解析与
// allowGlobal 无关：它是源码里明确写的导入，属于严格语义的一部分。
func (p *Project) typeOwnerIn(cur *Package, imports map[string]*Package, dotImports []*Package, typeName string, allowGlobal bool) (owner *Package, bare string, ambiguous bool) {
	bare = typeName
	qualifier := ""
	for i := len(typeName) - 1; i >= 0; i-- {
		if typeName[i] == '.' {
			qualifier, bare = typeName[:i], typeName[i+1:]
			break
		}
	}

	if qualifier != "" {
		// 限定名 m.User 是跨包访问：必须是目标包对外可见的类型（类型存在 +
		// pub/大写），与点导入可见性一致。排除同名函数/变量及私有小写类型。
		if target := imports[qualifier]; target != nil && p.ExportedType(target, bare) {
			return target, bare, false
		}
		return nil, bare, false
	}

	if cur != nil && p.pkgDeclares(cur, bare) {
		return cur, bare, false
	}

	// 点导入裸名：扫所有点导入包，收集【导出】了该名的不同包。唯一命中采纳；
	// 多包命中视为歧义，不静默取第一个（评审第 7 轮 P1）。
	// 【评审第 8 轮 P1-① + 第 9 轮 P1】点导入是跨包访问，必须遵守 pub 可见性：
	// 只有目标包对外可见的类型（ExportedType：类型存在 + pub/大写）才能进入候选。
	// 私有类型（小写且无 pub）不得借点导入绕过访问控制；同名公开函数/变量也
	// 不得被误当类型。用 ExportedType 而非 Export——后者只查任意导出符号，
	// 无法保证符号种类（函数/变量会遮蔽同名类型）。
	var dotHit *Package
	for _, dp := range dotImports {
		if !p.ExportedType(dp, bare) {
			continue
		}
		if dotHit != nil && dotHit != dp {
			return nil, bare, true // 多个点导入包导出同名类型 → 歧义
		}
		dotHit = dp
	}
	if dotHit != nil {
		return dotHit, bare, false
	}

	if !allowGlobal {
		return nil, bare, false
	}
	owners := p.typeOwners[bare]
	if len(owners) == 1 {
		return owners[0], bare, false
	}
	if len(owners) > 1 {
		return nil, bare, true
	}
	return nil, bare, false
}

// TypeKeyOf 把「查询上下文包 + 源码类型名」解析为稳定的类型身份。
// 这是源码级入口：限定名严格按当前包 import alias 解析（见 typeOwnerFor），
// 裸名按「当前包 → 全局唯一」解析。歧义时 ambiguous=true、key 为零值。
// 调用方拿到 key 后可用 ResolveFieldByKey/ResolveMethodByKey 做身份级查询。
func (p *Project) TypeKeyOf(pkgPath, typeName string) (key TypeKey, ambiguous bool) {
	p.ensureLinked()
	owner, bare, ambiguous := p.typeOwnerFor(pkgPath, typeName)
	if ambiguous || owner == nil || bare == "" {
		return TypeKey{}, ambiguous
	}
	return TypeKey{Package: owner.Path, Name: bare}, false
}

// TypeKeyByPath 用完整导入路径直接构造类型身份（显式身份路径，无需 import alias）。
// exists=false 表示该路径的包未声明此类型。这是内部语义查询的入口，与源码级
// TypeKeyOf 严格分离——绝不用于解析源码里的限定表达式。
func (p *Project) TypeKeyByPath(packagePath, typeName string) (key TypeKey, exists bool) {
	p.ensureLinked()
	pkg := p.packages[packagePath]
	if pkg == nil || typeName == "" || !p.pkgDeclares(pkg, typeName) {
		return TypeKey{}, false
	}
	return TypeKey{Package: packagePath, Name: typeName}, true
}

// ResolveFieldByKey 按类型身份查字段（显式身份路径，不做源码 alias 解析）。
// 与 ResolveField 的区别：key.Package 是完整导入路径，属于内部类型身份查询，
// 而非源码表达式解析。
func (p *Project) ResolveFieldByKey(key TypeKey, field string) *Binding {
	if p == nil || key.Name == "" || field == "" {
		return nil
	}
	p.ensureLinked()
	pkg := p.packages[key.Package]
	if pkg == nil || !p.pkgDeclares(pkg, key.Name) {
		return nil
	}
	return pkg.FieldBinding(key.Name, field)
}

// ResolveMethodByKey 按类型身份查方法（显式身份路径，与 ResolveFieldByKey 同构）。
func (p *Project) ResolveMethodByKey(key TypeKey, method string) *Binding {
	if p == nil || key.Name == "" || method == "" {
		return nil
	}
	p.ensureLinked()
	pkg := p.packages[key.Package]
	if pkg == nil || !p.pkgDeclares(pkg, key.Name) {
		return nil
	}
	return pkg.MethodBinding(key.Name, method)
}

// pkgDeclares 判断某包是否声明了名为 name 的类型（基于 typeOwners 索引）。
func (p *Project) pkgDeclares(pkg *Package, name string) bool {
	if pkg == nil {
		return false
	}
	for _, owner := range p.typeOwners[name] {
		if owner == pkg {
			return true
		}
	}
	return false
}

// ExportedType 判断 pkg 是否【对外导出】了名为 name 的类型（评审第 9 轮 P1）。
//
// 与 Package.Export(name) 的关键区别：Export 返回任意种类的导出符号（函数/变量/
// 类型），无法保证符号种类；且顶层符号表"先声明者胜"会让类型被同名函数/变量遮蔽
// （如 pub func User + pub type User 时 Export("User") 是函数 Binding）。跨包类型
// 可见性必须同时满足两个独立条件（现均由 Link 阶段的 pkg.exportedTypes 索引编码）：
//
//  1. name 确实是【类型声明】——索引只在 NType 时写入，不受同名 func/var 干扰，
//     排除"只有公开函数/变量"被误当类型的情形；
//  2. 该类型【对外可见】——首字母大写或带 pub，与 isExportedName 同口径。
//
// 这样普通 import 限定名与点导入裸名共用同一可见性规则，语义一致。
//
// 【评审第 10 轮 P2 性能】可见性在 Link 阶段由 collectTypeNames 顺带写入
// pkg.exportedTypes，本方法查询期 O(1)，不再遍历 AST；增量更新随 Link 重建。
// 【评审第 11 轮 P2 清理】索引已含类型存在性，删除冗余的 pkgDeclares 遍历。
// 【评审第 12 轮 P1 归属】pkg.exportedTypes 是 Package 自身字段，可被跨 Project
// 或已移除的旧指针持有；查询前须校验 pkg 仍是本 Project packages[Path] 中的实例，
// 否则会读到别的 Project / 陈旧 Package 的可见性。此为 O(1) 映射比对，不回退遍历。
// 【评审第 10 轮 P2 API 一致性】作为公开 API，入口先 ensureLinked()，保证未
// Link 时也能读到正确索引（与 TypeKeyOf/TypeKeyByPath/ResolveTypeExprStrictEx 一致）。
func (p *Project) ExportedType(pkg *Package, name string) bool {
	if p == nil || pkg == nil || name == "" {
		return false
	}
	p.ensureLinked()
	// 归属校验：Path 在 AddFile/AddParsedFile 创建时固定，dropEmptyPackage 删除映射；
	// 只有当前 Project 仍在引用的这个 Package 实例才允许读它的可见性索引。
	if p.packages[pkg.Path] != pkg {
		return false
	}
	// exportedTypes 索引在 Link 阶段由 collectTypeNames 仅在 NType 时写入：
	// key 存在 ⇔ 该包确有此类型声明，value ⇔ 对外可见（pub/大写，同名多文件 OR）。
	// 因此索引本身已同时表达「类型存在性 + 可见性」，无需再遍历 typeOwners 做
	// pkgDeclares 检查——那是重复判断。O(1) 查表即可。
	return pkg.exportedTypes[name]
}

// ---- 带【文件上下文】的源码级类型解析 API（评审第 6 轮 P0-2）----------------
//
// import 是文件级作用域，因此从源码表达式（如 m.User）解析类型身份时必须携带
// 当前 FileUnit。这组 API 用 fu.Imports（文件级权威映射）而非包级合并视图，
// 保证同包多文件相同 alias 指向不同包时各解析正确。Workspace 等上层在数据流
// 「光标位置 → 当前文件 → 类型表达式」时应使用本组 API。

// TypeKeyOfFile 把「当前文件 + 源码类型名」解析为类型身份。限定名按 fu.Imports
// 解析；裸名按「当前包 → 全局唯一」解析。歧义时返回零值与 ambiguous=true。
func (p *Project) TypeKeyOfFile(fu *FileUnit, typeName string) (key TypeKey, ambiguous bool) {
	if p == nil || fu == nil || typeName == "" {
		return TypeKey{}, false
	}
	p.ensureLinked()
	owner, bare, ambiguous := p.typeOwnerForFile(fu, typeName)
	if ambiguous || owner == nil || bare == "" {
		return TypeKey{}, ambiguous
	}
	return TypeKey{Package: owner.Path, Name: bare}, false
}

// ResolveTypeExpr 是 TypeKeyOfFile 的语义别名：把当前文件里的类型表达式解析为
// 稳定身份 TypeKey。供 Workspace 的表达式→类型身份委托使用（评审第 6 轮 P1）。
func (p *Project) ResolveTypeExpr(fu *FileUnit, expr string) (TypeKey, bool) {
	return p.TypeKeyOfFile(fu, expr)
}

// ResolveTypeExprStrictEx 是 Workspace 委托专用的严格版，额外返回歧义标记
// （评审第 8 轮 P1-③）：做「文件 import 限定名 + 当前包裸名 + 文件点导入裸名」，
// 不做全局唯一兜底。ambiguous=true 表示多个候选（如两个点导入包导出同名类型），
// 调用方必须停止解析、不得回退猜第一个——这是阻止 Workspace 第二套语义的关键。
func (p *Project) ResolveTypeExprStrictEx(fu *FileUnit, expr string) (key TypeKey, ambiguous bool) {
	if p == nil || fu == nil || expr == "" {
		return TypeKey{}, false
	}
	p.ensureLinked()
	owner, bare, ambiguous := p.typeOwnerForFileStrict(fu, expr)
	if ambiguous || owner == nil || bare == "" {
		return TypeKey{}, ambiguous
	}
	return TypeKey{Package: owner.Path, Name: bare}, false
}

// ResolveTypeExprStrict 是 ResolveTypeExprStrictEx 的无歧义标记版（保留向后兼容）。
// 歧义时返回 ok=false，与「未命中」不可区分——Workspace 委托应改用 Ex 版。
func (p *Project) ResolveTypeExprStrict(fu *FileUnit, expr string) (TypeKey, bool) {
	key, ambiguous := p.ResolveTypeExprStrictEx(fu, expr)
	if ambiguous {
		return TypeKey{}, false
	}
	return key, key != (TypeKey{})
}

// ResolveFieldForFileEx 按当前文件的 import 作用域解析类型字段，并返回歧义标记。
func (p *Project) ResolveFieldForFileEx(fu *FileUnit, typeName, field string) (b *Binding, ambiguous bool) {
	if p == nil || fu == nil || typeName == "" || field == "" {
		return nil, false
	}
	p.ensureLinked()
	owner, bare, ambiguous := p.typeOwnerForFile(fu, typeName)
	if ambiguous {
		return nil, true
	}
	if owner != nil {
		return owner.FieldBinding(bare, field), false
	}
	return nil, false
}

// ResolveFieldForFile 是 ResolveFieldForFileEx 的无歧义标记版。
func (p *Project) ResolveFieldForFile(fu *FileUnit, typeName, field string) *Binding {
	b, _ := p.ResolveFieldForFileEx(fu, typeName, field)
	return b
}

// ResolveMethodForFileEx 按当前文件的 import 作用域解析类型方法，并返回歧义标记。
func (p *Project) ResolveMethodForFileEx(fu *FileUnit, typeName, method string) (b *Binding, ambiguous bool) {
	if p == nil || fu == nil || typeName == "" || method == "" {
		return nil, false
	}
	p.ensureLinked()
	owner, bare, ambiguous := p.typeOwnerForFile(fu, typeName)
	if ambiguous {
		return nil, true
	}
	if owner != nil {
		return owner.MethodBinding(bare, method), false
	}
	return nil, false
}

// ResolveMethodForFile 是 ResolveMethodForFileEx 的无歧义标记版。
func (p *Project) ResolveMethodForFile(fu *FileUnit, typeName, method string) *Binding {
	b, _ := p.ResolveMethodForFileEx(fu, typeName, method)
	return b
}

// ResolveField 是跨文件/跨包的字段查询基础 API。typeName 可带包名前缀（models.User），
// 按 import 映射精确解析；裸名先查当前包。同名类型多包声明时不猜测，返回 nil。
// 找到返回 Binding，否则 nil。需要区分「未找到 / 歧义」时用 ResolveFieldEx。
func (p *Project) ResolveField(pkgPath, typeName, field string) *Binding {
	b, _ := p.ResolveFieldEx(pkgPath, typeName, field)
	return b
}

// ResolveFieldEx 是 ResolveField 的扩展版：额外返回 ambiguous，供上层产生歧义诊断。
func (p *Project) ResolveFieldEx(pkgPath, typeName, field string) (b *Binding, ambiguous bool) {
	if p == nil || typeName == "" || field == "" {
		return nil, false
	}
	p.ensureLinked()
	owner, bare, ambiguous := p.typeOwnerFor(pkgPath, typeName)
	if ambiguous {
		return nil, true
	}
	if owner != nil {
		return owner.FieldBinding(bare, field), false
	}
	return nil, false
}

// ResolveMethod 是跨文件/跨包的方法查询基础 API，规则同 ResolveField。
func (p *Project) ResolveMethod(pkgPath, typeName, method string) *Binding {
	b, _ := p.ResolveMethodEx(pkgPath, typeName, method)
	return b
}

// ResolveMethodEx 是 ResolveMethod 的扩展版：额外返回 ambiguous。
func (p *Project) ResolveMethodEx(pkgPath, typeName, method string) (b *Binding, ambiguous bool) {
	if p == nil || typeName == "" || method == "" {
		return nil, false
	}
	p.ensureLinked()
	owner, bare, ambiguous := p.typeOwnerFor(pkgPath, typeName)
	if ambiguous {
		return nil, true
	}
	if owner != nil {
		return owner.MethodBinding(bare, method), false
	}
	return nil, false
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
	fe := ParseContext(src)
	fu := &FileUnit{Path: fileName, Src: src, FE: fe, Root: fe.Root, Res: fe.Resolver,
		Imports: map[string]*Package{}}
	pkg.Files = append(pkg.Files, fu)
	if pkg.Name == "" {
		pkg.Name = packageNameOf(fe.Root)
	}
	p.addByName(pkg.Name, pkg)
	p.linked = false
	return fu
}

// AddParsedFile 用已解析的前端上下文加入一个文件，不再自行 Parse。
// 供上层（如 gxcore.Workspace）与自己的编辑器索引共享同一棵树与 Resolver，
// 避免同一份源码在两套模型里各解析一次。src 可为空（从 fe.Source 取）。
func (p *Project) AddParsedFile(pkgPath, fileName string, fe *FrontendContext) *FileUnit {
	if p == nil || fe == nil || fe.Root == nil {
		return nil
	}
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
	fu := &FileUnit{Path: fileName, Src: fe.Source, FE: fe, Root: fe.Root, Res: fe.Resolver,
		Imports: map[string]*Package{}}
	pkg.Files = append(pkg.Files, fu)
	if pkg.Name == "" {
		pkg.Name = packageNameOf(fe.Root)
	}
	p.addByName(pkg.Name, pkg)
	p.linked = false
	return fu
}

// AddPackage 一次性加入一个包的多个源文件（同 package 名）。
// name 显式给出 package 名（可与路径末段不同）。
// 每个文件用「pkgPath#序号」作唯一 FileUnit.Path，确保 RemoveFile/UpdateFile
// 能精确定位单个文件（旧实现全用 pkgPath，多个文件互相无法区分）。
func (p *Project) AddPackage(pkgPath, name string, sources ...string) *Package {
	names := make([]string, len(sources))
	for i := range sources {
		names[i] = pkgPath + "#" + strconv.Itoa(i)
	}
	for i, src := range sources {
		p.AddFile(pkgPath, names[i], src)
	}
	pkg := p.packages[pkgPath]
	if pkg != nil && name != "" {
		// 显式 package 名覆盖 AddFile 从源码推导的名字：先清旧 byName 项，
		// 避免同一包同时挂在旧名与新名下（评审 P0-2 关联问题）。
		if pkg.Name != "" && pkg.Name != name {
			p.removeByName(pkg.Name, pkg)
		}
		pkg.Name = name
		p.addByName(name, pkg)
	}
	return pkg
}

// RemoveFile 从指定包移除一个文件（按 FileUnit.Path 精确匹配，移除首个）。
// 返回是否命中。移除后项目标记为未链接，需重新 Link 才使语义生效；
// 若移除后该包已无文件，一并清理 packages/byName/order，避免空包仍被导入解析命中。
func (p *Project) RemoveFile(pkgPath, fileName string) bool {
	if p == nil {
		return false
	}
	pkg := p.packages[pkgPath]
	if pkg == nil {
		return false
	}
	for i, fu := range pkg.Files {
		if fu.Path == fileName {
			pkg.Files = append(pkg.Files[:i], pkg.Files[i+1:]...)
			p.linked = false
			if len(pkg.Files) == 0 {
				p.dropEmptyPackage(pkg)
			}
			return true
		}
	}
	return false
}

// dropEmptyPackage 从各索引移除一个已无文件的包。types/typeOwners 的清理在
// 下一次 Link 时统一重建；这里处理 packages/byName/order，使删除立即生效。
func (p *Project) dropEmptyPackage(pkg *Package) {
	delete(p.packages, pkg.Path)
	p.removeByName(pkg.Name, pkg)
	for i, o := range p.order {
		if o == pkg {
			p.order = append(p.order[:i], p.order[i+1:]...)
			break
		}
	}
}

// UpdateFile 把指定文件替换为新的源码（按 FileUnit.Path 精确匹配首个）。
// 只重新 Parse 该文件、不触碰其它 FileUnit；返回新 FileUnit，未命中返回 nil。
// 若新源码的 package 声明变化，同步更新 Package.Name 与 byName 映射。
// 更新后项目标记为未链接，需重新 Link 才使跨文件/跨包语义生效。
func (p *Project) UpdateFile(pkgPath, fileName, src string) *FileUnit {
	if p == nil {
		return nil
	}
	pkg := p.packages[pkgPath]
	if pkg == nil {
		return nil
	}
	for i, fu := range pkg.Files {
		if fu.Path == fileName {
			fe := ParseContext(src)
			nf := &FileUnit{Path: fileName, Src: src, FE: fe, Root: fe.Root, Res: fe.Resolver,
				Imports: map[string]*Package{}}
			pkg.Files[i] = nf
			// package 声明变化：同步包名与 byName 索引。
			if newName := packageNameOf(fe.Root); newName != "" && newName != pkg.Name {
				p.removeByName(pkg.Name, pkg)
				pkg.Name = newName
				p.addByName(newName, pkg)
			}
			p.linked = false
			return nf
		}
	}
	return nil
}

// Package 按导入路径取包。
func (p *Project) Package(path string) *Package {
	return p.packages[path]
}

// ResolveImportTarget 按导入路径解析目标包，返回 (pkg, ambiguous)。这是 import
// 路径解析的【唯一权威】，与 Link 阶段同一规则，供上层（Workspace）消费，避免
// 各自实现兜底造成语义分裂：
//
//  1. 完整路径精确命中 p.packages[path] → 返回该包（最高优先级）；
//  2. 未命中时取路径末段，按【package 声明名】唯一匹配（兼容上层用包名作包 id、
//     却写完整路径的旧调用）；
//  3. 末段命中多个同名包 → ambiguous=true、pkg=nil，绝不静默取第一个。
//
// 【评审第 13 轮 P1-③】Workspace.groupForImportPath 原先自行用 w.groups[末段]
// 兜底，既不判歧义也不确认 package 声明名，可能与本权威不一致。收敛到此方法后，
// Workspace 只负责把返回的 *Package 映射回 wsGroup（位置索引），不再解释 import 语义。
func (p *Project) ResolveImportTarget(path string) (pkg *Package, ambiguous bool) {
	if p == nil || path == "" {
		return nil, false
	}
	p.ensureLinked()
	if target := p.packages[path]; target != nil {
		return target, false
	}
	seg := LastPathSegment(path)
	bySeg, amb := p.PackageByNameEx(seg)
	if amb {
		return nil, true
	}
	return bySeg, false
}

// FileUnit 按「导入路径 + 文件路径」取该文件的 FileUnit。供带文件上下文的
// 上层（Workspace）把光标所在文件映射到 Project 的文件级 import 作用域。
func (p *Project) FileUnit(pkgPath, filePath string) *FileUnit {
	if p == nil {
		return nil
	}
	pkg := p.packages[pkgPath]
	if pkg == nil {
		return nil
	}
	for _, fu := range pkg.Files {
		if fu != nil && fu.Path == filePath {
			return fu
		}
	}
	return nil
}

// PackageByName 按 package 子句名取包。多个不同路径的包声明同名时返回 nil（歧义），
// 调用方若需精确区分应使用完整导入路径 Package(path)。
func (p *Project) PackageByName(name string) *Package {
	pkg, _ := p.PackageByNameEx(name)
	return pkg
}

// PackageByNameEx 按 package 子句名取包，并报告同名包歧义。
// 唯一命中返回该包；多包同名返回 (nil, true)；未命中返回 (nil, false)。
func (p *Project) PackageByNameEx(name string) (pkg *Package, ambiguous bool) {
	list := p.byName[name]
	if len(list) == 1 {
		return list[0], false
	}
	if len(list) > 1 {
		return nil, true
	}
	return nil, false
}

// packageByNameUnique 按 package 声明名查包，仅唯一命中时返回，多包同名视为歧义。
// 注意：import 解析已不再用它兜底（评审第 7 轮 P2——import alias 是本地名字，
// 不是目标包身份）；本方法保留作显式的按声明名查询辅助，与 PackageByNameEx 同族。
func (p *Project) packageByNameUnique(name string) *Package {
	pkg, ambiguous := p.PackageByNameEx(name)
	if ambiguous {
		return nil
	}
	return pkg
}

// Lookup 查询某包的顶层符号（含非导出，便于同包工具查询）。
func (p *Project) Lookup(pkgPath, name string) *Binding {
	p.ensureLinked()
	pkg := p.packages[pkgPath]
	if pkg == nil {
		return nil
	}
	return pkg.scope.Names[name]
}

// Export 查询某包的导出符号。
func (p *Project) Export(pkgPath, name string) *Binding {
	p.ensureLinked()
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

// IsExportedName 是导出语义的【唯一权威】：首字母大写（Go 惯例）或显式 pub。
//
// 【评审第 13 轮 P1-①】此前该规则只在 compiler 内部以 isExportedName 私有存在，
// 上层 Workspace 却用 frontIsPub（仅 pub）自行建跨包声明锚点，导致大写导出符号
// 在 IDE 侧无法跨包导航。现提升为公开 API，Workspace 必须调用本方法，不得再
// 复制一份大小写判断。参数 isPub 表示声明是否显式写了 pub（由调用方按其 AST
// 形态判定：compiler 侧读 decl.IsPub，Workspace 侧读 frontIsPub）。
func IsExportedName(name string, isPub bool) bool {
	if name == "" {
		return false
	}
	if r := []rune(name); len(r) > 0 && unicode.IsUpper(r[0]) {
		return true
	}
	return isPub
}

// isExportedName 是 IsExportedName 的内部适配：从声明节点读取 IsPub 标注。
func isExportedName(name string, decl *Node) bool {
	return IsExportedName(name, decl != nil && decl.IsPub)
}

// ---------------------------------------------------------------------------
// Link：建跨包/跨文件符号关联
// ---------------------------------------------------------------------------

// linkCountForTest 是测试专用计数钩子：每次实际执行的 Link +1（重入被拦截
// 时不计），供「多文档批量更新只 Link 一次」等回归断言，以及 Link 阶段耗时
// 基准使用。用 atomic 原因同 parseCountForTest：写在生产热路径，-race 下普通
// int 的 ++ 会被判 data race。
var linkCountForTest atomic.Int64

// LinkCountForTest 返回累计实际 Link 次数（仅测试消费，配合差值断言）。
func LinkCountForTest() int64 { return linkCountForTest.Load() }

// Link 建立所有包之间的符号关联，并让跨文件/跨包引用在此后可读。
// 可重复调用（幂等）；AddFile 后需重新 Link。
func (p *Project) Link() {
	if p == nil || p.linking {
		return
	}
	linkCountForTest.Add(1)
	p.linking = true
	defer func() { p.linking = false }()
	// 0) 重置全局类型索引与诊断（Link 幂等，增量 AddFile 后重建）。
	p.types = map[string]*Package{}
	p.typeOwners = map[string][]*Package{}
	p.reports = nil

	// 1) 每包建包级 scope / 合并成员表 / 导出表。
	for _, pkg := range p.order {
		pkg.scope = newScope(nil, nil)
		pkg.imports = map[string]*Package{}
		pkg.exports = map[string]*Binding{}
		pkg.exportedTypes = map[string]bool{}
		pkg.fieldTable = map[string]map[string]*Binding{}
		pkg.methodTable = map[string]map[string]*Binding{}
		for _, fu := range pkg.Files {
			fu.pkg = pkg // 设置所属包反向指针，供带文件上下文的解析 API 使用。
			// 顶层声明（文件 File scope 的 Names）合并到包级 scope。
			// import 别名是【文件级】作用域：fu.Imports 才是权威映射（见下方步骤 2），
			// 同包不同文件可有相同 alias 指向不同包。合并时必须排除 BImport，
			// 否则同名 alias 会被误报重复声明、大写 alias 还会混入包级 exports。
			if fu.Res != nil && fu.Res.File != nil {
				for name, b := range fu.Res.File.Names {
					if b.Kind == BImport {
						continue
					}
					if existing := pkg.scope.Names[name]; existing == nil {
						// 唯一声明：同一份 Binding 同时写入 scope 与 exports，
						// 保证 Lookup/Export 对同一符号永远返回一致结果。
						pkg.scope.Names[name] = b
						if isExportedName(name, b.Decl) {
							pkg.exports[name] = b
							b.Pkg = pkg
						}
					} else if existing != b {
						// 重复声明：记录诊断；不覆盖 scope，也不覆盖 exports
						// （避免 Export 被后一个声明截胡、与 Lookup 返回不同 Binding）。
						p.reports = append(p.reports, ProjectReport{
							Kind: ReportDuplicateDecl, PkgPath: pkg.Path, Name: name,
							Detail: "duplicate top-level declaration, kept first",
						})
					}
				}
			}
			// 合并字段/方法表，并让 resolver 的成员查询可回退到包级表。
			mergeBindingTable(pkg.fieldTable, fu.Res.fieldTable, &p.reports, pkg.Path, ReportAmbiguousField)
			mergeBindingTable(pkg.methodTable, fu.Res.methodTable, &p.reports, pkg.Path, ReportAmbiguousMethod)
			fu.Res.project = p
			fu.Res.pkg = pkg
			// 登记该文件的类型声明名到全局索引（供裸类型名跨包定位成员）。
			collectTypeNames(fu.Root, pkg, p.types, p.typeOwners, &p.reports)
		}
	}

	// 2) 解析 import：别名（或路径末段）→ 目标 Package，并给别名叶的 BImport
	// 绑定补上 Pkg（Parse/collectDecl 已挂 BImport 但无 Pkg，此处补跨包事实）。
	// import 是【文件级作用域】：fu.Imports 是权威映射，同一包不同文件的相同
	// alias 可指向不同包，互不覆盖。pkg.imports 仅作包级合并视图（首个写入，
	// 确定性），供无文件上下文的旧 API 兜底，不代表任一文件的真实语义。
	for _, pkg := range p.order {
		for _, fu := range pkg.Files {
			if fu.Imports == nil {
				fu.Imports = map[string]*Package{}
			} else {
				// 增量重链：清空后重建，避免残留已删除的 import。
				for k := range fu.Imports {
					delete(fu.Imports, k)
				}
			}
			fu.DotImports = nil // 增量重链：重建点导入列表
			for _, spec := range importSpecs(fu.Root) {
				// 完整 ImportPath 永远最高优先级：精确命中即采纳，不参与任何
				// 末段猜测（评审第 7 轮 P1-④）。
				// 【评审第 13 轮 P1-③】import 路径解析走唯一权威 ResolveImportTarget：
				// 完整路径精确命中优先；否则按路径末段的 package 声明名唯一匹配；
				// 多包同名判歧义。Link 与公开 API 共用同一规则，杜绝两套兜底。
				target, ambiguousImport := p.ResolveImportTarget(spec.path)
				if ambiguousImport {
					p.reports = append(p.reports, ProjectReport{
						Kind: ReportAmbiguousImport, PkgPath: spec.path,
						Name:   LastPathSegment(spec.path),
						Detail: "import path 末段匹配多个 package 声明名，不静默选择",
					})
				}
				// 【评审第 7 轮 P2】不再用 spec.alias 推断目标包。显式 import alias
				// 是本地作用域名字，不是目标包身份——`import m "unregistered/models"`
				// 不应因项目里恰有一个 `package m` 就误绑。完整路径 + 路径末段唯一
				// 兼容已覆盖合法场景，alias 兜底只会制造错误语义绑定，故移除。
				if target == nil {
					continue
				}
				// 点导入 `import . "path"`：记录其目标包（文件级），供裸名/别名目标
				// 的严格解析使用（评审第 7 轮 P1）。同一文件重复点导入同一包去重。
				// 【评审第 8 轮 P1-②】点导入只进入 DotImports，绝不写入 Imports、
				// 包级 imports 或 bindImportAlias——importSpecs 把 "." alias 改成了
				// 路径末段，若继续往下走会生成虚假的限定名别名（如 models.User），
				// 把点导入错误地变成普通 import。故此处单独处理后 continue。
				if spec.dot {
					dup := false
					for _, dp := range fu.DotImports {
						if dp == target {
							dup = true
							break
						}
					}
					if !dup {
						fu.DotImports = append(fu.DotImports, target)
					}
					continue
				}
				// 文件级权威映射：同 alias 在本文件内若重复，取首个（源码里
				// 同文件重复 import 同一 alias 本身是错误，取首个保证确定）。
				if _, exists := fu.Imports[spec.alias]; !exists {
					fu.Imports[spec.alias] = target
				}
				// 包级合并视图：首个写入者胜，确定性；仅供旧 API 兜底。
				if _, exists := pkg.imports[spec.alias]; !exists {
					pkg.imports[spec.alias] = target
				}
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

	// 5) 一次性重建类型语义投影缓存（评审第 5 轮 P1-1）：之后
	// TypeSemanticsOf 走 O(1) 查表，不再每次重新遍历 Package AST。
	p.rebuildTypeSemantics()
	p.linked = true
}

// collectTypeNames 把一棵树里的类型声明名登记到全局索引：
//   - types：类型名 → 首个声明包（兼容旧单值入口）；
//   - owners：类型名 → 全部声明包（按 Link 顺序，供歧义判定）。
//
// 同名类型跨包冲突记入 reports，不再静默——裸名查询会标记 ambiguous 而非取第一个。
// reports 可为 nil（不记录）。
func collectTypeNames(root *Node, pkg *Package, types map[string]*Package, owners map[string][]*Package, reports *[]ProjectReport) {
	if root == nil || pkg == nil || types == nil {
		return
	}
	walk(root, func(n *Node) bool {
		if n.Kind != NType {
			return true
		}
		if tv, ok := n.View.(*TypeView); ok && tv.Name != nil && tv.Name.Name != "" {
			name := tv.Name.Name
			// 【评审第 10 轮 P2】Link 阶段顺带构建类型可见性索引：类型对外可见
			// （pub/大写）记入 pkg.exportedTypes，查询期 O(1) 命中，不再遍历 AST。
			// 同名类型多文件声明时任一 pub 即导出（OR 合并，与原遍历语义一致）。
			if pkg.exportedTypes != nil {
				pkg.exportedTypes[name] = pkg.exportedTypes[name] || isExportedName(name, n)
			}
			if existing := types[name]; existing == nil {
				types[name] = pkg
			} else if existing != pkg && reports != nil {
				// 跨包同名类型：裸名成员查询有歧义，记录供诊断。
				*reports = append(*reports, ProjectReport{
					Kind: ReportDuplicateType, PkgPath: pkg.Path, Name: name,
					Detail: "also declared in " + existing.Path,
				})
			}
			if owners != nil {
				dup := false
				for _, o := range owners[name] {
					if o == pkg {
						dup = true
						break
					}
				}
				if !dup {
					owners[name] = append(owners[name], pkg)
				}
			}
		}
		return true
	})
}

// mergeBindingTable 把 src 合并进 dst（dst 已有同名优先，保留插入序语义）。
// 同名冲突记入 reports（若非 nil），不再静默选择。
func mergeBindingTable(dst, src map[string]map[string]*Binding, reports *[]ProjectReport, pkgPath string, kind ProjectReportKind) {
	for typeName, members := range src {
		m := dst[typeName]
		if m == nil {
			m = map[string]*Binding{}
			dst[typeName] = m
		}
		for name, b := range members {
			if m[name] == nil {
				m[name] = b
			} else if m[name] != b && reports != nil {
				*reports = append(*reports, ProjectReport{
					Kind: kind, PkgPath: pkgPath, Name: typeName + "." + name,
					Detail: "duplicate member, kept first",
				})
			}
		}
	}
}

// importSpec 是一条 import 的别名与路径。dot 标记 `import . "path"`（点导入）。
type importSpec struct {
	alias string
	path  string
	dot   bool
}

// importSpecs 从 NFile 根收集所有 import 的 (别名, 路径)。别名缺省取路径末段。
// 点导入 `import . "path"` 记 dot=true（评审第 7 轮 P1：点导入语义此前在此丢失）。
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
		dot := alias == "."
		if alias == "" || alias == "_" || alias == "." {
			alias = LastPathSegment(path)
		}
		out = append(out, importSpec{alias: alias, path: path, dot: dot})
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

// LastPathSegment 取导入路径最后一段作为默认包名。
// 这是 compiler 层路径末段规则的唯一权威实现；跨包（gxcore）按需委托，
// 避免各处内联 LastIndex 产生同源规则的重复维护。
func LastPathSegment(path string) string {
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
		// 这里按【本文件】的 import 作用域补全 Pkg（评审第 6 轮 P0：import 是
		// 文件级作用域，绝不能用包级合并视图——否则同包多文件相同 alias 指向
		// 不同包时会被覆盖，a.gx/b.gx 的 m.User 解析到同一目标）。
		if n.Bind != nil && n.Bind.Kind == BImport && n.Bind.Pkg == nil {
			if target := fu.Imports[n.Name]; target != nil {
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
			// 同样按本文件 import 作用域解析（非包级），见上方说明。
			if target := fu.Imports[n.Name]; target != nil {
				b = &Binding{Name: n.Name, Kind: BImport, Pkg: target, Scope: fu.Res.File}
			}
		}
		n.Bind = b
		return true
	})
}
